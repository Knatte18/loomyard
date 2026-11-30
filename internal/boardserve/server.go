// server.go holds the HTTP handler and its transport checks.
// It serves the page, the board's view with its long poll, and the file route.

package boardserve

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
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

// The routes the handler serves; the viewer page spells the same paths.
const (
	routePage  = "/"
	routeBoard = "/api/board"
	routeWrite = "/api/write"
	routeFile  = "/file/"
)

// apiPrefix opens every route that needs the bearer token and counts as use of the server.
const apiPrefix = "/api/"

// maxBodyBytes caps the body of a write request.
const maxBodyBytes = 1 << 20

// loopbackHost is the only address the server is reached by.
const loopbackHost = "127.0.0.1"

// hostAddress is the host and port a request to a server on port names.
func hostAddress(port int) string {
	return net.JoinHostPort(loopbackHost, strconv.Itoa(port))
}

// ServerConfig is what a Server serves and what it holds its requests to.
type ServerConfig struct {
	// Board is the board the server reads and writes.
	Board *boardengine.Board
	// BoardPath is the board's directory, which holds the files the file route serves.
	BoardPath string
	// Token is the secret every route but the page requires.
	Token string
	// Port is the loopback port the server is bound to.
	Port int
	// PollBound is the longest a long poll waits for a change.
	PollBound time.Duration
	// Now is the clock the server times its API requests with.
	Now func() time.Time
}

// Server is the board's HTTP handler.
// It is safe for concurrent use.
type Server struct {
	cfg  ServerConfig
	page []byte
	csp  string

	// draining is closed once the server stops holding long polls.
	draining  chan struct{}
	drainOnce sync.Once

	// mu guards the fields below.
	mu       sync.Mutex
	revision string
	// changed is closed and replaced each time revision changes.
	changed     chan struct{}
	lastRequest time.Time
}

// NewServer returns a handler over cfg's board, standing at the board's current revision.
// It returns an error when the revision cannot be read.
func NewServer(cfg ServerConfig) (*Server, error) {
	revision, err := boardengine.BoardRevision(cfg.BoardPath)
	if err != nil {
		return nil, err
	}
	page := boardengine.ViewerPage()
	return &Server{
		cfg:      cfg,
		page:     page,
		csp:      contentSecurityPolicy(page),
		draining: make(chan struct{}),
		revision: revision,
		changed:  make(chan struct{}),
	}, nil
}

// BoardChanged records revision as the board's current one and wakes every waiting long poll.
func (s *Server) BoardChanged(revision string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revision = revision
	close(s.changed)
	s.changed = make(chan struct{})
}

// beginDrain answers every waiting long poll "unchanged" at once, and every later one that would wait.
func (s *Server) beginDrain() {
	s.drainOnce.Do(func() { close(s.draining) })
}

// lastAPIRequest is the time of the latest API request, zero before the first.
func (s *Server) lastAPIRequest() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastRequest
}

// currentRevision returns the board's revision with the channel that closes when it changes.
func (s *Server) currentRevision() (string, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revision, s.changed
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	path := r.URL.Path
	isAPI := strings.HasPrefix(path, apiPrefix)
	if isAPI {
		now := s.cfg.Now()
		s.mu.Lock()
		s.lastRequest = now
		s.mu.Unlock()
	}

	if r.Host != hostAddress(s.cfg.Port) {
		refuse(w, http.StatusMisdirectedRequest, "the request names another host than the board server's address")
		return
	}
	isFile := strings.HasPrefix(path, routeFile)
	if (isAPI && !secretsMatch(r.Header.Get("Authorization"), "Bearer "+s.cfg.Token)) ||
		(isFile && !secretsMatch(r.URL.Query().Get("t"), s.cfg.Token)) {
		refuse(w, http.StatusUnauthorized, "the request carries no valid token")
		return
	}

	switch {
	case r.Method == http.MethodGet && path == routePage:
		s.servePage(w)
	case r.Method == http.MethodGet && path == routeBoard:
		s.serveBoard(w, r)
	case r.Method == http.MethodGet && isFile:
		s.serveFile(w, strings.TrimPrefix(path, routeFile))
	case r.Method == http.MethodPost && path == routeWrite:
		s.serveWrite(w, r)
	default:
		refuse(w, http.StatusNotFound, "not found")
	}
}

