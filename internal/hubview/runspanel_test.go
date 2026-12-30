// runspanel_test.go covers the panels of the Runs layout, the record page and the run actions.

package hubview

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// runsTestRun returns a run halted at Weave.
// It passed Preflight and Plan-Write, halted at Weave on a gated call, was resumed by the orch and halted there again.
// A skipped call stands between that halt and the resumed call.
// It has not reached Describe.
func runsTestRun() HubRun {
	stamp := func(ago time.Duration) string { return inboxTestNow.Add(-ago).Format(time.RFC3339) }
	attempts := 2
	return HubRun{
		Slug: "alpha", Handle: "T1", Title: "Alpha", State: runfsm.Halted, Row: "Weave", RowSince: inboxTestNow.Add(-time.Hour),
		Owner: "here", Recipe: "arras", Beam: "root", ResumeRefusal: "a pause covers the run", WorktreeHere: true,
		Rows: []string{"Preflight", "Plan-Write", "Weave", "Describe"},
		History: []shedengine.HistoryEntry{
			{Producer: "Preflight", Outcome: shedengine.Done, StartedAt: stamp(4 * time.Hour), At: stamp(4*time.Hour - time.Minute)},
			{Producer: "Plan-Write", Outcome: shedengine.Done, StartedAt: stamp(3 * time.Hour), At: stamp(2 * time.Hour)},
			{
				Producer: "Weave", Outcome: shedengine.Stuck, StartedAt: stamp(2 * time.Hour), At: stamp(90 * time.Minute),
				GateAttempts: &attempts,
				GateSpans: []shedengine.GateSpan{
					{Gate: "verify", Kind: shedengine.GateSpanKindGate, Start: stamp(100 * time.Minute), End: stamp(95 * time.Minute)},
				},
				HaltFacts: shedengine.HaltFacts{Class: "gate-attempts", Settle: "orch", Halt: "halt-1"},
			},
			{Producer: "Weave", Outcome: shedengine.OutcomeSkipped, At: stamp(85 * time.Minute)},
			{
				Producer: "Weave", Outcome: shedengine.Stuck, StartedAt: stamp(80 * time.Minute), At: stamp(time.Hour), By: "orch",
				HaltFacts: shedengine.HaltFacts{Class: "review-escalation", Settle: "operator", Halt: "halt-2"},
			},
		},
	}
}

// runsTestRuns returns a run halted at Weave and a running run another machine owns.
// It adds a queued, a landed and a parked run, and the asking sessions of the hub's prime.
func runsTestRuns() []HubRun {
	return []HubRun{
		runsTestRun(),
		{
			Slug: "bravo", State: runfsm.Running, Running: true, Row: "Plan-Write", RowSince: inboxTestNow.Add(-3 * time.Hour), Recipe: "tapestry",
			Beam: "beam-x", OwnedElsewhere: true, Owner: "oslo", AdoptSubject: "root", PushedAt: inboxTestNow.Add(-5 * time.Minute),
			// A halt the running run has written no entry after.
			History: []shedengine.HistoryEntry{{
				Producer: "Plan-Write", Outcome: shedengine.Stuck, At: inboxTestNow.Add(-4 * time.Hour).Format(time.RFC3339),
				HaltFacts: shedengine.HaltFacts{Class: "gate-attempts", Settle: "orch", Halt: "halt-3"},
			}},
		},
		{Slug: "charlie", State: runfsm.Queued},
		{Slug: "delta", State: runfsm.Landed},
		{Slug: "echo", State: runfsm.Parked},
		{Asking: []AskingSession{{Strand: "ly:orch"}}},
	}
}

