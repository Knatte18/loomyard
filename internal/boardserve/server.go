// server.go holds the board server's configuration, its state and its Host, token and origin checks.
// It also holds the routes for the page, the projection and a file, and the long poll that waits for a board change.

package boardserve

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
)

const (
	// routePage serves the viewer page.
	routePage = "/"
	// routeBoard serves the board's projection and revision; after=<revision> holds the answer until a change.
	routeBoard = "/api/board"
	// routeWrite takes one page operation as a JSON body.
	routeWrite = "/api/write"
	// routeFile serves the design or decision file named after it, when the projection lists that file.
	routeFile = "/file/"
	// maxBodyBytes caps the body of a write.
	maxBodyBytes = 1 << 20
	// loopbackHost is the address the server listens on and every address of it names.
	loopbackHost = "127.0.0.1"
	// tokenParam names the token in the file route's query and in the page address's fragment.
	tokenParam = "t"
)

// ServerConfig is the configuration of a board server.
type ServerConfig struct {
	// Board reads and writes the hub's board.
	Board *boardengine.Board
	// BoardPath is the board directory, which holds board.json and the design and decision files.
	BoardPath string
	// Token is the secret every /api request and every file request must present.
	Token string
	// Port is the loopback port the server is bound to, which its Host and Origin checks name.
	Port int
	// LongPollBound is how long a GET /api/board holds an unchanged board before it answers "unchanged".
	LongPollBound time.Duration
	// Now is the clock that records when an /api request arrived; nil is the wall clock.
	Now func() time.Time
}

// Server serves one board over loopback.
// It keeps the board's revision, the hex SHA-256 of board.json, and wakes its waiting long polls when that changes.
type Server struct {
	board         *boardengine.Board
	boardPath     string
	token         string
	port          int
	longPollBound time.Duration
	now           func() time.Time
	// csp is the viewer page's Content-Security-Policy, computed once from the embedded page.
	csp string

	// mu guards the fields below.
	mu       sync.Mutex
	revision string
	// wake is closed and replaced at each signal, so every waiter re-reads the state.
	wake     chan struct{}
	draining bool
	lastAPI  time.Time
}

// NewServer returns the server for cfg, with its revision read from the board as it stands.
func NewServer(cfg ServerConfig) (*Server, error) {
	revision, err := boardengine.BoardRevision(cfg.BoardPath)
	if err != nil {
		return nil, err
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &Server{
		board:         cfg.Board,
		boardPath:     cfg.BoardPath,
		token:         cfg.Token,
		port:          cfg.Port,
		longPollBound: cfg.LongPollBound,
		now:           now,
		csp:           contentSecurityPolicy(boardengine.ViewerPage()),
		revision:      revision,
		wake:          make(chan struct{}),
	}, nil
}

// ServeHTTP answers one request.
// It checks the Host, then the token, then routes the request; a write also checks its content type, origin and size.
// Every answer carries the no-store and nosniff headers and no CORS header.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Host != s.host() {
		writeError(w, http.StatusMisdirectedRequest, "the request's Host is not the server's address")
		return
	}
	isFile := strings.HasPrefix(r.URL.Path, routeFile)
	isAPI := strings.HasPrefix(r.URL.Path, "/api/")
	if (isFile || isAPI) && !s.authorized(r) {
		writeError(w, http.StatusUnauthorized, "the request carries no token, or a wrong one")
		return
	}
	if isAPI {
		s.recordRequest()
	}
	switch {
	case r.URL.Path == routePage:
		s.servePage(w, r)
	case r.URL.Path == routeBoard:
		s.serveBoard(w, r)
	case r.URL.Path == routeWrite:
		s.serveWrite(w, r)
	case isFile:
		s.serveFile(w, r)
	default:
		writeError(w, http.StatusNotFound, "no such route")
	}
}

// BoardChanged reads the board's revision again and wakes every waiting long poll.
// A poll whose revision still matches keeps waiting.
func (s *Server) BoardChanged() error {
	revision, err := boardengine.BoardRevision(s.boardPath)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revision = revision
	s.signal()
	return nil
}

// beginDrain makes every waiting long poll answer "unchanged" at once, and makes every later one answer at once too.
func (s *Server) beginDrain() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.draining = true
	s.signal()
}

// lastAPIRequest returns when the last /api request arrived.
func (s *Server) lastAPIRequest() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastAPI
}

// recordRequest notes the arrival of an /api request.
func (s *Server) recordRequest() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastAPI = s.now()
}

// currentRevision returns the board's revision as the server holds it.
func (s *Server) currentRevision() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revision
}

