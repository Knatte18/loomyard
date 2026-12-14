// server_test.go covers the handler: its request checks, the cookie, the redirect, the frame and a handed hub.

package hubview_test

import (
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/hubview"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/viewconfig"
)

const (
	testToken  = "secret"
	testOrigin = "http://127.0.0.1:4321"
	testCSP    = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; " +
		"base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
)

var (
	forbiddenMarkup = regexp.MustCompile(`\sstyle\s*=|<style|hx-on`)
	scriptTag       = regexp.MustCompile(`<script[^>]*>`)
)

// exchange is one request to the server under test; the zero value of each field is the server's own page asking.
type exchange struct {
	method   string
	target   string
	host     string
	noCookie bool
	origin   string
	form     url.Values
}

// send serves the request and checks what every response and every page must hold.
func send(t *testing.T, server http.Handler, x exchange) (*http.Response, string) {
	t.Helper()
	var body io.Reader
	if x.form != nil {
		body = strings.NewReader(x.form.Encode())
	}
	method := x.method
	if method == "" {
		method = http.MethodGet
	}
	request := httptest.NewRequest(method, testOrigin+x.target, body)
	if x.host != "" {
		request.Host = x.host
	}
	if !x.noCookie {
		request.AddCookie(&http.Cookie{Name: "lym_view_4321", Value: testToken})
	}
	if x.origin != "" {
		request.Header.Set("Origin", x.origin)
	}
	if x.form != nil {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	response := recorder.Result()
	page := recorder.Body.String()

	for name, want := range map[string]string{
		"Content-Security-Policy":     testCSP,
		"Cache-Control":               "no-store",
		"X-Content-Type-Options":      "nosniff",
		"Access-Control-Allow-Origin": "",
	} {
		if got := response.Header.Get(name); got != want {
			t.Errorf("%s %s header %s = %q; want %q", method, x.target, name, got, want)
		}
	}
	if strings.HasPrefix(response.Header.Get("Content-Type"), "text/html") {
		if found := forbiddenMarkup.FindString(page); found != "" {
			t.Errorf("%s %s body holds %q; want no inline style or handler: %s", method, x.target, found, page)
		}
		for _, tag := range scriptTag.FindAllString(page, -1) {
			if !strings.Contains(tag, "src=") {
				t.Errorf("%s %s body holds the inline script %q", method, x.target, tag)
			}
		}
	}
	return response, page
}

func TestServer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// The hub "names" holds a layout with no name and two whose names give one URL segment.
	namesBoard := t.TempDir()
	namesConfig := configengine.ConfigFile(namesBoard, viewconfig.ModuleName)
	if err := os.MkdirAll(filepath.Dir(namesConfig), 0o755); err != nil {
		t.Fatal(err)
	}
	tiles := "tiles: [{panel: hubs, col: 0, row: 0, width: 12, height: 3}]"
	layouts := "layouts:\n  - {name: \"\", " + tiles + "}\n  - {name: Now, " + tiles + "}\n  - {name: now, " + tiles + "}\n"
	if err := os.WriteFile(namesConfig, []byte(layouts), 0o644); err != nil {
		t.Fatal(err)
	}
	hubs := []hubview.Hub{
		{Shortname: "broken", Path: "/hubs/broken", Cause: "no prime resolves"},
		{Shortname: "aa", Path: "/hubs/aa", ConfigDirs: configengine.Dirs{Board: t.TempDir()}},
		{Shortname: "names", Path: "/hubs/names", ConfigDirs: configengine.Dirs{Board: namesBoard}},
	}
	// Only the handed-hub subtest adds a path, so it alone appends here.
	var persisted [][]string
	server := hubview.NewServer(hubview.ServerConfig{
		Token:    testToken,
		Port:     4321,
		ListHubs: func([]string) []hubview.Hub { return hubs },
		CheckHub: func(path string) (string, error) { return path, nil },
		HandedChanged: func(handed []string) error {
			persisted = append(persisted, slices.Clone(handed))
			return nil
		},
	})

	statuses := []struct {
		name string
		x    exchange
		want int
	}{
		{"NoCookie", exchange{target: "/h/aa/l/now", noCookie: true}, http.StatusUnauthorized},
		{"AnotherHost", exchange{target: "/h/aa/l/now", host: "localhost:4321"}, http.StatusMisdirectedRequest},
		{"PostFromAnotherOrigin", exchange{method: http.MethodPost, target: hubview.HubsRoute, origin: "http://evil.example"}, http.StatusForbidden},
		{"PostWithoutOrigin", exchange{method: http.MethodPost, target: hubview.HubsRoute}, http.StatusForbidden},
		{"AuthWithAWrongToken", exchange{target: "/auth?token=wrong&hub=aa", noCookie: true}, http.StatusUnauthorized},
		{"HubWithACause", exchange{target: "/h/broken"}, http.StatusUnprocessableEntity},
		{"Panel", exchange{target: "/h/aa/p/hubs?l=now&w=12&h=3"}, http.StatusOK},
		{"GateRunsPanel", exchange{target: "/h/aa/p/gate-runs?l=now&w=12&h=3"}, http.StatusOK},
		{"InboxPanel", exchange{target: "/h/aa/p/inbox?l=now&w=8&h=4"}, http.StatusOK},
		{"Stylesheet", exchange{target: "/h/aa/s/now.css"}, http.StatusOK},
		{"Script", exchange{target: "/static/htmx.min.js"}, http.StatusOK},
	}
	for _, tt := range statuses {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if response, body := send(t, server, tt.x); response.StatusCode != tt.want {
				t.Errorf("status = %d; want %d, body %s", response.StatusCode, tt.want, body)
			}
		})
	}

	t.Run("AuthSetsTheCookie", func(t *testing.T) {
		t.Parallel()
		if got := hubview.CookieName(4321); got != "lym_view_4321" {
			t.Errorf("CookieName(4321) = %q; want %q", got, "lym_view_4321")
		}
		response, body := send(t, server, exchange{target: "/auth?token=secret&hub=aa", noCookie: true})
		if response.StatusCode != http.StatusOK {
			t.Errorf("status = %d; want 200", response.StatusCode)
		}
		want := "lym_view_4321=secret; Path=/; HttpOnly; SameSite=Strict"
		if got := response.Header.Get("Set-Cookie"); got != want {
			t.Errorf("Set-Cookie = %q; want %q", got, want)
		}
		if meta := `<meta name="lym-next" content="/h/aa">`; !strings.Contains(body, meta) {
			t.Errorf("body = %s; want it to hold %q", body, meta)
		}
	})

	t.Run("RootSkipsAHubWithACause", func(t *testing.T) {
		t.Parallel()
		response, _ := send(t, server, exchange{target: "/"})
		if got := response.Header.Get("Location"); response.StatusCode != http.StatusFound || got != "/h/aa" {
			t.Errorf("GET / = %d to %q; want 302 to /h/aa", response.StatusCode, got)
		}
	})

	t.Run("RefusedLayoutNamesShowOnThePage", func(t *testing.T) {
		t.Parallel()
		response, _ := send(t, server, exchange{target: "/h/names"})
		if got := response.Header.Get("Location"); response.StatusCode != http.StatusFound || got != "/h/names/l/now" {
			t.Errorf("GET /h/names = %d to %q; want 302 to /h/names/l/now", response.StatusCode, got)
		}
		response, body := send(t, server, exchange{target: "/h/names/l/now"})
		if response.StatusCode != http.StatusOK {
			t.Fatalf("status = %d; want 200, body %s", response.StatusCode, body)
		}
		for _, want := range []string{`layout "": `, `layout "now": needs a name of its own`} {
			if !strings.Contains(html.UnescapeString(body), want) {
				t.Errorf("body = %s; want it to hold %q", body, want)
			}
		}
		if tabs := strings.Count(body, `href="/h/names/l/`); tabs != 1 {
			t.Errorf("body = %s; holds %d tabs, want 1", body, tabs)
		}
	})

	t.Run("RefusalLinksTheOtherHubs", func(t *testing.T) {
		t.Parallel()
		_, body := send(t, server, exchange{target: "/h/broken"})
		if !strings.Contains(body, `<a href="/h/aa">aa</a>`) || strings.Contains(body, `href="/h/broken"`) {
			t.Errorf("body = %s; want a link to the hub aa and none to the refused hub", body)
		}
	})

	t.Run("LayoutFrame", func(t *testing.T) {
		t.Parallel()
		response, body := send(t, server, exchange{target: "/h/aa/l/now?hubs=unreadable"})
		if response.StatusCode != http.StatusOK {
			t.Fatalf("status = %d; want 200, body %s", response.StatusCode, body)
		}
		for _, want := range []string{`<p id="gone" hidden>`, "lym view open", `<script src="/static/view.js"></script>`} {
			if !strings.Contains(body, want) {
				t.Errorf("body = %s; want it to hold %q", body, want)
			}
		}

		tile := regexp.MustCompile(`class="panel tile-0" hx-get="([^"]*)"`).FindStringSubmatch(body)
		want := "/h/aa/p/inbox?l=now&w=8&h=4&hubs=unreadable"
		if tile == nil || html.UnescapeString(tile[1]) != want {
			t.Errorf("tile = %q; want its hx-get %q, body %s", tile, want, body)
		}

		meta := regexp.MustCompile(`<meta name="htmx-config" content='([^']*)'>`).FindStringSubmatch(body)
		if meta == nil {
			t.Fatalf("body = %s; want an htmx-config meta tag", body)
		}
		var config struct {
			IncludeIndicatorStyles *bool
			AllowEval              *bool
			IgnoreTitle            bool
			ResponseHandling       []struct {
				Code string
				Swap bool
			}
		}
		if err := json.Unmarshal([]byte(html.UnescapeString(meta[1])), &config); err != nil {
			t.Fatalf("htmx-config does not decode: %v", err)
		}
		if config.IncludeIndicatorStyles == nil || *config.IncludeIndicatorStyles || config.AllowEval == nil || *config.AllowEval {
			t.Errorf("htmx-config = %s; want includeIndicatorStyles and allowEval false", meta[1])
		}
		if !config.IgnoreTitle {
			t.Errorf("htmx-config = %s; want ignoreTitle true, so a swapped refusal leaves the page's title", meta[1])
		}
		for _, status := range []string{"409", "422"} {
			swaps := false
			for _, handling := range config.ResponseHandling {
				if regexp.MustCompile(handling.Code).MatchString(status) {
					swaps = handling.Swap
					break
				}
			}
			if !swaps {
				t.Errorf("htmx-config = %s; want the first entry matching %s to swap", meta[1], status)
			}
		}
	})

	t.Run("HandedHubIsPersistedOnce", func(t *testing.T) {
		t.Parallel()
		post := exchange{method: http.MethodPost, target: hubview.HubsRoute, origin: testOrigin, form: url.Values{"path": {"/hubs/new"}}}
		for range 2 {
			if response, body := send(t, server, post); response.StatusCode != http.StatusNoContent {
				t.Errorf("status = %d; want 204, body %s", response.StatusCode, body)
			}
		}
		if len(persisted) != 1 || !slices.Equal(persisted[0], []string{"/hubs/new"}) {
			t.Errorf("persisted lists = %q; want one holding /hubs/new", persisted)
		}
	})
}
