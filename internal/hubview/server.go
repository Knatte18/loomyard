// server.go is the hub view's HTTP handler: what it is built from, the request checks of its trust boundary,
// and the routes that serve no hub's page.

package hubview

import (
	"crypto/subtle"
	"embed"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
)

const (
	// HubsRoute takes a POST that adds the hub path in the form field [HubsPathField] to the handed hubs.
	HubsRoute = "/hubs"
	// HubsPathField is the form field that holds the posted hub path.
	HubsPathField = "path"
)

// authRoute is the one route that needs no cookie, since it sets it.
const authRoute = "/auth"

// loopbackHost is the address of the only Host the server answers.
const loopbackHost = "127.0.0.1"

// contentSecurityPolicy admits scripts, styles and requests of the server's own origin only.
// It also lets no page put the server's pages in a frame.
const contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; " +
	"base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

//go:embed static
var staticFiles embed.FS

// staticContentTypes names the content type of each kind of static file by its extension.
// The responses tell the browser not to guess one.
var staticContentTypes = map[string]string{
	".css":     "text/css; charset=utf-8",
	".js":      "text/javascript; charset=utf-8",
	".LICENSE": "text/plain; charset=utf-8",
}

// CookieName returns the name of the cookie that carries the token of the server on port.
// A browser sends a cookie of the loopback address to every port.
// The name holds the port so that two servers never overwrite each other's cookie.
func CookieName(port int) string {
	return "lym_view_" + strconv.Itoa(port)
}

// Origin returns the origin of the server on port: the scheme and address its own pages are served from.
func Origin(port int) string {
	return "http://" + loopbackHost + ":" + strconv.Itoa(port)
}

// ServerConfig holds what a Server is built from.
type ServerConfig struct {
	// Token is the secret the cookie of every request carries.
	Token string
	// Port is the bound loopback port, which the Host and Origin checks name.
	Port int
	// Handed holds the hub paths handed to an earlier server, which the new one keeps.
	Handed []string
	// ListHubs returns every hub of the machine, the handed ones included.
	// It runs on each request that shows hubs.
	ListHubs func(handed []string) []Hub
	// CheckHub resolves a handed path to its absolute form, or refuses it with the cause.
	CheckHub func(path string) (string, error)
	// HandedChanged persists the list of handed hub paths.
	HandedChanged func(handed []string) error
	// Now is the clock the server stamps authorized requests with;
	// nil is the wall clock.
	Now func() time.Time
	// LymBinary names the binary an action's child runs.
	LymBinary func() (string, error)
	// ActionWait is how long a request waits on its action's child;
	// zero is the default bound.
	ActionWait time.Duration
	// Outcomes are the outcomes of the actions an earlier server ran, which the new one keeps showing.
	Outcomes []ActionOutcome
	// OutcomesChanged persists the outcomes of the ended actions.
	OutcomesChanged func(outcomes []ActionOutcome) error
	// DevDir puts the server in dev mode on that directory;
	// empty is no dev mode.
	DevDir string
}

// Server serves the hub view over HTTP and is its own http.Handler.
// It is safe for concurrent use.
type Server struct {
	cfg    ServerConfig
	routes *http.ServeMux
	// dev is nil for a server that is not in dev mode.
	dev *devFiles

	// handing serializes the additions to the handed paths, so that each persisted list holds the ones before it.
	handing sync.Mutex
	// recording serializes the writes of the action outcomes.
	recording sync.Mutex
	// life holds the actions in flight, and the board writes, which end by themselves.
	life lifecycle
	// boardWrites counts the board writes begun, so that each holds a key of its own and two never refuse each other.
	boardWrites atomic.Uint64

	mu             sync.Mutex
	handedPaths    []string
	lastAuthorized time.Time
	// flights holds each item's latest action by the hub's shortname and the item's key.
	flights map[string]*flight
	// gateRecords holds the reader of each hub's tier-run records by the hub's path.
	gateRecords map[string]*gateslot.RunRecordReader
}

// NewServer returns a Server over cfg.
// The time of its last authorized request starts at the call.
func NewServer(cfg ServerConfig) *Server {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.ActionWait == 0 {
		cfg.ActionWait = actionChildWaitBound
	}
	s := &Server{
		cfg:            cfg,
		routes:         http.NewServeMux(),
		handedPaths:    slices.Clone(cfg.Handed),
		lastAuthorized: cfg.Now(),
		flights:        map[string]*flight{},
		gateRecords:    map[string]*gateslot.RunRecordReader{},
	}
	if cfg.DevDir != "" {
		s.dev = &devFiles{dir: cfg.DevDir}
		s.routes.HandleFunc("GET "+devVersionRoute, s.serveDevVersion)
	}
	for _, outcome := range cfg.Outcomes {
		ended := make(chan struct{})
		close(ended)
		s.flights[outcome.Hub+"/"+outcome.Key] = &flight{
			action: outcome.Action, settled: true, done: true, refusal: outcome.Refusal, finished: outcome.Ended, ended: ended,
		}
	}
	s.routes.HandleFunc("GET "+authRoute, s.serveAuth)
	s.routes.HandleFunc("GET /{$}", s.serveRoot)
	s.routes.HandleFunc("GET /h/{shortname}", s.serveHub)
	s.routes.HandleFunc("GET /h/{shortname}/l/{layout}", s.serveLayout)
	s.routes.HandleFunc("GET /h/{shortname}/s/{file}", s.serveStylesheet)
	s.routes.HandleFunc("GET /h/{shortname}/p/{panel}", s.servePanel)
	s.routes.HandleFunc("GET /h/{shortname}/header", s.serveHeader)
	s.routes.HandleFunc("GET /h/{shortname}/r/{slug}/{record...}", s.serveRecord)
	s.routes.HandleFunc("GET /h/{shortname}/b/{file}", s.serveBoardFile)
	s.routes.HandleFunc("POST /h/{shortname}/autonomy", s.serveAutonomy)
	s.routes.HandleFunc("POST /h/{shortname}/board/{op}", s.serveBoardWrite)
	s.routes.HandleFunc("GET /static/{file}", serveStatic(s.dev))
	s.routes.HandleFunc("POST "+HubsRoute, s.serveHandedHub)
	s.routes.HandleFunc("POST /h/{shortname}/a/{action}", s.serveAction)
	s.routes.HandleFunc("POST /h/{shortname}/end", s.serveEnd)
	return s
}

