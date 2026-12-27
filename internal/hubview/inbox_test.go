// inbox_test.go covers the inbox items a hub's runs give and how the inbox and hubs panels show them.

package hubview

import (
	"errors"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const testPullRequestURL = "https://github.com/o/r/pull/7"

// inboxTestNow is the moment the inbox tests read their runs at.
var inboxTestNow = time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)

// inboxTestRuns returns runs that give one item of every kind, two of them halts the operator settles,
// and a cancelled run whose records would give one of every kind but a halt.
func inboxTestRuns() []HubRun {
	at := func(ago time.Duration) time.Time { return inboxTestNow.Add(-ago) }
	return []HubRun{
		{Slug: "alpha", Handle: "T1", Title: "Alpha", State: runfsm.Halted, Row: "Code-Review", Halt: &Halt{
			Class: stopclass.ClassOperatorStep, HaltsAtRow: 1, StuckCause: "needs a key", Since: at(time.Hour),
		}},
		{Slug: "bravo", State: runfsm.Halted, Row: "Weave", Halt: &Halt{
			Class: stopclass.ClassRowDefect, HaltsAtRow: 3, Since: at(2 * time.Hour), ChaseAfter: 30 * time.Minute,
		}},
		{Slug: "charlie", State: runfsm.Halted, Row: "Weave", Halt: &Halt{
			Class: stopclass.ClassOwnerHalt, HaltsAtRow: 1, Since: at(30 * time.Minute),
		}},
		{
			Slug: "delta", Title: "Delta", State: runfsm.Landing, Row: "PR-Review", RowSince: at(3 * time.Hour),
			PullRequest: &PullRequest{Number: 7, URL: testPullRequestURL},
			Asks:        []ParentAsk{{Number: 1, Round: 2, AskedAt: at(10 * time.Minute), Deadline: inboxTestNow.Add(5 * time.Minute)}},
			Notices:     []Notice{{Condition: "quiet", Since: at(20 * time.Minute)}},
			Asking:      []AskingSession{{Strand: "ly:delta:weaver", Since: at(5 * time.Minute)}},
		},
		{Slug: "echo", State: runfsm.Halted, Row: "Plan", Halt: &Halt{
			Since: at(4 * time.Hour), ChaseAfter: 30 * time.Minute, Awaiting: true,
		}},
		{Slug: "foxtrot", State: runfsm.Queued},
		{Slug: "golf", State: runfsm.Halted, Row: "Plan", Halt: &Halt{
			Class: "a-later-builds-class", HaltsAtRow: 1, Since: at(3 * time.Hour),
		}},
		{
			Slug: "hotel", State: runfsm.Cancelled, Row: "PR-Review",
			PullRequest: &PullRequest{Number: 8, URL: testPullRequestURL},
			Asks:        []ParentAsk{{Number: 1, Round: 1, AskedAt: at(time.Minute), Deadline: inboxTestNow}},
			Notices:     []Notice{{Condition: "driver-dead", Since: at(time.Minute)}},
			Asking:      []AskingSession{{Strand: "ly:hotel:weaver", Since: at(time.Minute)}},
		},
	}
}