// runsTestHub returns a hub of runs, whose run records hold a written decision record and review round.
// A plan and a change description are listed as their rows have yet to write them.
func runsTestHub(t *testing.T) Hub {
	t.Helper()
	dir := t.TempDir()
	decision, review := filepath.Join(dir, "decision-record.md"), filepath.Join(dir, "round-2", "reviewer", "round-2-review.md")
	if err := os.MkdirAll(filepath.Dir(review), 0o700); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{decision: "# Decision\n\n<script>alert(1)</script>\n", review: "findings\n"} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	written := inboxTestNow.Add(-2 * time.Hour)
	records := []RunRecord{
		{Name: "discussion/decision-record.md", Group: "Decision record", Label: "record", Path: decision, Row: "Record-Seed", Written: written},
		{Name: "plan", Group: "Plan", Label: "plan", Row: "Plan-Write"},
		{
			Name: "reviews/code/round-2/reviewer/round-2-review.md", Group: "Review findings", Label: "code round 2", Path: review,
			Row: "Plan-Write", Written: written, Round: 2,
		},
		{Name: "landing/summary.md", Group: "Change description", Label: "summary", Row: "Describe"},
	}
	return Hub{
		Shortname: "aa", Path: "/hubs/aa", Prime: "/hubs/aa/prime",
		ReadRuns:    func() ([]HubRun, error) { return runsTestRuns(), nil },
		ReadRecords: func(string) ([]RunRecord, error) { return records, nil },
		// The parked run echo has no task worktree on this machine.
		WorktreeOf: func(slug string) (string, bool) { return "/hubs/aa/" + slug, slug != "echo" },
	}
}

