// runpanels_test.go covers the Runs layout's run panels over a hub's own run records.

package viewcli

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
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
	// The run's usage directory holds its run record and two session records, one of them of unknown cost.
	recordsWorktree := fabricengine.RecordsWorktreePath(forged.Location, "rows-run")
	usage := filepath.Join(recordsWorktree, shedrun.UsageDirRel())
	if err := os.MkdirAll(usage, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := shedrun.WriteRunUsage(usage, shedrun.RunUsageRecord{Recipe: shedrun.RecipeBatten, Profile: "default"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	spend := 2.5
	for _, session := range []shedrun.SessionUsageRecord{
		{
			SessionID: "priced", Row: "Weave", Role: "implementer", Engine: "claude", Model: "opus-x", CostUSD: &spend,
			Started: now.Add(-time.Hour).Format(time.RFC3339), Ended: now.Add(-30 * time.Minute).Format(time.RFC3339),
		},
		{
			SessionID: "unpriced", Row: "Weave", Role: "reviewer", Engine: "unregistered", Model: "mystery",
			Started: now.Add(-time.Hour).Format(time.RFC3339), Ended: now.Add(-30 * time.Minute).Format(time.RFC3339),
		},
	} {
		if err := shedrun.WriteSessionUsage(usage, session); err != nil {
			t.Fatal(err)
		}
	}
	if err := shedrun.WriteLandedSize(usage, shedrun.LandedSizeRecord{LinesAdded: 30, LinesDeleted: 10, FilesChanged: 2}); err != nil {
		t.Fatal(err)
	}
	gitkit.MustRun(t, recordsWorktree, "git", "add", "-A")
	gitkit.MustRun(t, recordsWorktree, "git", "commit", "-m", "usage")
	// The tag lands the run before the first read of a cost panel, since the cache keeps the first answer.
	tip := gitkit.Git(t, recordsWorktree, "rev-parse", "HEAD")
	archiveTag := fabriclayout.ArchiveTagName("rows-run", tip)
	gitkit.Git(t, recordsWorktree, "tag", archiveTag, tip)
	stateDir := t.TempDir()
	costs := newCostCache()
	server := hubview.NewServer(hubview.ServerConfig{
		Token:         "secret",
		Port:          4321,
		Handed:        []string{forged.Path},
		ListHubs:      func(handed []string) []hubview.Hub { return listHubs(stateDir, handed, costs) },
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

	// The run holds its archive tag, so it is landed and has no bar among the live runs.
	liveCosts := html.UnescapeString(get("/h/rows/p/cost-live?l=cost&w=4&h=3"))
	for _, want := range []string{"No run is live.", "unregistered mystery", "no pricer"} {
		if !strings.Contains(liveCosts, want) {
			t.Errorf("the cost-live panel = %s; want it to hold %q", liveCosts, want)
		}
	}
	landedCosts := html.UnescapeString(get("/h/rows/p/cost-landed?l=cost&w=7&h=3"))
	for _, want := range []string{">rows-run</a>", `<td class="usd">$2.50+</td>`, "<td>40</td>"} {
		if !strings.Contains(landedCosts, want) {
			t.Errorf("the cost-landed panel = %s; want it to hold %q", landedCosts, want)
		}
	}
	runCosts := html.UnescapeString(get("/h/rows/p/cost-run?l=cost&w=5&h=3&cost-run=" + url.QueryEscape(archiveTag)))
	for _, want := range []string{`<a href="/h/rows/l/runs?run=rows-run">rows-run</a>`, ">Weave</a>", `<span class="usd">$2.50</span>`} {
		if !strings.Contains(runCosts, want) {
			t.Errorf("the cost-run panel = %s; want it to hold %q", runCosts, want)
		}
	}
	dailyCosts := html.UnescapeString(get("/h/rows/p/cost-daily?l=cost&w=8&h=3"))
	for _, want := range []string{"$2.50 over 14 days", "1 session of unknown cost, not drawn"} {
		if !strings.Contains(dailyCosts, want) {
			t.Errorf("the cost-daily panel = %s; want it to hold %q", dailyCosts, want)
		}
	}

	page := get("/h/rows/r/rows-run/discussion/decision-record.md")
	if !strings.Contains(page, "<h1>The decision</h1>") || strings.Contains(page, "<script>alert") {
		t.Errorf("the decision record's page = %s; want its heading rendered and its script dropped", page)
	}
}