func TestInboxItems(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	items := InboxItems(inboxTestRuns())
	type entry struct {
		kind InboxKind
		slug string
	}
	var got []entry
	for _, item := range items {
		got = append(got, entry{item.Kind, item.Slug})
	}
	want := []entry{
		{KindOperatorHalt, "alpha"}, {KindOperatorHalt, "charlie"},
		{KindAsk, "delta"}, {KindNotice, "delta"}, {KindPullRequest, "delta"}, {KindAsking, "delta"},
		{KindHeldHalt, "echo"}, {KindHeldHalt, "golf"}, {KindHeldHalt, "bravo"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("InboxItems() kinds = %v; want %v", got, want)
	}
	if n := OperatorCount(items); n != 6 {
		t.Errorf("OperatorCount() = %d; want 6, every item but the halts others settle", n)
	}
	if first := items[0]; first.Name != "T1" || first.Title != "Alpha" || first.Detail != "operator-step at Code-Review, halt 1 there: needs a key" {
		t.Errorf("first item = %+v; want T1's operator-step halt with its row, count and cause", first)
	}
	if bravo := items[len(items)-1]; bravo.ChaseAfter != 30*time.Minute {
		t.Errorf("held halt = %+v; want it chased after 30m", bravo)
	}
	if echo := items[len(items)-3]; echo.Detail != "waits at Plan" || echo.ChaseAfter != 0 {
		t.Errorf("awaiting halt with no class = %+v; want a wait at Plan with no chase", echo)
	}
	unclassed := InboxItems([]HubRun{{Slug: "india", State: runfsm.Halted, Row: "Plan", Halt: &Halt{ChaseAfter: time.Minute}}})
	if len(unclassed) != 1 || unclassed[0].Detail != "halt at Plan" || unclassed[0].ChaseAfter != time.Minute {
		t.Errorf("InboxItems(blocked halt with no class) = %+v; want a held halt at Plan, chased", unclassed)
	}
	prime := InboxItems([]HubRun{{Asking: []AskingSession{{Strand: "ly:orch"}}}})
	if len(prime) != 1 || prime[0].Kind != KindAsking || prime[0].Name != "ly:orch" || prime[0].Detail != "asks" {
		t.Errorf("InboxItems(prime session) = %+v; want one asking item named by its strand", prime)
	}
}

func TestInboxPanel(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	hub := Hub{Shortname: "aa", Path: "/hubs/aa", ReadRuns: func() ([]HubRun, error) { return inboxTestRuns(), nil }}
	render := func(t *testing.T, size Size, query url.Values, now time.Time) string {
		t.Helper()
		var page strings.Builder
		err := inboxPanel{}.Render(&page, PanelRequest{Hub: hub, Hubs: []Hub{hub}, Layout: "now", Size: size, Query: query, Now: now})
		if err != nil {
			t.Fatalf("Render() error = %v", err)
		}
		return page.String()
	}

	t.Run("FullTileGroupsEveryKind", func(t *testing.T) {
		t.Parallel()
		page := render(t, Size{Width: 8, Height: 4}, nil, inboxTestNow)
		for _, want := range []string{
			"<h4>Halts you settle</h4>", `<h4 class="muted">Halts others settle</h4>`,
			`<span class="deadline near">due in 5m0s</span>`, "chased after 30m0s", "1h0m0s ago",
			`<a href="` + testPullRequestURL + `" target="_blank" rel="noopener">open</a>`,
		} {
			if !strings.Contains(page, want) {
				t.Errorf("Render() = %s; want it to hold %q", page, want)
			}
		}
	})

	t.Run("FullTileOffersEachItemsActions", func(t *testing.T) {
		t.Parallel()
		runs := inboxTestRuns()
		runs[0].Rows = []string{"Plan", "Code-Review"}
		runs[2].Halt.Circling = []string{ActionCirclingContinue, ActionCirclingAccept}
		runs[3].Asks = []ParentAsk{
			{Number: 1, Round: 1, AskedAt: inboxTestNow.Add(-time.Hour), Deadline: inboxTestNow.Add(time.Hour)},
			{Number: 2, Round: 2, AskedAt: inboxTestNow, Deadline: inboxTestNow.Add(time.Hour), Latest: true},
		}
		withRuns := Hub{Shortname: "aa", ReadRuns: func() ([]HubRun, error) { return runs, nil }}
		renderWith := func(flights func(string) (flight, bool)) string {
			var page strings.Builder
			err := inboxPanel{}.Render(&page, PanelRequest{
				Hub: withRuns, Layout: "now", Size: Size{Width: 8, Height: 4}, Now: inboxTestNow, Flights: flights,
			})
			if err != nil {
				t.Fatalf("Render() error = %v", err)
			}
			return page.String()
		}

		page := renderWith(nil)
		for want, n := range map[string]int{
			// Alpha's and charlie's halts are the operator's,
			// and the held ones offer nothing.
			`hx-post="/h/aa/a/resume"`:            2,
			`hx-post="/h/aa/a/cancel"`:            2,
			`hx-post="/h/aa/a/decision"`:          2,
			`hx-post="/h/aa/a/goto"`:              1,
			`hx-post="/h/aa/a/circling-continue"`: 1,
			`hx-post="/h/aa/a/circling-accept"`:   1,
			`hx-post="/h/aa/a/answer"`:            1,
			`name="ask" value="2"`:                1,
			`<textarea name="change"`:             1,
			`<select name="severity"`:             1,
			"<option>BLOCKING</option><option>MEDIUM</option><option>LOW</option><option>NIT</option>": 1,
			`class="add-finding"`:                   1,
			`hx-post="/h/aa/a/pr-continue"`:         1,
			`hx-post="/h/aa/a/open-pane"`:           1,
			`name="strand" value="ly:delta:weaver"`: 1,
			`<option>Code-Review</option>`:          1,
			"<fieldset disabled>":                   0,
			`hx-post="/h/aa/end"`:                   0,
			`<input type="hidden" name="key"`:       0,
		} {
			if got := strings.Count(page, want); got != n {
				t.Errorf("Render() holds %q %d times; want %d: %s", want, got, n, page)
			}
		}

		alpha := itemKey(KindOperatorHalt, "alpha", 0)
		running := renderWith(func(key string) (flight, bool) {
			return flight{action: actionCancel, start: inboxTestNow.Add(-5 * time.Second)}, key == alpha
		})
		for _, want := range []string{"running cancel since 5s", "<fieldset disabled>", `name="key" value="halts/alpha/0"`, `hx-post="/h/aa/end"`} {
			if strings.Count(running, want) != 1 {
				t.Errorf("Render(running) = %s; want %q once", running, want)
			}
		}
		refusedAt := func(finished time.Time) string {
			return renderWith(func(key string) (flight, bool) {
				return flight{action: actionCancel, done: true, refusal: "the run is landing", finished: finished}, key == alpha
			})
		}
		refused := refusedAt(inboxTestNow)
		if !strings.Contains(refused, `<span class="cause">the run is landing</span>`) || strings.Contains(refused, "<fieldset disabled>") {
			t.Errorf("Render(refused) = %s; want the refusal under the item and its forms enabled", refused)
		}
		// Alpha's halt began an hour ago, so this refusal answered an earlier halt of the run.
		if stale := refusedAt(inboxTestNow.Add(-2 * time.Hour)); strings.Contains(stale, "the run is landing") {
			t.Errorf("Render(refused before the halt) = %s; want no refusal under the item", stale)
		}
	})

	t.Run("ARunAnotherMachineOwnsDisablesItsActions", func(t *testing.T) {
		t.Parallel()
		run := inboxTestRuns()[0]
		run.OwnedElsewhere, run.Owner, run.AdoptSubject = true, "oslo", "root"
		run.PushedAt = inboxTestNow.Add(-time.Hour)
		owned := Hub{Shortname: "aa", ReadRuns: func() ([]HubRun, error) { return []HubRun{run}, nil }}
		var page strings.Builder
		err := inboxPanel{}.Render(&page, PanelRequest{Hub: owned, Layout: "now", Size: Size{Width: 8, Height: 4}, Now: inboxTestNow})
		if err != nil {
			t.Fatalf("Render() error = %v", err)
		}
		for _, want := range []string{
			"owned by oslo, pushed 1h0m0s ago",
			`<fieldset disabled title="oslo owns this run; act on it there, or run lym adopt root here to take it over">`,
		} {
			if !strings.Contains(page.String(), want) {
				t.Errorf("Render() = %s; want it to hold %q", page.String(), want)
			}
		}
	})

	t.Run("KindFilterKeepsOneKind", func(t *testing.T) {
		t.Parallel()
		page := render(t, Size{Width: 8, Height: 4}, url.Values{inboxFilterParam: {string(KindPullRequest)}}, inboxTestNow)
		if !strings.Contains(page, "pull request #7 waits for your word at PR-Review") || strings.Contains(page, "ask 1 of round 2") {
			t.Errorf("Render(pull-requests) = %s; want the pull request alone", page)
		}
	})

	t.Run("FilterLinksKeepTheOtherPanelsFilters", func(t *testing.T) {
		t.Parallel()
		page := render(t, Size{Width: 8, Height: 4}, url.Values{gateStatusParam: {gateRunning}}, inboxTestNow)
		for _, want := range []string{
			`<a href="/h/aa/l/now?gate-status=running&amp;inbox=pull-requests"`,
			`<a href="/h/aa/l/now?gate-status=running"`,
		} {
			if !strings.Contains(page, want) {
				t.Errorf("Render() = %s; want it to hold %q", page, want)
			}
		}
	})

	t.Run("AnAskPastItsDeadlineReadsOverdue", func(t *testing.T) {
		t.Parallel()
		page := render(t, Size{Width: 8, Height: 4}, nil, inboxTestNow.Add(7*time.Minute))
		if want := `<span class="deadline near">overdue 2m0s</span>`; !strings.Contains(page, want) {
			t.Errorf("Render() = %s; want it to hold %q", page, want)
		}
	})

	t.Run("SmallestTileShowsOneLinePerItem", func(t *testing.T) {
		t.Parallel()
		page := render(t, Size{Width: 4, Height: 2}, nil, inboxTestNow)
		if strings.Contains(page, "<h4") || strings.Contains(page, "<nav>") {
			t.Errorf("Render(4x2) = %s; want no headings and no filters", page)
		}
		if n := strings.Count(page, `<li><a href="/h/aa/l/now?inbox=`); n != 9 {
			t.Errorf("Render(4x2) = %s; holds %d lines opening the full inbox, want 9", page, n)
		}
	})
}

func TestHubsPanelShowsRuns(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	onDialog := HubRun{Slug: "india", Title: "India", State: runfsm.Running, Row: "Weave", Asking: []AskingSession{{Strand: "ly:india:weaver"}}}
	hub := Hub{Shortname: "aa", Path: "/hubs/aa", ReadRuns: func() ([]HubRun, error) { return append(inboxTestRuns(), onDialog), nil }}
	failing := Hub{Shortname: "bb", Path: "/hubs/bb", ReadRuns: func() ([]HubRun, error) { return nil, errors.New("the board is gone") }}
	render := func(t *testing.T, size Size) string {
		t.Helper()
		var page strings.Builder
		if err := (hubsPanel{}).Render(&page, PanelRequest{Hub: hub, Hubs: []Hub{hub, failing}, Layout: "now", Size: size, Now: inboxTestNow}); err != nil {
			t.Fatalf("Render() error = %v", err)
		}
		return page.String()
	}

	page := render(t, Size{Width: 4, Height: 4})
	for _, want := range []string{
		`<a class="inbox-count due" href="/h/aa/l/now">inbox 7</a>`,
		`<span class="state-halted">halted 5</span> <span class="state-running">running 1</span> <span class="state-landing">landing 1</span> <span class="state-queued">queued 1</span>`,
		`<p class="run"><b>india</b> India · Weave · waits on a dialog</p>`,
		`<p class="run halted"><b>T1</b> Alpha · Code-Review · halted</p>`,
		`<p class="run"><b>delta</b> Delta · PR-Review · landing</p>`,
		"its runs cannot be read: the board is gone",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("Render(4x4) = %s; want it to hold %q", page, want)
		}
	}
	if strings.Contains(page, "foxtrot") {
		t.Errorf("Render(4x4) = %s; want no line for the queued run", page)
	}
	small := render(t, Size{Width: 4, Height: 2})
	if strings.Contains(small, `class="run`) || strings.Contains(small, "/hubs/aa</p>") || !strings.Contains(small, "halted 5") {
		t.Errorf("Render(4x2) = %s; want the counts and no path or run lines", small)
	}
}