func TestRunsPanels(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	hub := runsTestHub(t)
	render := func(t *testing.T, panel Panel, size Size, query url.Values) string {
		t.Helper()
		var page strings.Builder
		err := panel.Render(&page, PanelRequest{
			Hub: hub, Hubs: []Hub{hub}, Layout: runsLayoutSegment, Size: size, Query: query, Now: inboxTestNow,
		})
		if err != nil {
			t.Fatalf("Render() error = %v", err)
		}
		return html.UnescapeString(page.String())
	}
	wantHolds := func(t *testing.T, page string, wants ...string) {
		t.Helper()
		for _, want := range wants {
			if !strings.Contains(page, want) {
				t.Errorf("Render() = %s; want it to hold %q", page, want)
			}
		}
	}
	wantCounts := func(t *testing.T, page string, counts map[string]int) {
		t.Helper()
		for text, want := range counts {
			if got := strings.Count(page, text); got != want {
				t.Errorf("Render() holds %q %d times; want %d: %s", text, got, want, page)
			}
		}
	}
	at := func(when time.Time) string { return when.Local().Format(clockFormat) }
	selectAlpha := url.Values{runParam: {"alpha"}}

	t.Run("RunListShowsTheRunsInFlightLongestAtRowFirst", func(t *testing.T) {
		t.Parallel()
		page := render(t, runsPanel{}, Size{Width: 12, Height: 3}, nil)
		wantHolds(t, page, "in flight 2", "queued 1", "parked 1", "landed 1", "cancelled 0", "all 5",
			"Title</a></th>", "oslo, pushed 5m0s ago", `<a href="/h/aa/l/runs?run=alpha"`)
		if bravo, alpha := strings.Index(page, ">bravo<"), strings.Index(page, ">T1<"); bravo < 0 || alpha < bravo {
			t.Errorf("Render() = %s; want bravo, three hours at its row, before T1", page)
		}
		for _, absent := range []string{">charlie<", ">delta<", ">echo<", "ly:orch"} {
			if strings.Contains(page, absent) {
				t.Errorf("Render() = %s; want no %q, which is not in flight", page, absent)
			}
		}
	})

	t.Run("ALineOpensTheRunsLayoutFromOneWithNoRunPanels", func(t *testing.T) {
		t.Parallel()
		asking := Hub{Shortname: "aa", ConfigDirs: configengine.Dirs{Board: t.TempDir()}, ReadRuns: func() ([]HubRun, error) {
			return []HubRun{{Slug: "india", State: runfsm.Running, Row: "Weave", Asking: []AskingSession{{Strand: "ly:india:weaver"}}}}, nil
		}}
		var page strings.Builder
		request := PanelRequest{Hub: asking, Layout: nowLayoutSegment, Size: Size{Width: 12, Height: 3}, Now: inboxTestNow}
		if err := (runsPanel{}).Render(&page, request); err != nil {
			t.Fatalf("Render() error = %v", err)
		}
		wantHolds(t, page.String(), `<td class="state-running">waits on a dialog</td><td><a href="/h/aa/l/runs?run=india">india</a></td>`)
	})

	t.Run("FiltersAndSortComeFromTheQuery", func(t *testing.T) {
		t.Parallel()
		size := Size{Width: 12, Height: 3}
		for _, tt := range []struct {
			name   string
			query  url.Values
			listed []string
		}{
			{"OneState", url.Values{runsStateParam: {"halted"}}, []string{"T1"}},
			{"Recipe", url.Values{runsRecipeParam: {"tapestry"}}, []string{"bravo"}},
			{"Beam", url.Values{runsBeamParam: {"root"}}, []string{"T1"}},
			{"SortByRun", url.Values{runsSortParam: {"run"}}, []string{"T1", "bravo"}},
			{"AllStates", url.Values{runsStateParam: {runsAll}, runsSortParam: {"run"}}, []string{"T1", "bravo", "charlie", "delta", "echo"}},
		} {
			page := render(t, runsPanel{}, size, tt.query)
			var listed []string
			for _, name := range []string{"T1", "bravo", "charlie", "delta", "echo"} {
				if strings.Contains(page, ">"+name+"<") {
					listed = append(listed, name)
				}
			}
			slices.SortFunc(listed, func(a, b string) int { return strings.Index(page, ">"+a+"<") - strings.Index(page, ">"+b+"<") })
			if !slices.Equal(listed, tt.listed) {
				t.Errorf("%s: Render(%v) lists %v; want %v", tt.name, tt.query, listed, tt.listed)
			}
		}
		wantCounts(t, render(t, runsPanel{}, size, selectAlpha), map[string]int{`<tr class="selected">`: 1})
	})

	t.Run("SmallestRunListFoldsItsChipsAndDropsWideColumns", func(t *testing.T) {
		t.Parallel()
		page := render(t, runsPanel{}, Size{Width: 6, Height: 2}, nil)
		wantHolds(t, page, `<details class="picker"><summary>in flight</summary>`)
		for _, absent := range []string{"Title</a></th>", "oslo", "<nav>"} {
			if strings.Contains(page, absent) {
				t.Errorf("Render(6x2) = %s; want no %q", page, absent)
			}
		}
	})

	t.Run("RowsShowTheStripEachRowReachedAndTheActions", func(t *testing.T) {
		t.Parallel()
		page := render(t, runRowsPanel{}, Size{Width: 8, Height: 4}, selectAlpha)
		wantCounts(t, page, map[string]int{
			`class="box done"`: 2, `class="box at-halted"`: 1, `class="box"`: 1,
			`class="gate"`: 1, `class="halt"`: 2,
			`hx-post="/h/aa/a/run-pause"`: 1, `hx-post="/h/aa/a/run-resume"`: 1, `hx-post="/h/aa/a/run-goto"`: 1,
			`hx-post="/h/aa/a/run-decision"`: 1, `hx-post="/h/aa/a/run-cancel"`: 1,
		})
		wantHolds(t, page,
			"<title>Describe · not reached</title>",
			"arras · beam root · started "+at(inboxTestNow.Add(-4*time.Hour)),
			"<td>Plan-Write</td><td>"+at(inboxTestNow.Add(-3*time.Hour))+"</td><td>1h0m0s</td><td>done</td><td></td><td></td><td>2</td>",
			`<tr class="halted"><td>Weave</td><td>`+at(inboxTestNow.Add(-2*time.Hour))+"</td><td>2h0m0s</td><td>halted · 2 halts</td><td></td><td>2</td><td></td>",
			"<title>gate verify · 5m0s</title>",
			`<button disabled title="a pause covers the run">resume</button>`,
			"Not reached: Describe",
		)

		refusing := hub
		refusing.ReadRuns = func() ([]HubRun, error) {
			run := runsTestRun()
			run.PauseRefusal, run.GotoRefusal, run.DecisionRefusal = "no pause", "no goto", "no decision"
			return []HubRun{run}, nil
		}
		var refused strings.Builder
		err := runRowsPanel{}.Render(&refused, PanelRequest{
			Hub: refusing, Size: Size{Width: 8, Height: 4}, Query: selectAlpha, Now: inboxTestNow,
		})
		if err != nil {
			t.Fatalf("Render() error = %v", err)
		}
		wantHolds(t, refused.String(),
			`<button disabled title="no pause">pause</button>`,
			`<button disabled title="no goto">goto</button>`,
			`<button disabled title="no decision">add</button>`,
		)
	})

	t.Run("SmallestRowsDropTheAxisAndFoldTheActions", func(t *testing.T) {
		t.Parallel()
		page := render(t, runRowsPanel{}, Size{Width: 6, Height: 3}, selectAlpha)
		wantHolds(t, page, "<summary>⋯</summary>")
		if strings.Contains(page, `class="axis"`) {
			t.Errorf("Render(6x3) = %s; want no time axis", page)
		}
	})

	t.Run("HaltsShowNewestFirstWithHowEachEnded", func(t *testing.T) {
		t.Parallel()
		page := render(t, runHaltsPanel{}, Size{Width: 4, Height: 2}, selectAlpha)
		open := `<li class="open">` + at(inboxTestNow.Add(-time.Hour)) + " <b>Weave</b> review-escalation · settler operator · open</li>"
		resumed := "<b>Weave</b> gate-attempts · settler orch · resumed by orch, " + at(inboxTestNow.Add(-80*time.Minute)) + "</li>"
		wantHolds(t, page, open, resumed)
		if strings.Index(page, open) > strings.Index(page, resumed) {
			t.Errorf("Render() = %s; want the open halt first", page)
		}
		running := render(t, runHaltsPanel{}, Size{Width: 4, Height: 2}, url.Values{runParam: {"bravo"}})
		wantHolds(t, running, "<b>Plan-Write</b> gate-attempts · settler orch · resumed</li>")
	})

	t.Run("RecordsListWrittenRecordsAndGreyThoseNotWrittenYet", func(t *testing.T) {
		t.Parallel()
		page := render(t, runRecordsPanel{}, Size{Width: 4, Height: 2}, selectAlpha)
		wantHolds(t, page,
			`<a href="/h/aa/r/alpha/discussion/decision-record.md" target="_blank" rel="noopener">Decision record</a>`,
			`<a href="/h/aa/r/alpha/reviews/code/round-2/reviewer/round-2-review.md" target="_blank" rel="noopener">code round 2</a>`,
			`<li class="pending">Plan <span>at Plan-Write</span></li>`,
			`<li class="pending">Change description <span>at Describe</span></li>`,
		)
		if small := render(t, runRecordsPanel{}, Size{Width: 3, Height: 2}, selectAlpha); strings.Contains(small, "code round 2") {
			t.Errorf("Render(3x2) = %s; want each group's one line alone", small)
		}
		owned := render(t, runRecordsPanel{}, Size{Width: 4, Height: 2}, url.Values{runParam: {"bravo"}})
		wantHolds(t, owned, "oslo owns this run, so its records show on oslo.")
	})

	t.Run("RunPanelsAskForARunTheHubHas", func(t *testing.T) {
		t.Parallel()
		for _, panel := range []Panel{runRowsPanel{}, runHaltsPanel{}, runRecordsPanel{}} {
			wantHolds(t, render(t, panel, Size{Width: 8, Height: 4}, nil), "Pick a run in the run list.")
			wantHolds(t, render(t, panel, Size{Width: 8, Height: 4}, url.Values{runParam: {"zulu"}}), "This hub has no run zulu")
		}
	})

	t.Run("RecordPageRendersAWrittenRecordAlone", func(t *testing.T) {
		t.Parallel()
		server := NewServer(ServerConfig{Token: "secret", Port: 4321, ListHubs: func([]string) []Hub { return []Hub{hub} }})
		get := func(target string) (int, string) {
			request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4321"+target, nil)
			request.AddCookie(&http.Cookie{Name: CookieName(4321), Value: "secret"})
			recorder := httptest.NewRecorder()
			server.ServeHTTP(recorder, request)
			return recorder.Code, recorder.Body.String()
		}
		status, page := get("/h/aa/r/alpha/discussion/decision-record.md")
		if status != http.StatusOK || !strings.Contains(page, "<h1>Decision</h1>") || strings.Contains(page, "<script>alert") {
			t.Errorf("GET a written record = %d, %s; want 200 with its heading and no script", status, page)
		}
		for target, want := range map[string]int{
			"/h/aa/r/alpha/landing/summary.md":            http.StatusNotFound,
			"/h/aa/r/zulu/discussion/decision-record.md":  http.StatusNotFound,
			"/h/aa/r/bravo/discussion/decision-record.md": http.StatusUnprocessableEntity,
		} {
			if status, page := get(target); status != want {
				t.Errorf("GET %s = %d, %s; want %d", target, status, page, want)
			}
		}
	})
}

