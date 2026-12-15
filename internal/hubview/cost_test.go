// cost_test.go covers the cost panels of the Cost layout over cost facts handed through a hub's reader.

package hubview

import (
	"errors"
	"html"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// costTestNow is the moment the cost panels are drawn at.
var costTestNow = time.Date(2026, time.December, 15, 10, 0, 0, 0, time.UTC)

// costTestFacts returns the window's days 12, 13 and 15 of December, with no session on the 14th.
// The 12th holds two sessions of unknown cost and no dollar.
// The live runs come unordered, and each session of unknown cost names its reason.
func costTestFacts() CostFacts {
	return CostFacts{
		Days: []CostDay{
			{Date: "2026-12-12", Unknown: 2},
			{Date: "2026-12-13", USD: 3, Models: []ModelCost{{"opus", 2.5}, {"sonnet", 0.5}}, Unknown: 1},
			{Date: "2026-12-15", USD: 1.25, Models: []ModelCost{{"opus", 1.25}}},
		},
		Unknown: []UnknownCost{
			{Run: "alpha", Row: "Weave", Role: "implementer", Engine: "claude", Model: "opus-x", Day: "2026-12-13", Reason: "not in the price table"},
			{Run: "bravo", Row: "Plan-Write", Role: "planner", Engine: "gemini", Model: "g-1", Day: "2026-12-12", Reason: "no pricer"},
			{Run: "bravo", Row: "Describe", Role: "writer", Engine: "gemini", Model: "g-1", Day: "2026-12-12", Reason: "no pricer"},
		},
		Undated: 2,
		Live:    []LiveCost{{Slug: "bravo", USD: 1}, {Slug: "alpha", USD: 4.5}},
		Landed:  costTestLanded(),
	}
}

// costTestLanded returns five landed runs, newest first.
// Cedar costs $12 per 100 lines and ash and birch $4, so the median is $4 and only cedar is above 1.5 times it.
// Dogwood has one session of unknown cost among two, and elm has no session of known cost.
// Cedar landed on its own UTC day.
func costTestLanded() []LandedCost {
	usd := func(v float64) *float64 { return &v }
	count := func(v int64) *int64 { return &v }
	lines := func(v int) *int { return &v }
	at := func(day, hour, minute int) time.Time {
		return time.Date(2026, time.December, day, hour, minute, 0, 0, time.UTC)
	}
	priced := func(role string, cost float64) SessionCost {
		return SessionCost{
			Role: role, Model: "opus-x", Input: count(1), Output: count(1), CacheWrite: count(1), CacheRead: count(1), USD: usd(cost),
		}
	}
	unpriced := func(role string) SessionCost { return SessionCost{Role: role, Model: "r-1"} }
	return []LandedCost{
		{
			Slug: "cedar", Tag: "archive/cedar/cccccccccccc", Recipe: "batten", Profile: "default", Landed: at(15, 9, 0),
			USD: usd(6), KnownUSD: 6, Hours: usd(3), Lines: lines(50),
			Rows: []RowCost{
				{
					Name: "Plan-Write", KnownUSD: 1.5, Input: 100, Output: 300, CacheWrite: 200, CacheRead: 400,
					Sessions: []SessionCost{{
						Role: "planner", Model: "opus-x", Input: count(100), Output: count(300), CacheWrite: count(200), CacheRead: count(400),
						USD: usd(1.5), Started: at(15, 7, 0), Ended: at(15, 7, 30),
					}},
				},
				{
					Name: "Weave", KnownUSD: 4.5, Input: 400, Output: 600, CacheWrite: 1000, CacheRead: 2000,
					Sessions: []SessionCost{
						{
							Role: "implementer", Model: "opus-x", Input: count(300), Output: count(400), CacheWrite: count(500), CacheRead: count(1000),
							USD: usd(3), Started: at(15, 7, 30), Ended: at(15, 8, 30),
						},
						{
							Role: "implementer", Model: "opus-x", Input: count(100), Output: count(200), CacheWrite: count(500), CacheRead: count(1000),
							USD: usd(1.5), Started: at(15, 8, 30), Ended: at(15, 8, 45),
						},
					},
				},
			},
		},
		{
			Slug: "ash", Tag: "archive/ash/aaaaaaaaaaaa", Recipe: "tapestry", Profile: "p", Landed: at(14, 20, 0),
			USD: usd(7), KnownUSD: 7, Hours: usd(2), Lines: lines(175),
			Rows: []RowCost{{Name: "Weave", KnownUSD: 7, Sessions: []SessionCost{priced("implementer", 7)}}},
		},
		{
			Slug: "birch", Tag: "archive/birch/bbbbbbbbbbbb", Recipe: "batten", Profile: "default", Landed: at(13, 9, 0),
			USD: usd(2), KnownUSD: 2, Hours: usd(1), Lines: lines(50),
			Rows: []RowCost{{Name: "Weave", KnownUSD: 2, Sessions: []SessionCost{priced("implementer", 2)}}},
		},
		{
			Slug: "dogwood", Tag: "archive/dogwood/dddddddddddd", Recipe: "batten", Profile: "default", Landed: at(12, 10, 0),
			KnownUSD: 1.5, Lines: lines(30), Unknown: 1,
			Rows: []RowCost{{Name: "Weave", KnownUSD: 1.5, Sessions: []SessionCost{priced("implementer", 1.5), unpriced("reviewer")}}},
		},
		{
			Slug: "elm", Tag: "archive/elm/eeeeeeeeeeee", Recipe: "tapestry", Profile: "p", Landed: at(12, 8, 0), Unknown: 2,
			Rows: []RowCost{{Name: "Weave", Sessions: []SessionCost{unpriced("implementer"), unpriced("reviewer")}}},
		},
	}
}

// costTestHub returns a hub whose runs are alpha and bravo in flight, a landed run and one another machine owns.
// Alpha, named T1, has a live session.
func costTestHub(read func(since time.Time, live []string) (CostFacts, error)) Hub {
	return Hub{
		Shortname: "cost", Path: "/hubs/cost", ReadCosts: read,
		ReadRuns: func() ([]HubRun, error) {
			return []HubRun{
				{Slug: "alpha", Handle: "T1", State: runfsm.Running, LiveSession: true},
				{Slug: "bravo", State: runfsm.Running},
				{Slug: "charlie", State: runfsm.Landed},
				{Slug: "delta", State: runfsm.Running, OwnedElsewhere: true},
			}, nil
		},
	}
}

// renderCost renders panel for hub at size over query, with the page's markup unescaped.
func renderCost(t *testing.T, panel Panel, hub Hub, size Size, query url.Values) string {
	t.Helper()
	var page strings.Builder
	request := PanelRequest{Hub: hub, Hubs: []Hub{hub}, Layout: "cost", Size: size, Query: query, Now: costTestNow}
	if err := panel.Render(&page, request); err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	return html.UnescapeString(page.String())
}

func TestCostPanels(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	type asked struct {
		since time.Time
		live  []string
	}
	reading := func() (func(time.Time, []string) (CostFacts, error), *asked) {
		got := &asked{}
		return func(since time.Time, live []string) (CostFacts, error) {
			*got = asked{since: since, live: live}
			return costTestFacts(), nil
		}, got
	}
	full, small := Size{Width: 12, Height: 3}, Size{Width: 4, Height: 2}

	daily := []struct {
		name      string
		query     url.Values
		size      Size
		wantSince time.Time
		want      []string
		absent    []string
	}{
		{
			name: "BarsTodayAndLegend", size: full, wantSince: time.Date(2026, time.December, 2, 0, 0, 0, 0, time.UTC),
			want: []string{
				"<title>2026-12-13 · $3.00 · opus $2.50, sonnet $0.50 · 1 session of unknown cost</title>",
				"<title>2026-12-15 · $1.25 · opus $1.25</title>",
				"<title>2026-12-12 · $0.00 · 2 sessions of unknown cost</title>",
				`<g class="day today">`,
				`href="/h/cost/l/cost?cost-day=2026-12-13"`,
				"$4.25 over 14 days · costs are API list prices",
				"3 sessions of unknown cost, not drawn", "2 sessions with no day",
				`<text class="total"`, `<ul class="legend">`, "<li><svg", "opus</li>", "sonnet</li>",
			},
			absent: []string{"2026-12-14"},
		},
		{
			name: "SelectedDayLinksToClear", query: url.Values{"cost-day": {"2026-12-13"}}, size: full,
			wantSince: time.Date(2026, time.December, 2, 0, 0, 0, 0, time.UTC),
			want:      []string{`<g class="day selected">`, `href="/h/cost/l/cost"`, `href="/h/cost/l/cost?cost-day=2026-12-15"`},
			absent:    []string{`href="/h/cost/l/cost?cost-day=2026-12-13"`},
		},
		{
			name: "WindowOfSevenDays", query: url.Values{"cost-days": {"7"}}, size: full,
			wantSince: time.Date(2026, time.December, 9, 0, 0, 0, 0, time.UTC),
			want:      []string{"over 7 days", `class="current">7 days</a>`},
		},
		{
			name: "WindowNotOfferedFallsBack", query: url.Values{"cost-days": {"5"}}, size: full,
			wantSince: time.Date(2026, time.December, 2, 0, 0, 0, 0, time.UTC),
			want:      []string{"over 14 days", `class="current">14 days</a>`},
		},
		{
			name: "SmallestTileDropsTotalsAndLegend", size: small, wantSince: time.Date(2026, time.December, 2, 0, 0, 0, 0, time.UTC),
			want:   []string{"<title>2026-12-13 · $3.00"},
			absent: []string{"<text", `class="legend"`},
		},
	}
	for _, tt := range daily {
		t.Run("Daily_"+tt.name, func(t *testing.T) {
			t.Parallel()
			read, got := reading()
			page := renderCost(t, costDailyPanel{}, costTestHub(read), tt.size, tt.query)
			if !got.since.Equal(tt.wantSince) || !slices.Equal(got.live, []string{"alpha", "bravo"}) {
				t.Errorf("ReadCosts(%v, %v); want (%v, [alpha bravo])", got.since, got.live, tt.wantSince)
			}
			for _, want := range tt.want {
				if !strings.Contains(page, want) {
					t.Errorf("the daily panel = %s; want it to hold %q", page, want)
				}
			}
			for _, absent := range tt.absent {
				if strings.Contains(page, absent) {
					t.Errorf("the daily panel = %s; want it to leave out %q", page, absent)
				}
			}
		})
	}

	live := []struct {
		name   string
		query  url.Values
		size   Size
		want   []string
		absent []string
	}{
		{
			name: "RunsByCostWithDotAndBars", size: Size{Width: 4, Height: 3},
			want: []string{
				"<title>T1 · $4.50</title>", "<title>bravo · $1.00</title>",
				"3 sessions of unknown cost", "gemini g-1</a> 2 sessions · no pricer",
				"claude opus-x</a> 1 session · not in the price table",
			},
			absent: []string{`class="unknown-sessions"`},
		},
		{
			name: "OpenedGroupListsItsSessions", query: url.Values{"cost-unknown": {"gemini/g-1"}}, size: Size{Width: 4, Height: 3},
			want: []string{
				"<tr><td>bravo</td><td>Plan-Write</td><td>planner</td><td>2026-12-12</td></tr>",
				"<tr><td>bravo</td><td>Describe</td><td>writer</td><td>2026-12-12</td></tr>",
				`href="/h/cost/l/cost"`,
			},
			absent: []string{"2026-12-13"},
		},
		{
			name: "SmallestTileShowsTheCountAlone", size: Size{Width: 3, Height: 2},
			want:   []string{"<title>T1 · $4.50</title>", "3 sessions of unknown cost"},
			absent: []string{"no pricer", "not in the price table"},
		},
	}
	for _, tt := range live {
		t.Run("Live_"+tt.name, func(t *testing.T) {
			t.Parallel()
			read, _ := reading()
			page := renderCost(t, costLivePanel{}, costTestHub(read), tt.size, tt.query)
			if first, second := strings.Index(page, "T1 · $4.50"), strings.Index(page, "bravo · $1.00"); first < 0 || first > second {
				t.Errorf("the live panel = %s; want T1 before bravo", page)
			}
			if got := strings.Count(page, `class="dot"`); got != 1 {
				t.Errorf("the live panel holds %d dots; want 1, for the run with a live session: %s", got, page)
			}
			for _, want := range tt.want {
				if !strings.Contains(page, want) {
					t.Errorf("the live panel = %s; want it to hold %q", page, want)
				}
			}
			for _, absent := range tt.absent {
				if strings.Contains(page, absent) {
					t.Errorf("the live panel = %s; want it to leave out %q", page, absent)
				}
			}
		})
	}

	unread := []struct {
		name string
		hub  Hub
		want string
	}{
		{
			"ReaderFails",
			costTestHub(func(time.Time, []string) (CostFacts, error) { return CostFacts{}, errors.New("origin unreachable") }),
			"origin unreachable",
		},
		{"NoReader", costTestHub(nil), "this hub's costs are not read here"},
	}
	for _, tt := range unread {
		for name, panel := range map[string]Panel{"Daily": costDailyPanel{}, "Live": costLivePanel{}} {
			t.Run(name+"_"+tt.name, func(t *testing.T) {
				t.Parallel()
				page := renderCost(t, panel, tt.hub, full, nil)
				for _, want := range []string{tt.want, "read again within seconds", "`lym report cost` from the prime"} {
					if !strings.Contains(page, want) {
						t.Errorf("the panel = %s; want it to hold %q", page, want)
					}
				}
				if strings.Contains(page, "<svg") {
					t.Errorf("the panel = %s; want no chart", page)
				}
			})
		}
	}
}

func TestCostRunPanels(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	read := func(time.Time, []string) (CostFacts, error) { return costTestFacts(), nil }
	plain := costTestHub(read)
	linked := costTestHub(read)
	linked.ConfigDirs = configengine.Dirs{Board: t.TempDir()}
	failing := costTestHub(func(time.Time, []string) (CostFacts, error) { return CostFacts{}, errors.New("origin unreachable") })
	full, narrow := Size{Width: 12, Height: 3}, Size{Width: 5, Height: 2}
	cedar, dogwood := "archive/cedar/cccccccccccc", "archive/dogwood/dddddddddddd"

	tests := []struct {
		name  string
		panel Panel
		hub   Hub
		size  Size
		query url.Values
		want  []string
		// order lists strings that must appear in this order.
		order  []string
		absent []string
		counts map[string]int
	}{
		{
			name: "Landed_NewestFirstWithTheMarkOnTheDearRun", panel: costLandedPanel{}, hub: plain, size: full,
			want: []string{
				"5 runs · $16.50 known",
				`<td>batten · default</td>`, `<td>12-15 09:00</td>`, `<td>3.0</td>`, `<td>50</td>`,
				`<td class="per100 hot">$12.00</td>`, `<td class="per100">$4.00</td>`,
				`<td class="usd">$1.50+</td>`, `<td class="usd">—</td>`,
				`href="/h/cost/l/cost?cost-run=archive%2Fcedar%2Fcccccccccccc"`,
				`class="current">Landed</a>`,
			},
			order:  []string{">cedar</a>", ">ash</a>", ">birch</a>", ">dogwood</a>", ">elm</a>"},
			counts: map[string]int{`per100 hot`: 1, `<td class="per100">$4.00</td>`: 2},
		},
		{
			name: "Landed_PickedSortOrdersByKnownCost", panel: costLandedPanel{}, hub: plain, size: full,
			query:  url.Values{"cost-sort": {"cost"}},
			want:   []string{`class="current">Cost</a>`},
			order:  []string{">ash</a>", ">cedar</a>", ">birch</a>", ">dogwood</a>", ">elm</a>"},
			absent: []string{`class="current">Landed</a>`},
		},
		{
			name: "Landed_RecipeFilterKeepsOneRecipe", panel: costLandedPanel{}, hub: plain, size: full,
			query:  url.Values{"cost-recipe": {"tapestry"}},
			want:   []string{"2 runs · $7.00 known", ">ash</a>", ">elm</a>", `class="current">tapestry</a>`, "recipe: tapestry"},
			absent: []string{">cedar</a>", ">birch</a>", `per100 hot`},
		},
		{
			name: "Landed_DayFilterKeepsTheMedianOfTheWindow", panel: costLandedPanel{}, hub: plain, size: full,
			query: url.Values{"cost-day": {"2026-12-15"}},
			want: []string{
				"1 run · $6.00 known", ">cedar</a>", `<td class="per100 hot">$12.00</td>`,
				`href="/h/cost/l/cost" hx-get="/h/cost/l/cost" hx-target="body" hx-push-url="true">day 2026-12-15 · clear</a>`,
			},
			absent: []string{">ash</a>"},
		},
		{
			name: "Landed_SmallestTileDropsRecipeLinesAndPicker", panel: costLandedPanel{}, hub: plain, size: narrow,
			want:   []string{">cedar</a>", `>Cost</a>`},
			absent: []string{">Recipe</a>", ">Lines</a>", "batten · default", "<summary>"},
		},
		{
			name: "Run_NoRunPickedAsksToPickOne", panel: costRunPanel{}, hub: plain, size: full,
			want:   []string{"Pick a run in the landed runs"},
			absent: []string{"<svg"},
		},
		{
			name: "Run_TagOutsideTheWindowNamesTheChips", panel: costRunPanel{}, hub: plain, size: full,
			query: url.Values{"cost-run": {"archive/zzz/ffffffffffff"}, "cost-days": {"7"}},
			want:  []string{"archive/zzz/ffffffffffff", "window of 7 days", "chips of the cost-daily panel"},
		},
		{
			name: "Run_SplitBarsScaledToTheDearestRow", panel: costRunPanel{}, hub: linked, size: Size{Width: 5, Height: 3},
			query: url.Values{"cost-run": {cedar}},
			want: []string{
				`<a href="/h/cost/l/runs?run=cedar">cedar</a> · $6.00 · 3 sessions · 3.0 h · 50 lines`,
				"<title>input 400</title>", "<title>output 600</title>", "<title>cache write 1000</title>", "<title>cache read 2000</title>",
				`class="tok input" x="0" width="10"`, `class="tok output" x="10" width="15"`,
				`class="tok cache-write" x="25" width="25"`, `class="tok cache-read" x="50" width="50"`,
				`class="tok input" x="0" width="3"`, `class="tok cache-read" x="20" width="13"`,
				`<span class="usd">$4.50</span>`, `<span class="usd">$1.50</span>`,
				`href="/h/cost/l/cost?cost-row=Weave&cost-run=archive%2Fcedar%2Fcccccccccccc"`,
			},
			absent: []string{"run-sessions", "unknown cost"},
		},
		{
			name: "Run_OpenedRowListsItsSessionsWithTheirSpan", panel: costRunPanel{}, hub: plain, size: full,
			query: url.Values{"cost-run": {cedar}, "cost-row": {"Weave"}},
			want: []string{
				"<caption>Weave</caption>",
				"<tr><td>implementer</td><td>opus-x</td><td>300</td><td>400</td><td>500</td><td>1000</td><td>$3.00</td><td>1h0m0s</td></tr>",
				"<tr><td>implementer</td><td>opus-x</td><td>100</td><td>200</td><td>500</td><td>1000</td><td>$1.50</td><td>15m0s</td></tr>",
			},
			absent: []string{"planner"},
		},
		{
			name: "Run_UnknownFiguresShowAsDashes", panel: costRunPanel{}, hub: plain, size: full,
			query: url.Values{"cost-run": {dogwood}, "cost-row": {"Weave"}},
			want: []string{
				"<b>dogwood</b> · $1.50+ · 2 sessions · — · 30 lines · 1 session of unknown cost",
				"<tr><td>reviewer</td><td>r-1</td><td>—</td><td>—</td><td>—</td><td>—</td><td>—</td><td>—</td></tr>",
			},
		},
		{
			name: "Run_SmallestTileDropsSplitAndSessions", panel: costRunPanel{}, hub: plain, size: Size{Width: 4, Height: 2},
			query:  url.Values{"cost-run": {cedar}, "cost-row": {"Weave"}},
			want:   []string{"Plan-Write", "Weave", "$4.50", "3 sessions"},
			absent: []string{"<svg", "<title>", "run-sessions"},
		},
		{
			name: "Landed_ReaderFailsShowsTheCause", panel: costLandedPanel{}, hub: failing, size: full,
			want:   []string{"origin unreachable", "read again within seconds"},
			absent: []string{"<table"},
		},
		{
			name: "Run_ReaderFailsShowsTheCause", panel: costRunPanel{}, hub: failing, size: full,
			query:  url.Values{"cost-run": {cedar}},
			want:   []string{"origin unreachable", "read again within seconds"},
			absent: []string{"<svg"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			page := renderCost(t, tt.panel, tt.hub, tt.size, tt.query)
			for _, want := range tt.want {
				if !strings.Contains(page, want) {
					t.Errorf("the panel = %s; want it to hold %q", page, want)
				}
			}
			for _, absent := range tt.absent {
				if strings.Contains(page, absent) {
					t.Errorf("the panel = %s; want it to leave out %q", page, absent)
				}
			}
			for text, want := range tt.counts {
				if got := strings.Count(page, text); got != want {
					t.Errorf("the panel holds %q %d times; want %d: %s", text, got, want, page)
				}
			}
			last := -1
			for _, text := range tt.order {
				at := strings.Index(page, text)
				if at < last {
					t.Errorf("the panel = %s; want %q after the one before it", page, text)
				}
				last = max(last, at)
			}
		})
	}
}
