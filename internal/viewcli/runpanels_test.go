// runpanels_test.go covers the Runs layout's run panels over a hub's own run records.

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
	"github.com/Knatte18/loomyard/internal/hubview"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRunPanels_ShowARunsRowsAndRecords(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	forged := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	if err := fabricengine.WriteShortname(fabriclayout.BoltDir(forged.Path), "rows"); err != nil {
		t.Fatal(err)
	}
	// The run's child halted at Weave, its one call so far.
	_, pair := seedRun(t, forged, "rows-run", "Rows run", loomshed.NameWeave, shedengine.Stuck)
	record := loomengine.DiscussionDecisionRecord(pair)
	if err := os.MkdirAll(filepath.Dir(record), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(record, []byte("# The decision\n\n<script>alert(1)</script>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// This slug has a seed left and no run holds it.
	if err := shedrun.WriteSeed(forged.Location, "seed-left", shedrun.Seed{Recipe: shedrun.RecipeBatten, Driver: shedrun.DriverGo}); err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	server := hubview.NewServer(hubview.ServerConfig{
		Token:         "secret",
		Port:          4321,
		Handed:        []string{forged.Path},
		ListHubs:      func(handed []string) []hubview.Hub { return listHubs(stateDir, handed) },
		CheckHub:      checkHandedHub,
		HandedChanged: func([]string) error { return nil },
	})
	get := func(target string) string {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4321"+target, nil)
		request.AddCookie(&http.Cookie{Name: hubview.CookieName(4321), Value: "secret"})
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET %s = %d; want 200, body %s", target, recorder.Code, recorder.Body.String())
		}
		return recorder.Body.String()
	}

	if list := get("/h/rows/p/runs?l=runs&w=12&h=3&runs-state=all"); !strings.Contains(list, ">all 1<") || strings.Contains(list, "seed-left") {
		t.Errorf("the run list = %s; want rows-run alone", list)
	}

	rows := html.UnescapeString(get("/h/rows/p/run-rows?l=runs&w=8&h=4&run=rows-run"))
	for _, want := range []string{
		`<rect class="box at-halted"`, "<title>Weave · halted · ", `<tr class="halted"><td>Weave</td>`,
		`<rect class="box"`, "Not reached: ",
	} {
		if !strings.Contains(rows, want) {
			t.Errorf("the run-rows panel = %s; want it to hold %q", rows, want)
		}
	}

	records := html.UnescapeString(get("/h/rows/p/run-records?l=runs&w=4&h=2&run=rows-run"))
	for _, want := range []string{
		`<a href="/h/rows/r/rows-run/discussion/decision-record.md" target="_blank" rel="noopener">Decision record</a>`,
		`<li class="pending">Change description <span>at Describe</span></li>`,
	} {
		if !strings.Contains(records, want) {
			t.Errorf("the run-records panel = %s; want it to hold %q", records, want)
		}
	}

	page := get("/h/rows/r/rows-run/discussion/decision-record.md")
	if !strings.Contains(page, "<h1>The decision</h1>") || strings.Contains(page, "<script>alert") {
		t.Errorf("the decision record's page = %s; want its heading rendered and its script dropped", page)
	}
}
