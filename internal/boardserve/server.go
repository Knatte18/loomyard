// server.go holds the Server handler: its request checks, its routes and the long poll for a changed board.

package boardserve

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
)

// The paths the server answers.
// routeFile is a prefix, followed by the file's name.
const (
	routePage  = "/"
	routeBoard = "/api/board"
	routeWrite = "/api/write"
	routeFile  = "/file/"
)

// routeAPIPrefix opens the path of every request that needs the bearer token.
const routeAPIPrefix = "/api/"

// loopbackHost is the one address a request's Host and Origin may name.
const loopbackHost = "127.0.0.1"

// maxBodyBytes bounds the body of a write.
const maxBodyBytes = 1 << 20

// ServerConfig is what a Server is built from.
type ServerConfig struct {
	// Board is the board the server reads and writes.
	Board *boardengine.Board
	// BoardPath is the board's data directory, which listed files are served from.
	BoardPath string
	// Token is the credential every request for board data carries.
	Token string
	// Port is the loopback port the server is reached on.
	Port int
	// LongPollBound is the longest a request waits for the board to change.
	LongPollBound time.Duration
	// Now is the clock the time of the latest API request is read from.
	Now func() time.Time
}

// Server serves one board to its viewer page.
// It is safe for concurrent use.
type Server struct {
	config ServerConfig
	host   string
	policy string

	// drained is closed once the server stops holding long polls.
	drained   chan struct{}
	drainOnce sync.Once

	mu       sync.Mutex
	revision string
	// changed is closed and replaced each time the revision is set.
	changed chan struct{}
	lastAPI time.Time
}

// NewServer returns a Server over config, holding the board's revision as it is now.
// The time of the latest API request starts at the time of this call.
func NewServer(config ServerConfig) (*Server, error) {
	revision, err := boardengine.BoardRevision(config.BoardPath)
	if err != nil {
		return nil, err
	}
	return &Server{
		config:   config,
		host:     loopbackHost + ":" + strconv.Itoa(config.Port),
		policy:   contentSecurityPolicy(boardengine.ViewerPage()),
		drained:  make(chan struct{}),
		revision: revision,
		changed:  make(chan struct{}),
		lastAPI:  config.Now(),
	}, nil
}

// ServeHTTP implements http.Handler, answering the viewer page, the board, its files and its writes.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	path := r.URL.Path
	isAPI := strings.HasPrefix(path, routeAPIPrefix)
	if isAPI {
		s.mu.Lock()
		s.lastAPI = s.config.Now()
		s.mu.Unlock()
	}
	if r.Host != s.host {
		refuse(w, http.StatusMisdirectedRequest, "this server answers only as "+s.host)
		return
	}

	fileName, isFile := strings.CutPrefix(path, routeFile)
	switch {
	case isAPI:
		bearer, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !found || !s.tokenMatches(bearer) {
			refuse(w, http.StatusUnauthorized, "missing or wrong token")
			return
		}
	case isFile:
		if !s.tokenMatches(r.URL.Query().Get("t")) {
			refuse(w, http.StatusUnauthorized, "missing or wrong token")
			return
		}
	}

	switch {
	case r.Method == http.MethodGet && path == routePage:
		s.servePage(w)
	case r.Method == http.MethodGet && path == routeBoard:
		s.serveBoard(w, r)
	case r.Method == http.MethodPost && path == routeWrite:
		s.serveWrite(w, r)
	case r.Method == http.MethodGet && isFile:
		s.serveFile(w, fileName)
	default:
		refuse(w, http.StatusNotFound, "not found")
	}
}

// BoardChanged records revision as the board's current one and wakes every waiting long poll.
func (s *Server) BoardChanged(revision string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revision = revision
	close(s.changed)
	s.changed = make(chan struct{})
}

// beginDrain answers every waiting long poll as unchanged and makes later ones answer at once.
func (s *Server) beginDrain() {
	s.drainOnce.Do(func() { close(s.drained) })
}

// lastAPIRequest returns when the latest API request arrived, or when the server was built if none has.
func (s *Server) lastAPIRequest() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastAPI
}

// tokenMatches reports whether token is the server's, in time that does not depend on where they differ.
func (s *Server) tokenMatches(token string) bool {
	return subtle.ConstantTimeCompare([]byte(token), []byte(s.config.Token)) == 1
}

// servePage answers the viewer page under its content security policy.
func (s *Server) servePage(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", s.policy)
	_, _ = w.Write(boardengine.ViewerPage())
}