// signal wakes every waiter.
// The caller holds mu.
func (s *Server) signal() {
	close(s.wake)
	s.wake = make(chan struct{})
}

// host is the Host a request must name, the loopback address of the server's port.
func (s *Server) host() string {
	return loopbackHost + ":" + strconv.Itoa(s.port)
}

// origin is the only Origin a write may carry.
func (s *Server) origin() string {
	return "http://" + s.host()
}

// authorized reports whether r presents the token.
// The file route takes it in its t query parameter, and every /api request in its bearer authorization header.
func (s *Server) authorized(r *http.Request) bool {
	if strings.HasPrefix(r.URL.Path, routeFile) {
		return s.tokenMatches(r.URL.Query().Get(tokenParam))
	}
	bearer, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return found && s.tokenMatches(bearer)
}

// tokenMatches compares presented with the token in constant time.
func (s *Server) tokenMatches(presented string) bool {
	return subtle.ConstantTimeCompare([]byte(presented), []byte(s.token)) == 1
}

// servePage serves the viewer page under its Content-Security-Policy.
func (s *Server) servePage(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet) {
		return
	}
	w.Header().Set("Content-Security-Policy", s.csp)
	writeBody(w, http.StatusOK, "text/html; charset=utf-8", []byte(boardengine.ViewerPage()))
}

// serveBoard answers the projection.
// With an after parameter equal to the current revision it holds the answer until a change, the bound, or a drain;
// the revision of an absent board.json is empty, and an empty after holds on it too.
func (s *Server) serveBoard(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet) {
		return
	}
	query := r.URL.Query()
	after := query.Get("after")
	if query.Has("after") && after == s.currentRevision() && !s.waitForChange(r.Context(), after) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "unchanged": true, "revision": s.currentRevision()})
		return
	}
	// Read before the view: a change in between leaves an older revision, which costs one extra poll,
	// where a newer one would hide the change from the page.
	revision := s.currentRevision()
	view, err := s.board.View()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "revision": revision, "board": view})
}

// waitForChange holds until the revision differs from after, the bound passes, the request ends or a drain begins.
// It reports whether the revision changed.
func (s *Server) waitForChange(ctx context.Context, after string) bool {
	timer := time.NewTimer(s.longPollBound)
	defer timer.Stop()
	for {
		s.mu.Lock()
		if s.draining {
			s.mu.Unlock()
			return false
		}
		if s.revision != after {
			s.mu.Unlock()
			return true
		}
		wake := s.wake
		s.mu.Unlock()
		select {
		case <-wake:
		case <-timer.C:
			return false
		case <-ctx.Done():
			return false
		}
	}
}

// serveFile serves a design or decision file the projection lists, as text.
// Any other name, one holding a separator included, is not found.
func (s *Server) serveFile(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet) {
		return
	}
	name := strings.TrimPrefix(r.URL.Path, routeFile)
	view, err := s.board.View()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !listsFile(view, name) {
		writeError(w, http.StatusNotFound, "no such file on the board")
		return
	}
	data, err := os.ReadFile(filepath.Join(s.boardPath, name))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeBody(w, http.StatusOK, "text/plain; charset=utf-8", data)
}

// listsFile reports whether view lists name as the design or decision file of a project or an entry.
func listsFile(view boardengine.BoardView, name string) bool {
	if name == "" {
		return false
	}
	for _, project := range view.Projects {
		if project.DesignFile == name {
			return true
		}
	}
	for _, entry := range view.Entries {
		if entry.DesignFile == name || entry.DecisionFile == name {
			return true
		}
	}
	return false
}

// requireMethod answers 405 and reports false unless r has the method.
func requireMethod(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method == method {
		return true
	}
	writeError(w, http.StatusMethodNotAllowed, fmt.Sprintf("this route takes %s", method))
	return false
}

// writeBody sends one answer with its status and content type.
// A failed write to the client leaves no answer to correct, so its error is not reported.
func writeBody(w http.ResponseWriter, status int, contentType string, body []byte) {
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// writeJSON sends body as the JSON answer with status.
func writeJSON(w http.ResponseWriter, status int, body any) {
	data, err := json.Marshal(body)
	if err != nil {
		panic(fmt.Errorf("encode an answer: %w", err))
	}
	writeBody(w, status, "application/json", data)
}

// writeError sends the JSON refusal with status and message.
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, errorBody(message))
}

// errorBody is the JSON envelope of a refusal.
func errorBody(message string) map[string]any {
	return map[string]any{"ok": false, "error": message}
}
