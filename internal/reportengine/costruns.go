// costruns.go adds a cost report's per-run rows: what each landed and each live run cost, split by the run's rows.

package reportengine

import (
	"slices"
	"sort"
	"time"

	"github.com/Knatte18/loomyard/internal/shedrun"
)

// RunCost is the cost of one landed or live run.
// Landed is the commit time of the run's archive tag, absent for a live run.
// A live run has no tag, so Tag is empty.
// CostUSD is nil when any session's cost is unknown or the run has none.
// KnownUSD sums the known session costs,
// and UnpricedSessions counts the sessions of unknown cost.
// Hours is nil when none is known.
// A live run has no hours.
// Sized says the landed-size record exists,
// and LinesAdded and LinesDeleted are then its counts.
// Rows holds one entry for each run row that spawned a session.
type RunCost struct {
	Slug             string       `json:"slug"`
	Tag              string       `json:"tag,omitempty"`
	Recipe           string       `json:"recipe"`
	Profile          string       `json:"profile"`
	Landed           time.Time    `json:"landed,omitzero"`
	CostUSD          *float64     `json:"cost_usd"`
	KnownUSD         float64      `json:"known_usd"`
	UnpricedSessions int          `json:"unpriced_sessions"`
	Hours            *float64     `json:"hours"`
	Sized            bool         `json:"sized"`
	LinesAdded       int          `json:"lines_added"`
	LinesDeleted     int          `json:"lines_deleted"`
	Rows             []RunCostRow `json:"rows"`
}

// RunCostRow is what one row of a run spawned.
// Row is empty for the sessions that name no row.
// KnownUSD sums the known session costs and UnpricedSessions counts the sessions of unknown cost.
// The token sums count an unknown token count as zero.
// Sessions holds the row's session records by start, those with no valid start stamp last.
type RunCostRow struct {
	Row              string                       `json:"row"`
	KnownUSD         float64                      `json:"known_usd"`
	UnpricedSessions int                          `json:"unpriced_sessions"`
	InputTokens      int64                        `json:"input_tokens"`
	CacheWriteTokens int64                        `json:"cache_write_tokens"`
	CacheReadTokens  int64                        `json:"cache_read_tokens"`
	OutputTokens     int64                        `json:"output_tokens"`
	Sessions         []shedrun.SessionUsageRecord `json:"sessions"`
}

// runCostOf builds the cost of the run slug from its usage and the figures priced from it.
// The total cost and the hours come from the figures, the known cost sums the sessions' known costs,
// and the line counts come from the usage when the figures are sized.
// The caller sets Landed.
func runCostOf(slug, tag string, usage shedrun.RunUsage, figures costRun) RunCost {
	run := RunCost{
		Slug:    slug,
		Tag:     tag,
		Recipe:  usage.Run.Recipe,
		Profile: usage.Run.Profile,
		CostUSD: figures.usd,
		Hours:   figures.hours,
		Sized:   figures.sized,
		Rows:    runCostRows(usage.Sessions),
	}
	if figures.sized {
		run.LinesAdded = usage.Landed.LinesAdded
		run.LinesDeleted = usage.Landed.LinesDeleted
	}
	for _, row := range run.Rows {
		run.KnownUSD += row.KnownUSD
		run.UnpricedSessions += row.UnpricedSessions
	}
	return run
}

// runCostRows groups sessions by their row, in the order of each row's first session start.
// A row none of whose sessions has a valid start stamp comes after the rows that have one, in the order it first appears.
func runCostRows(sessions []shedrun.SessionUsageRecord) []RunCostRow {
	// group is a row under construction.
	// first is the earliest valid start among its sessions,
	// and hasStart reports whether one exists.
	type group struct {
		row      RunCostRow
		first    time.Time
		hasStart bool
	}
	var groups []*group
	byRow := map[string]*group{}
	for _, session := range sessions {
		g := byRow[session.Row]
		if g == nil {
			g = &group{row: RunCostRow{Row: session.Row}}
			byRow[session.Row] = g
			groups = append(groups, g)
		}
		if session.CostUSD == nil {
			g.row.UnpricedSessions++
		} else {
			g.row.KnownUSD += *session.CostUSD
		}
		g.row.InputTokens += tokenCount(session.InputTokens)
		g.row.CacheWriteTokens += tokenCount(session.CacheWriteTokens)
		g.row.CacheReadTokens += tokenCount(session.CacheReadTokens)
		g.row.OutputTokens += tokenCount(session.OutputTokens)
		g.row.Sessions = append(g.row.Sessions, session)
		if started, ok := startOf(session); ok && (!g.hasStart || started.Before(g.first)) {
			g.first, g.hasStart = started, true
		}
	}
	sort.SliceStable(groups, func(i, j int) bool {
		a, b := groups[i], groups[j]
		if a.hasStart != b.hasStart {
			return a.hasStart
		}
		return a.hasStart && a.first.Before(b.first)
	})
	rows := make([]RunCostRow, 0, len(groups))
	for _, g := range groups {
		slices.SortStableFunc(g.row.Sessions, compareStart)
		rows = append(rows, g.row)
	}
	return rows
}

// newestFirst orders landed runs by their landing time, the latest first, and by tag among runs landed together.
func newestFirst(runs []RunCost) {
	sort.SliceStable(runs, func(i, j int) bool {
		if !runs[i].Landed.Equal(runs[j].Landed) {
			return runs[i].Landed.After(runs[j].Landed)
		}
		return runs[i].Tag < runs[j].Tag
	})
}

// liveRunCosts returns the cost of each run of live whose slug is not in tagged, the highest known cost first.
// A live run has no tag, no landing time and no hours,
// and its sessions so far give its dollars.
func liveRunCosts(live []liveRun, tagged map[string]bool) []RunCost {
	costs := []RunCost{}
	for _, run := range live {
		if tagged[run.slug] {
			continue
		}
		figures := priceRun(run.usage, nil, "")
		figures.hours = nil
		costs = append(costs, runCostOf(run.slug, "", run.usage, figures))
	}
	sort.SliceStable(costs, func(i, j int) bool {
		if costs[i].KnownUSD != costs[j].KnownUSD {
			return costs[i].KnownUSD > costs[j].KnownUSD
		}
		return costs[i].Slug < costs[j].Slug
	})
	return costs
}

// tokenCount returns the count tokens points at, 0 for an unknown count.
func tokenCount(tokens *int64) int64 {
	if tokens == nil {
		return 0
	}
	return *tokens
}

// startOf returns the session's start stamp in UTC, reporting false when it is absent or not RFC 3339.
func startOf(session shedrun.SessionUsageRecord) (time.Time, bool) {
	started, err := time.Parse(time.RFC3339, session.Started)
	if err != nil {
		return time.Time{}, false
	}
	return started.UTC(), true
}

// compareStart orders sessions by start, those with no valid start stamp last.
func compareStart(a, b shedrun.SessionUsageRecord) int {
	startA, okA := startOf(a)
	startB, okB := startOf(b)
	switch {
	case okA && okB:
		return startA.Compare(startB)
	case okA:
		return -1
	case okB:
		return 1
	}
	return 0
}