// secretsMatch reports whether got equals want, in time that does not depend on where they differ.
func secretsMatch(got, want string) bool {
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// answer writes body as the JSON response with status.
func answer(w http.ResponseWriter, status int, body map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// The status line is out, so a failed write means the client left and there is no one to tell.
	_ = json.NewEncoder(w).Encode(body)
}

// refuse writes a JSON refusal that carries no entry.
func refuse(w http.ResponseWriter, status int, message string) {
	answer(w, status, map[string]any{"ok": false, "error": message})
}

func (s *Server) servePage(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", s.csp)
	_, _ = w.Write(s.page)
}

// inlineElementPattern matches a script or style element with no attributes, capturing its name and content.
var inlineElementPattern = regexp.MustCompile(`(?s)<(script|style)>(.*?)</(?:script|style)>`)

// contentSecurityPolicy returns the policy that limits what page may load and run.
// It allows page's own inline scripts and styles, each by its hash, and connections to its own origin.
// It allows nothing else.
func contentSecurityPolicy(page []byte) string {
	// A browser hashes an element's content after it has turned every CRLF into LF.
	normalized := bytes.ReplaceAll(page, []byte("\r\n"), []byte("\n"))
	sources := map[string][]string{}
	for _, element := range inlineElementPattern.FindAllSubmatch(normalized, -1) {
		sum := sha256.Sum256(element[2])
		name := string(element[1])
		sources[name] = append(sources[name], "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
	}
	return "default-src 'none'; script-src " + strings.Join(sources["script"], " ") +
		"; style-src " + strings.Join(sources["style"], " ") +
		"; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
}

// serveBoard answers the board's view with its revision.
// A request whose after parameter is the current revision first waits for another one.
func (s *Server) serveBoard(w http.ResponseWriter, r *http.Request) {
	revision, changed := s.currentRevision()
	if query := r.URL.Query(); query.Has("after") {
		after := query.Get("after")
		bound := time.NewTimer(s.cfg.PollBound)
		defer bound.Stop()
		unchanged := func() {
			answer(w, http.StatusOK, map[string]any{"ok": true, "unchanged": true, "revision": after})
		}
		for revision == after {
			select {
			case <-changed:
				revision, changed = s.currentRevision()
			case <-s.draining:
				unchanged()
				return
			case <-bound.C:
				unchanged()
				return
			case <-r.Context().Done():
				return
			}
		}
	}

	// The revision was read before the view, so the view is never older than the revision it is answered with.
	view, err := s.cfg.Board.View()
	if err != nil {
		refuse(w, http.StatusInternalServerError, err.Error())
		return
	}
	answer(w, http.StatusOK, map[string]any{"ok": true, "revision": revision, "board": view})
}

// serveFile serves the board file name as plain text, only while the board's view lists it.
func (s *Server) serveFile(w http.ResponseWriter, name string) {
	view, err := s.cfg.Board.View()
	if err != nil {
		refuse(w, http.StatusInternalServerError, err.Error())
		return
	}
	if strings.ContainsAny(name, `/\`) || !viewListsFile(view, name) {
		refuse(w, http.StatusNotFound, "not found")
		return
	}
	content, err := os.ReadFile(filepath.Join(s.cfg.BoardPath, name))
	if errors.Is(err, fs.ErrNotExist) {
		refuse(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		refuse(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write(content)
}

// viewListsFile reports whether an entry or project of view names the file.
func viewListsFile(view boardengine.BoardView, name string) bool {
	if name == "" {
		return false
	}
	return slices.ContainsFunc(view.Entries, func(e boardengine.ViewEntry) bool {
		return e.DesignFile == name || e.DecisionFile == name
	}) || slices.ContainsFunc(view.Projects, func(p boardengine.ViewProject) bool {
		return p.DesignFile == name
	})
}