// serveBoard answers the board's view and revision.
// A request naming the current revision as after first waits for another one.
func (s *Server) serveBoard(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	revision := s.revision
	s.mu.Unlock()
	if query := r.URL.Query(); query.Has("after") {
		var changed bool
		revision, changed = s.awaitRevisionOtherThan(r.Context(), query.Get("after"))
		if !changed {
			answer(w, http.StatusOK, map[string]any{"ok": true, "unchanged": true, "revision": revision})
			return
		}
	}
	// The revision is read ahead of the view, so a write between the two is reported again rather than missed.
	view, err := s.config.Board.View()
	if err != nil {
		refuse(w, http.StatusInternalServerError, err.Error())
		return
	}
	answer(w, http.StatusOK, map[string]any{"ok": true, "revision": revision, "board": view})
}

// awaitRevisionOtherThan waits until the board's revision differs from after, and returns it with true.
// It returns the current revision with false when the long-poll bound passes, ctx ends or the server drains first.
func (s *Server) awaitRevisionOtherThan(ctx context.Context, after string) (string, bool) {
	bound := time.NewTimer(s.config.LongPollBound)
	defer bound.Stop()
	for {
		s.mu.Lock()
		revision, changed := s.revision, s.changed
		s.mu.Unlock()
		if revision != after {
			return revision, true
		}
		select {
		case <-changed:
		case <-s.drained:
			return revision, false
		case <-bound.C:
			return revision, false
		case <-ctx.Done():
			return revision, false
		}
	}
}

// serveWrite checks a write request's transport, decodes it and applies it.
// It answers the written entry with any warning of the write,
// a stale refusal with the entry as it is now, or the refusal's message.
func (s *Server) serveWrite(w http.ResponseWriter, r *http.Request) {
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		refuse(w, http.StatusUnsupportedMediaType, "a write is sent as application/json")
		return
	}
	if origin := "http://" + s.host; len(r.Header.Values("Origin")) > 0 && r.Header.Get("Origin") != origin {
		refuse(w, http.StatusForbidden, "a write comes from "+origin+" alone")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		status := http.StatusBadRequest
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		refuse(w, status, err.Error())
		return
	}
	request, err := decodeWriteRequest(body)
	if err != nil {
		refuse(w, http.StatusBadRequest, err.Error())
		return
	}

	warning, err := s.applyWrite(request)
	var stale *boardengine.StaleEntryError
	switch {
	case errors.As(err, &stale):
		answer(w, http.StatusConflict, map[string]any{"ok": false, "error": stale.Error(), "entry": stale.Fresh})
		return
	case err != nil:
		refuse(w, http.StatusUnprocessableEntity, err.Error())
		return
	}

	view, err := s.config.Board.View()
	if err != nil {
		refuse(w, http.StatusInternalServerError, "the write was saved, but the board could not be read back: "+err.Error()+": way forward: reload the page")
		return
	}
	saved := map[string]any{"ok": true, "entry": entryOf(view, request.Slug)}
	if warning != "" {
		saved["warning"] = warning
	}
	answer(w, http.StatusOK, saved)
}

// serveFile answers the board file name as plain text, only when the current view lists it.
func (s *Server) serveFile(w http.ResponseWriter, name string) {
	view, err := s.config.Board.View()
	if err != nil {
		refuse(w, http.StatusInternalServerError, err.Error())
		return
	}
	var listed []string
	for _, project := range view.Projects {
		listed = append(listed, project.DesignFile)
	}
	for _, entry := range view.Entries {
		listed = append(listed, entry.DesignFile, entry.DecisionFile)
	}
	if name == "" || !slices.Contains(listed, name) {
		refuse(w, http.StatusNotFound, "not found")
		return
	}
	content, err := os.ReadFile(filepath.Join(s.config.BoardPath, name))
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, fs.ErrNotExist) {
			status = http.StatusNotFound
		}
		refuse(w, status, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write(content)
}

// answer writes body as the JSON response with the status.
func answer(w http.ResponseWriter, status int, body map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// The status is sent already, so a failed write to a gone client has no one to report to.
	_ = json.NewEncoder(w).Encode(body)
}

// refuse writes a refusal with the status and message as the JSON response.
func refuse(w http.ResponseWriter, status int, message string) {
	answer(w, status, map[string]any{"ok": false, "error": message})
}

// inlineElements match the page's inline script and style elements, capturing each one's content.
// An element with an attribute, such as a script loading a file, is not inline.
var (
	inlineScript = regexp.MustCompile(`(?s)<script>(.*?)</script>`)
	inlineStyle  = regexp.MustCompile(`(?s)<style>(.*?)</style>`)
)

// contentSecurityPolicy returns the policy page is served under.
// It allows page's inline script and style elements by the hashes of their content, and requests to its own origin.
func contentSecurityPolicy(page []byte) string {
	hashes := func(element *regexp.Regexp) string {
		var sources []string
		for _, match := range element.FindAllSubmatch(page, -1) {
			sum := sha256.Sum256(match[1])
			sources = append(sources, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
		}
		return strings.Join(sources, " ")
	}
	return "default-src 'none'; script-src " + hashes(inlineScript) + "; style-src " + hashes(inlineStyle) +
		"; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
}
