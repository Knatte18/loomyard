// server.go serves the board's HTTP routes: the page, the projection with its long poll, and the file route.
// Every request passes the Host check; each route then passes the token check its path requires.

package boardserve

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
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

// Route paths the server answers.
// The page spells the API paths, and the server's test pins that it holds each one.
const (
	routePage  = "/"
	routeBoard = "/api/board"
	routeWrite = "/api/write"
	routeFile  = "/file/"
)

// apiPrefix opens the routes whose requests carry the token in an Authorization header.
const apiPrefix = "/api/"

// bearerScheme opens an Authorization header that carries the token.
const bearerScheme = "Bearer "

// fileTokenParam is the query parameter that carries the token on the file route.
const fileTokenParam = "t"

// maxBodyBytes caps the body a write request may carry.
const maxBodyBytes = 1 << 20

// The page's inline elements, whose contents its policy hashes, and the attribute that marks an external script.
var (
	inlineScriptPattern = regexp.MustCompile(`(?is)<script(\s[^>]*)?>(.*?)</script>`)
	inlineStylePattern  = regexp.MustCompile(`(?is)<style(\s[^>]*)?>(.*?)</style>`)
	srcAttributePattern = regexp.MustCompile(`(?i)\ssrc\s*=`)
)

// ServerConfig is what NewServer needs to build the board server's handler.
// It names the board and its path, the token requests must carry and the port the server listens on.
// It also sets the longest a long poll waits and the clock that stamps API requests.
type ServerConfig struct {
	Board     *boardengine.Board
	BoardPath string
	Token     string
	Port      int
	PollBound time.Duration
	Now       func() time.Time
}

// Server is the board's HTTP handler.
// It is safe for concurrent use.
type Server struct {
	board     *boardengine.Board
	boardPath string
	token     string
	host      string
	origin    string
	pollBound time.Duration
	now       func() time.Time
	page      string
	policy    string

	// refreshing serializes refreshRevision, so a revision read earlier never replaces one read later.
	refreshing sync.Mutex

	// mu guards the fields below, which the requests, refreshRevision and beginDrain share.
	mu       sync.Mutex
	revision string
	// changed is closed and replaced at each change of revision, so every waiting long poll wakes.
	changed chan struct{}
	// drain is closed by beginDrain, which wakes every waiting long poll at once.
	drain    chan struct{}
	draining bool
	lastAPI  time.Time
}

// NewServer returns the handler cfg describes.
// It reads the board's revision from board.json and computes the page's content policy from the embedded page.
func NewServer(cfg ServerConfig) (*Server, error) {
	revision, err := boardengine.BoardRevision(cfg.BoardPath)
	if err != nil {
		return nil, fmt.Errorf("read the board revision: %w", err)
	}
	page := boardengine.ViewerPage()
	host := loopbackHost + ":" + strconv.Itoa(cfg.Port)
	return &Server{
		board:     cfg.Board,
		boardPath: cfg.BoardPath,
		token:     cfg.Token,
		host:      host,
		origin:    "http://" + host,
		pollBound: cfg.PollBound,
		now:       cfg.Now,
		page:      page,
		policy:    contentSecurityPolicy(page),
		revision:  revision,
		changed:   make(chan struct{}),
		drain:     make(chan struct{}),
	}, nil
}

// ServeHTTP answers one request.
// It runs the Host check, then the token check its route requires, then the route.
// Every response carries the no-store and nosniff headers, and none carries a CORS header.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	path := r.URL.Path
	if strings.HasPrefix(path, apiPrefix) {
		s.touch()
	}
	if r.Host != s.host {
		writeError(w, http.StatusMisdirectedRequest, "the request's Host is not the board server's address")
		return
	}
	switch {
	case strings.HasPrefix(path, apiPrefix):
		if !s.tokenOK(bearerToken(r)) {
			writeError(w, http.StatusUnauthorized, "the request lacks the board server's token in its Authorization header")
			return
		}
		s.serveAPI(w, r)
	case strings.HasPrefix(path, routeFile):
		if !s.tokenOK(r.URL.Query().Get(fileTokenParam)) {
			writeError(w, http.StatusUnauthorized, "the file request lacks the board server's token in its t parameter")
			return
		}
		s.serveFile(w, r, strings.TrimPrefix(path, routeFile))
	case path == routePage:
		s.servePage(w, r)
	default:
		writeError(w, http.StatusNotFound, "no board server route is "+path)
	}
}

// refreshRevision reads the board's revision from board.json, stores it and returns it.
// A revision other than the stored one wakes every waiting long poll.
func (s *Server) refreshRevision() (string, error) {
	s.refreshing.Lock()
	defer s.refreshing.Unlock()
	revision, err := boardengine.BoardRevision(s.boardPath)
	if err != nil {
		return "", fmt.Errorf("the board revision could not be read: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if revision != s.revision {
		s.revision = revision
		close(s.changed)
		s.changed = make(chan struct{})
	}
	return revision, nil
}

// storedRevision returns the board revision the server last stored.
func (s *Server) storedRevision() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revision
}

// beginDrain makes every waiting long poll answer "unchanged" at once.
// A later long poll that asks for the current revision gets the same answer without waiting.
func (s *Server) beginDrain() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.draining {
		return
	}
	s.draining = true
	close(s.drain)
}

