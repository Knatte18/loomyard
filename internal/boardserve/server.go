// server.go implements Server, the board server's HTTP handler.
// It holds the request checks, the page, the projection, the long poll and the file route.

package boardserve

import (
	"context"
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

// The paths of the server's routes; routeFile is followed by a file name.
const (
	routePage  = "/"
	routeBoard = "/api/board"
	routeWrite = "/api/write"
	routeFile  = "/file/"
)

const (
	// apiPrefix starts every route that needs the bearer token.
	apiPrefix = "/api/"
	// loopbackHost is the one address the server is reached at.
	loopbackHost = "127.0.0.1"
	// maxBodyBytes bounds the body of a write.
	maxBodyBytes = 1 << 20
)

// ServerConfig is what a Server serves and whom it admits.
type ServerConfig struct {
	Board *boardengine.Board
	// BoardPath is the board directory Board reads and writes.
	BoardPath string
	// Token is the secret every data route and write demands.
	Token string
	// Port is the loopback port the server is bound to.
	Port int
	// LongPoll bounds how long a request waits for the board to change.
	LongPoll time.Duration
	// Now is the clock request times are recorded by.
	Now func() time.Time
}

// Server is the board server's HTTP handler.
// It is safe for concurrent use.
type Server struct {
	config ServerConfig
	policy string

	mu       sync.Mutex
	revision string
	// changed is closed and replaced each time the revision is set.
	changed chan struct{}
	// drained is closed once the server drains.
	drained     chan struct{}
	lastRequest time.Time
}

// NewServer returns the handler for config, at the board's current revision.
func NewServer(config ServerConfig) (*Server, error) {
	revision, err := boardengine.BoardRevision(config.BoardPath)
	if err != nil {
		return nil, err
	}
	return &Server{
		config:   config,
		policy:   contentSecurityPolicy(boardengine.ViewerPage()),
		revision: revision,
		changed:  make(chan struct{}),
		drained:  make(chan struct{}),
	}, nil
}

// BoardChanged records that the board now stands at revision and wakes every waiting long poll.
func (s *Server) BoardChanged(revision string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revision = revision
	close(s.changed)
	s.changed = make(chan struct{})
}

// beginDrain answers every waiting long poll "unchanged" at once, and every later one without a wait.
func (s *Server) beginDrain() {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.drained:
	default:
		close(s.drained)
	}
}

// lastAPIRequest returns when the latest /api request arrived, zero before the first.
func (s *Server) lastAPIRequest() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastRequest
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	if r.Host != s.address() {
		refuse(w, http.StatusMisdirectedRequest, "the request names another address than this server's")
		return
	}
	path := r.URL.Path
	switch {
	case strings.HasPrefix(path, apiPrefix):
		s.serveAPI(w, r)
	case strings.HasPrefix(path, routeFile):
		if !s.admits(r.URL.Query().Get("t")) {
			refuse(w, http.StatusUnauthorized, "missing or wrong token")
			return
		}
		if allow(w, r, http.MethodGet) {
			s.serveFile(w, strings.TrimPrefix(path, routeFile))
		}
	case path == routePage:
		if allow(w, r, http.MethodGet) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Security-Policy", s.policy)
			_, _ = w.Write(boardengine.ViewerPage())
		}
	default:
		refuse(w, http.StatusNotFound, "not found")
	}
}

// address is the Host a request to this server carries.
func (s *Server) address() string {
	return net.JoinHostPort(loopbackHost, strconv.Itoa(s.config.Port))
}

// admits reports whether token is the server's, in time that does not depend on where they differ.
func (s *Server) admits(token string) bool {
	return subtle.ConstantTimeCompare([]byte(token), []byte(s.config.Token)) == 1
}

func (s *Server) serveAPI(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.lastRequest = s.config.Now()
	s.mu.Unlock()

	token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !bearer || !s.admits(token) {
		refuse(w, http.StatusUnauthorized, "missing or wrong token")
		return
	}
	switch r.URL.Path {
	case routeBoard:
		if allow(w, r, http.MethodGet) {
			s.serveBoard(w, r)
		}
	case routeWrite:
		if allow(w, r, http.MethodPost) {
			s.serveWrite(w, r)
		}
	default:
		refuse(w, http.StatusNotFound, "not found")
	}
}

func (s *Server) serveBoard(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	// The revision is read before the projection, so a change between the two is reported by the next poll.
	revision, changed := s.awaitRevision(r.Context(), query.Has("after"), query.Get("after"))
	if !changed {
		respond(w, http.StatusOK, map[string]any{"ok": true, "unchanged": true, "revision": revision})
		return
	}
	view, err := s.config.Board.View()
	if err != nil {
		refuse(w, http.StatusInternalServerError, err.Error())
		return
	}
	respond(w, http.StatusOK, map[string]any{"ok": true, "revision": revision, "board": view})
}

// awaitRevision returns the current revision and whether the caller, which holds after, is due the board.
// A caller that holds the current revision waits for another one, up to the long-poll bound.
func (s *Server) awaitRevision(ctx context.Context, polling bool, after string) (revision string, due bool) {
	bound := time.NewTimer(s.config.LongPoll)
	defer bound.Stop()
	for {
		s.mu.Lock()
		revision, changed := s.revision, s.changed
		s.mu.Unlock()
		if !polling || revision != after {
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

// serveFile serves name from the board directory when the current projection names it.
func (s *Server) serveFile(w http.ResponseWriter, name string) {
	view, err := s.config.Board.View()
	if err != nil {
		refuse(w, http.StatusInternalServerError, err.Error())
		return
	}
	var names []string
	for _, project := range view.Projects {
		names = append(names, project.DesignFile)
	}
	for _, entry := range view.Entries {
		names = append(names, entry.DesignFile, entry.DecisionFile)
	}
	if name == "" || strings.ContainsAny(name, `/\`) || !slices.Contains(names, name) {
		refuse(w, http.StatusNotFound, "not found")
		return
	}
	content, err := os.ReadFile(filepath.Join(s.config.BoardPath, name))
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

// allow reports whether r uses method, and refuses it when it does not.
func allow(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method == method {
		return true
	}
	w.Header().Set("Allow", method)
	refuse(w, http.StatusMethodNotAllowed, "method not allowed")
	return false
}

// respond writes body as the JSON answer under status.
func respond(w http.ResponseWriter, status int, body map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// The one failure left is a client that went away, which has no one to tell.
	_ = json.NewEncoder(w).Encode(body)
}

// refuse answers a request that is not served, with why.
func refuse(w http.ResponseWriter, status int, message string) {
	respond(w, status, map[string]any{"ok": false, "error": message})
}

var (
	inlineScript = regexp.MustCompile(`(?s)<script>(.*?)</script>`)
	inlineStyle  = regexp.MustCompile(`(?s)<style>(.*?)</style>`)
)

// contentSecurityPolicy is the policy page is served under.
// It admits the page's inline scripts and styles by hash, requests to its own origin, and nothing else.
func contentSecurityPolicy(page []byte) string {
	// A browser turns CRLF into LF before it hashes an element's content.
	text := strings.ReplaceAll(string(page), "\r\n", "\n")
	hashes := func(element *regexp.Regexp) string {
		var sources []string
		for _, match := range element.FindAllStringSubmatch(text, -1) {
			sum := sha256.Sum256([]byte(match[1]))
			sources = append(sources, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
		}
		return strings.Join(sources, " ")
	}
	return "default-src 'none'; script-src " + hashes(inlineScript) + "; style-src " + hashes(inlineStyle) +
		"; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
}