func TestCheckRunAction(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	hub := runsTestHub(t)
	tests := []struct {
		name     string
		action   string
		form     url.Values
		wantDir  string
		wantArgs []string
		wantErr  string
	}{
		{
			"PauseAfterARow", actionRunPause, url.Values{"slug": {"alpha"}, "when": {"after"}, "row": {"Weave"}},
			"/hubs/aa/alpha", []string{"loom", "pause", "--by", "operator", "--after", "Weave"}, "",
		},
		{
			"GotoARow", actionRunGoto, url.Values{"slug": {"alpha"}, "to": {"Plan-Write"}},
			"/hubs/aa/alpha", []string{"loom", "goto", "--to", "Plan-Write", "--why", ViewWhy}, "",
		},
		{
			"CancelInThePrime", actionRunCancel, url.Values{"slug": {"alpha"}},
			"/hubs/aa/prime", []string{"batten", "cancel", "alpha", "--why", ViewWhy}, "",
		},
		{"GotoARowOfNoRecipe", actionRunGoto, url.Values{"slug": {"alpha"}, "to": {"Nowhere"}}, "", nil, "has no row Nowhere"},
		{"GotoWithNoWorktree", actionRunGoto, url.Values{"slug": {"echo"}, "to": {"Weave"}}, "", nil, "is not on this machine"},
		{"PauseNeitherBeforeNorAfter", actionRunPause, url.Values{"slug": {"alpha"}, "when": {"during"}, "row": {"Weave"}}, "", nil, "pick before or after"},
		{"ARunAnotherMachineOwns", actionRunCancel, url.Values{"slug": {"bravo"}}, "", nil, "oslo owns this run"},
		{"ARunNotInFlight", actionRunResume, url.Values{"slug": {"delta"}}, "", nil, "no run delta of this hub is in flight"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			request, err := checkAction(tt.action, hub, tt.form)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("checkAction(%s) error = %v; want one holding %q", tt.action, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("checkAction(%s) error = %v", tt.action, err)
			}
			if request.dir != tt.wantDir || !slices.Equal(request.args, tt.wantArgs) || request.key != "run/alpha" {
				t.Errorf("checkAction(%s) = dir %q, args %q, key %q; want %q, %q, run/alpha",
					tt.action, request.dir, request.args, request.key, tt.wantDir, tt.wantArgs)
			}
		})
	}

	t.Run("OpenThePaneOfAnAskingSessionOfThePrime", func(t *testing.T) {
		t.Parallel()
		request, err := checkAction(actionOpenPane, hub, url.Values{"slug": {""}, "strand": {"ly:orch"}})
		if err != nil || request.dir != "/hubs/aa/prime" || !slices.Equal(request.args, []string{"reed", "window", "."}) ||
			request.key != "asking//ly:orch" {
			t.Errorf("checkAction(open-pane) = %+v, %v; want reed window in the prime, keyed by the strand", request, err)
		}
		if _, err := checkAction(actionOpenPane, hub, url.Values{"slug": {""}, "strand": {"ly:gone"}}); err == nil {
			t.Error("checkAction(open-pane) of a strand that asks nothing = nil; want a refusal")
		}
	})
}