// lastAPIRequest returns when the last /api request arrived, by the server's clock.
// It returns the zero time when none has.
func (s *Server) lastAPIRequest() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastAPI
}

// touch records that an /api request arrived now.
func (s *Server) touch() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastAPI = s.now()
}

// tokenOK reports whether given is the server's token, compared in constant time.
func (s *Server) tokenOK(given string) bool {
	return given != "" && subtle.ConstantTimeCompare([]byte(given), []byte(s.token)) == 1
}

// serveAPI routes an /api request whose token passed.
func (s *Server) serveAPI(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == routeBoard && r.Method == http.MethodGet:
		s.serveBoard(w, r)
	case r.URL.Path == routeWrite && r.Method == http.MethodPost:
		s.serveWrite(w, r)
	case r.URL.Path == routeBoard || r.URL.Path == routeWrite:
		writeError(w, http.StatusMethodNotAllowed, "that method is not allowed on "+r.URL.Path)
	default:
		writeError(w, http.StatusNotFound, "no board API route is "+r.URL.Path)
	}
}

// servePage answers GET / with the embedded page and its content policy.
func (s *Server) servePage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "that method is not allowed on "+routePage)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", s.policy)
	_, _ = w.Write([]byte(s.page))
}

// serveBoard answers GET /api/board with the projection and the board's revision.
// After names the revision the page holds; while it equals the current one, the request waits for a change.
func (s *Server) serveBoard(w http.ResponseWriter, r *http.Request) {
	revision, unchanged := s.awaitChange(r.Context(), r.URL.Query().Get("after"))
	if unchanged {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "unchanged": true, "revision": revision})
		return
	}
	view, err := s.board.View()
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("read the board: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "revision": revision, "board": view})
}

// awaitChange returns the revision to answer with, and whether the answer is "unchanged".
// It waits only when after equals the current revision and the server is not draining;
// it stops waiting at a change, the drain, the poll bound or the end of the request.
func (s *Server) awaitChange(ctx context.Context, after string) (string, bool) {
	s.mu.Lock()
	revision := s.revision
	switch {
	case after == "" || after != revision:
		s.mu.Unlock()
		return revision, false
	case s.draining:
		s.mu.Unlock()
		return revision, true
	}
	changed, drain := s.changed, s.drain
	s.mu.Unlock()

	timer := time.NewTimer(s.pollBound)
	defer timer.Stop()
	select {
	case <-changed:
	case <-drain:
	case <-timer.C:
	case <-ctx.Done():
	}

	s.mu.Lock()
	revision = s.revision
	s.mu.Unlock()
	return revision, revision == after
}

// serveFile answers GET /file/<name> with a design or decision file the current projection lists.
func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, name string) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "that method is not allowed on the file route")
		return
	}
	view, err := s.board.View()
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("read the board: %v", err))
		return
	}
	if !slices.Contains(listedFiles(view), name) {
		writeError(w, http.StatusNotFound, fmt.Sprintf("the board lists no file %q", name))
		return
	}
	data, err := os.ReadFile(filepath.Join(s.boardPath, name))
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, fs.ErrNotExist) {
			status = http.StatusNotFound
		}
		writeError(w, status, fmt.Sprintf("read %q: %v", name, err))
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write(data)
}

// listedFiles returns the design and decision file names view lists, those of the projects and of the entries.
func listedFiles(view boardengine.BoardView) []string {
	var names []string
	for _, project := range view.Projects {
		if project.DesignFile != "" {
			names = append(names, project.DesignFile)
		}
	}
	for _, entry := range view.Entries {
		for _, name := range []string{entry.DesignFile, entry.DecisionFile} {
			if name != "" {
				names = append(names, name)
			}
		}
	}
	return names
}

// bearerToken returns the token an Authorization header carries, or "" when the header carries none.
func bearerToken(r *http.Request) string {
	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, bearerScheme) {
		return ""
	}
	return strings.TrimPrefix(header, bearerScheme)
}

// contentSecurityPolicy returns the page's policy: each inline script and style element's content, by its SHA-256 hash.
// It names no unsafe-inline, so only the page's own inline elements run and style.
func contentSecurityPolicy(page string) string {
	scripts := inlineSources(page, inlineScriptPattern)
	styles := inlineSources(page, inlineStylePattern)
	return "default-src 'none'; script-src " + hashSources(scripts) + "; style-src " + hashSources(styles) +
		"; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
}

// inlineSources returns the content of each element pattern matches that carries no src attribute.
func inlineSources(page string, pattern *regexp.Regexp) []string {
	var contents []string
	for _, match := range pattern.FindAllStringSubmatch(page, -1) {
		if srcAttributePattern.MatchString(match[1]) {
			continue
		}
		contents = append(contents, match[2])
	}
	return contents
}

// hashSources returns the CSP source list of contents: one sha256 hash each, or 'none' when there are none.
func hashSources(contents []string) string {
	if len(contents) == 0 {
		return "'none'"
	}
	sources := make([]string, len(contents))
	for i, content := range contents {
		sum := sha256.Sum256([]byte(content))
		sources[i] = "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	}
	return strings.Join(sources, " ")
}

// writeJSON writes body as JSON with the status given.
func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// writeError writes the refusal message as the envelope {"ok":false,"error":...}.
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": message})
}