// ServeHTTP implements http.Handler.
// It answers only the server's own Host and takes a POST only from the server's own origin.
// Every route but the one that sets the token cookie needs that cookie.
// A dev-mode server takes no POST but the one that hands it a hub.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	header := w.Header()
	header.Set("Cache-Control", "no-store")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", contentSecurityPolicy)

	if r.Host != s.host() {
		http.Error(w, fmt.Sprintf("the request names another host than the server's own; use %s/", s.origin()),
			http.StatusMisdirectedRequest)
		return
	}
	if r.URL.Path != authRoute {
		cookie, err := r.Cookie(CookieName(s.cfg.Port))
		if err != nil || !s.tokenEqual(cookie.Value) {
			refuseToken(w)
			return
		}
		s.stampRequest()
	}
	if r.Method == http.MethodPost && r.Header.Get("Origin") != s.origin() {
		http.Error(w, "a write comes only from the server's own page", http.StatusForbidden)
		return
	}
	// The dev directory's scripts run on the server's own origin, so no action and no board write runs in dev mode.
	if s.dev != nil && r.Method == http.MethodPost && r.URL.Path != HubsRoute {
		http.Error(w, devPostRefusal, http.StatusForbidden)
		return
	}
	s.routes.ServeHTTP(w, r)
}

// host returns the address:port value the server answers in a request's Host field.
func (s *Server) host() string {
	return loopbackHost + ":" + strconv.Itoa(s.cfg.Port)
}

// origin returns the Origin header value of the server's own pages.
func (s *Server) origin() string {
	return Origin(s.cfg.Port)
}

// tokenEqual reports whether presented is the server's token, compared in constant time.
func (s *Server) tokenEqual(presented string) bool {
	return subtle.ConstantTimeCompare([]byte(presented), []byte(s.cfg.Token)) == 1
}

// refuseToken answers a request that carries no valid token.
func refuseToken(w http.ResponseWriter) {
	// A server started again draws a new token, so an open page cannot recover on its own.
	http.Error(w, "the request carries no valid token; run `lym view open` for a fresh page", http.StatusUnauthorized)
}

// stampRequest records now as the time of the last authorized request.
func (s *Server) stampRequest() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastAuthorized = s.cfg.Now()
}

// lastRequest returns when the server last received a request that carried its token, or when it was built.
func (s *Server) lastRequest() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastAuthorized
}

// handed returns a copy of the handed hub paths.
func (s *Server) handed() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.handedPaths)
}

// serveAuth sets the token cookie and answers a page that moves on to the hub the query names,
// at the layout the query names when it names one.
// The cookie is set on a 200 page rather than a redirect.
// A browser sends no Strict cookie on a navigation that a file page started, redirects included.
func (s *Server) serveAuth(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	if !s.tokenEqual(query.Get("token")) {
		refuseToken(w)
		return
	}
	s.stampRequest()
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName(s.cfg.Port),
		Value:    s.cfg.Token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	next := hubURL(query.Get("hub"))
	if layout := query.Get("layout"); layout != "" {
		next = layoutPageURL(query.Get("hub"), layout)
	}
	writePage(w, s.dev, http.StatusOK, "auth.html", next)
}

// serveHandedHub adds the posted hub path to the handed ones and persists the list, unless it already holds the path.
func (s *Server) serveHandedHub(w http.ResponseWriter, r *http.Request) {
	resolved, err := s.cfg.CheckHub(r.PostFormValue(HubsPathField))
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	s.handing.Lock()
	defer s.handing.Unlock()
	handed := s.handed()
	if !slices.Contains(handed, resolved) {
		handed = append(handed, resolved)
		if err := s.cfg.HandedChanged(handed); err != nil {
			http.Error(w, fmt.Sprintf("persist the handed hubs: %v", err), http.StatusInternalServerError)
			return
		}
		s.mu.Lock()
		s.handedPaths = handed
		s.mu.Unlock()
	}
	w.WriteHeader(http.StatusNoContent)
}

// serveStatic returns the handler of one static file, embedded or, when dev is set, of its directory.
func serveStatic(dev *devFiles) http.HandlerFunc {
	read := staticFiles.ReadFile
	if dev != nil {
		read = dev.readFile
	}
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("file")
		// Both reads refuse a name that leaves the file system, which an escaped slash in the URL could spell.
		content, err := read("static/" + name)
		if err != nil {
			http.Error(w, "no such file", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", staticContentTypes[path.Ext(name)])
		// A failed write means the client went away, which the server cannot act on.
		_, _ = w.Write(content)
	}
}
