// hubs_test.go covers the reading of recorded and handed hubs, through the pages the hub view serves of them.

package viewcli

import (
	"html"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/hubview"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestListHubs(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	writeShortname := func(hubPath, shortname string) {
		t.Helper()
		if err := fabricengine.WriteShortname(fabriclayout.BoltDir(hubPath), shortname); err != nil {
			t.Fatal(err)
		}
	}
	stateDir := t.TempDir()
	records, err := hubregistry.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	record := func(hubPath, shortname string) {
		t.Helper()
		if err := records.Record(hubregistry.Entry{HubPath: hubPath, Shortname: shortname}); err != nil {
			t.Fatal(err)
		}
	}
	newHub := func(shortname string) string {
		t.Helper()
		path := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."}).Path
		writeShortname(path, shortname)
		return path
	}

	hubA := newHub("one")
	record(hubA, "one")
	hubB := newHub("two")
	record(hubB, "two")
	noPrime := t.TempDir()
	if err := os.Mkdir(fabriclayout.BoltDir(noPrime), 0o755); err != nil {
		t.Fatal(err)
	}
	writeShortname(noPrime, "bad")
	record(noPrime, "bad")
	hubD := newHub("one")
	record(hubD, "one")
	// Recorded last, since a later record would drop an entry whose path does not exist.
	stale := filepath.Join(t.TempDir(), "gone")
	record(stale, "stale")
	hubC := newHub("three")
	noHub := t.TempDir()

	server := hubview.NewServer(hubview.ServerConfig{
		Token:         "secret",
		Port:          4321,
		Handed:        []string{hubC, noHub},
		ListHubs:      func(handed []string) []hubview.Hub { return listHubs(stateDir, handed) },
		CheckHub:      checkHandedHub,
		HandedChanged: func([]string) error { return nil },
	})
	get := func(target string, wantStatus int) string {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4321"+target, nil)
		request.AddCookie(&http.Cookie{Name: hubview.CookieName(4321), Value: "secret"})
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, request)
		body := html.UnescapeString(recorder.Body.String())
		if recorder.Code != wantStatus {
			t.Fatalf("GET %s = %d; want %d, body %s", target, recorder.Code, wantStatus, body)
		}
		return body
	}
	wantPaths := func(page, body string, held, absent []string) {
		t.Helper()
		for _, path := range held {
			if !strings.Contains(body, path) {
				t.Errorf("%s lacks the hub %s: %s", page, path, body)
			}
		}
		for _, path := range absent {
			if strings.Contains(body, path) {
				t.Errorf("%s names %s; want it left out: %s", page, path, body)
			}
		}
	}

	panel := get("/h/two/p/hubs?l=now&w=12&h=3", http.StatusOK)
	wantPaths("the hubs panel", panel, []string{hubA, hubB, hubC, hubD}, []string{stale, noHub})
	cause := "no worktree of the hub " + noPrime + " resolves, so its prime is unknown; way forward: " +
		"check that the hub's prime worktree exists and resolves, or remove the extra clone if it is not used, then reload the page"
	if !strings.Contains(panel, cause) {
		t.Errorf("the hubs panel = %s; want it to hold the cause %q", panel, cause)
	}

	wantPaths("the picker", get("/h/two/l/now", http.StatusOK), []string{hubA, hubD}, nil)
	wantPaths("/h/one", get("/h/one", http.StatusConflict), []string{hubA, hubD}, []string{hubB, hubC})

	writeShortname(hubC, "two")
	wantPaths("/h/two", get("/h/two", http.StatusConflict), []string{hubB, hubC}, []string{hubA, hubD})
}
