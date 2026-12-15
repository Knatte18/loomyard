// costruns.go implements the cost-landed and cost-run panels of the Cost layout.
// It also holds the landed runs' cost facts they draw, which the CLI layer reads from the hub's cost report.

package hubview

import (
	"cmp"
	"embed"
	"fmt"
	"html/template"
	"io"
	"math"
	"slices"
	"strconv"
	"time"
)

const (
	costLandedPanelName = "cost-landed"
	costRunPanelName    = "cost-run"
	// costRecipeParam is the page's query parameter that keeps the landed runs of one recipe.
	costRecipeParam = "cost-recipe"
	// costSortParam is the page's query parameter that picks the column the landed runs are sorted by.
	costSortParam = "cost-sort"
	// costRunParam is the page's query parameter that selects one landed run by its archive tag.
	costRunParam = "cost-run"
	// costRowParam is the page's query parameter that opens the sessions of one row of the selected run.
	costRowParam = "cost-row"
	// The columns the landed runs sort by; the landing time is the default.
	costSortRun    = "run"
	costSortRecipe = "recipe"
	costSortLanded = "landed"
	costSortCost   = "cost"
	costSortHours  = "hours"
	costSortLines  = "lines"
	costSortPer100 = "per100"
	// costHotFactor is the multiple of the median dollars per 100 changed lines above which a run is marked.
	costHotFactor = 1.5
	// costLandedFullWidth and costLandedFullHeight are the smallest tile extent that shows the full landed panel.
	// Below it the panel leaves out recipe and lines.
	costLandedFullWidth  = 7
	costLandedFullHeight = 3
	// costRunFullWidth and costRunFullHeight are the smallest tile extent that shows the full run panel.
	// Below it the panel leaves out the token split and sessions.
	costRunFullWidth  = 5
	costRunFullHeight = 3
	// costRunBarWidth is the width of the longest row bar, and costRunBarHeight the height of every one.
	costRunBarWidth  = 100
	costRunBarHeight = 8
	// costDash stands in for a figure that is unknown.
	costDash = "—"
	// costNoRowLabel names the sessions that carry no row.
	costNoRowLabel = "(no row)"
)

// landedColumn is one column head of the landed runs' table.
type landedColumn struct {
	sort  string
	label string
	// wide marks a column the smallest tile leaves out.
	wide bool
}

// landedColumns are the landed runs' columns in order.
var landedColumns = []landedColumn{
	{costSortRun, "Run", false},
	{costSortRecipe, "Recipe", true},
	{costSortLanded, "Landed", false},
	{costSortCost, "Cost", false},
	{costSortHours, "Hours", false},
	{costSortLines, "Lines", true},
	{costSortPer100, "$/100 lines", false},
}

//go:embed templates/costlanded.html templates/costrun.html
var costRunFiles embed.FS

var (
	costLandedTemplate = template.Must(template.ParseFS(costRunFiles, "templates/costlanded.html"))
	costRunTemplate    = template.Must(template.ParseFS(costRunFiles, "templates/costrun.html"))
)

// LandedCost is the cost of one landed run.
// An unknown figure is nil.
type LandedCost struct {
	Slug    string
	Tag     string
	Recipe  string
	Profile string
	// Landed is the commit time of the run's archive tag.
	Landed time.Time
	// USD is nil when any session's cost is unknown or the run has no session.
	USD *float64
	// KnownUSD sums the known session costs.
	KnownUSD float64
	// Hours is the run's active time, nil when none is known.
	Hours *float64
	// Lines is the count of changed lines the run landed, nil when its size is not recorded.
	Lines *int
	// Unknown counts the sessions of unknown cost.
	Unknown int
	Rows    []RowCost
}

// RowCost is what the sessions of one run row cost.
// Name is empty for the sessions that name no row, and a token sum counts an unknown count as zero.
type RowCost struct {
	Name       string
	KnownUSD   float64
	Input      int64
	Output     int64
	CacheWrite int64
	CacheRead  int64
	Sessions   []SessionCost
}

// SessionCost is one session of a row.
// A count or the dollars is nil when unknown, and a time is zero when the record holds none.
type SessionCost struct {
	Role       string
	Model      string
	Input      *int64
	Output     *int64
	CacheWrite *int64
	CacheRead  *int64
	USD        *float64
	Started    time.Time
	Ended      time.Time
}

// costLandedPanel lists the landed runs of the window with their cost.
type costLandedPanel struct{}

// costRunPanel breaks one landed run's cost down by row.
type costRunPanel struct{}

// costLandedPage is what the landed panel's template renders.
type costLandedPage struct {
	// Cause is why the costs do not read, empty when they do.
	Cause string
	// Compact leaves out the recipe and lines columns and the recipe picker.
	Compact  bool
	Recipe   string
	Recipes  []runsLink
	Subtitle string
	// DayLabel and DayURL are the link that clears the selected day, empty when no day is selected.
	DayLabel string
	DayURL   string
	Heads    []runsLink
	Lines    []landedLine
}

// landedLine is one landed run as the table shows it.
type landedLine struct {
	Name     string
	URL      string
	Selected bool
	Recipe   string
	Landed   string
	Cost     string
	Hours    string
	Lines    string
	Per100   string
	// Hot marks a run whose dollars per 100 lines are well above the window's median.
	Hot bool
}

// Smallest implements Panel.
func (costLandedPanel) Smallest() Size {
	return Size{Width: 5, Height: 2}
}

// Render implements Panel.
// A tile narrower than seven columns or lower than three rows leaves out recipe and lines.
// It also folds the recipe picker away.
func (costLandedPanel) Render(w io.Writer, request PanelRequest) error {
	page := costLandedPage{Compact: request.Size.Width < costLandedFullWidth || request.Size.Height < costLandedFullHeight}
	facts, _, err := readCosts(request)
	if err != nil {
		page.Cause = costCause(err)
	} else {
		fillLandedPage(&page, request, facts.Landed)
	}
	markup, err := request.template("costlanded.html", costLandedTemplate)
	if err != nil {
		return err
	}
	return markup.Execute(w, page)
}

// fillLandedPage sets the picker, heads and lines of page from the window's landed runs, newest first.
// The mark's median is taken over every run of the window, before the recipe and day filters.
func fillLandedPage(page *costLandedPage, request PanelRequest, window []LandedCost) {
	recipe, day := request.Query.Get(costRecipeParam), request.Query.Get(costDayParam)
	sortKey := cmp.Or(request.Query.Get(costSortParam), costSortLanded)

	var figures []float64
	var recipes []string
	for _, run := range window {
		if figure, known := per100Lines(run); known {
			figures = append(figures, figure)
		}
		if run.Recipe != "" && !slices.Contains(recipes, run.Recipe) {
			recipes = append(recipes, run.Recipe)
		}
	}
	slices.Sort(recipes)
	hotAbove := costHotFactor * median(figures)

	page.Recipe = cmp.Or(recipe, runsAll)
	page.Recipes = []runsLink{{Label: runsAll, URL: filterURL(request, map[string]string{costRecipeParam: ""}), Current: recipe == ""}}
	for _, name := range recipes {
		page.Recipes = append(page.Recipes, runsLink{
			Label: name, URL: filterURL(request, map[string]string{costRecipeParam: name}), Current: name == recipe,
		})
	}
	if day != "" {
		page.DayLabel = "day " + day + " · clear"
		page.DayURL = filterURL(request, map[string]string{costDayParam: ""})
	}
	for _, column := range landedColumns {
		if page.Compact && column.wide {
			continue
		}
		page.Heads = append(page.Heads, runsLink{
			Label: column.label, Current: column.sort == sortKey,
			URL: filterURL(request, map[string]string{costSortParam: column.sort}),
		})
	}

	shown := slices.DeleteFunc(slices.Clone(window), func(run LandedCost) bool {
		return recipe != "" && run.Recipe != recipe || day != "" && run.Landed.UTC().Format(costDateLayout) != day
	})
	sortRunCosts(shown, sortKey)
	selected := request.Query.Get(costRunParam)
	sum := 0.0
	for _, run := range shown {
		sum += run.KnownUSD
		line := landedLine{
			Name: run.Slug, Selected: run.Tag == selected, Recipe: run.Recipe + " · " + run.Profile,
			URL:    filterURL(request, map[string]string{costRunParam: run.Tag, costRowParam: ""}),
			Landed: run.Landed.UTC().Format(clockFormat), Cost: formatRunCost(run),
			Hours: costDash, Lines: costDash, Per100: costDash,
		}
		if run.Hours != nil {
			line.Hours = strconv.FormatFloat(*run.Hours, 'f', 1, 64)
		}
		if run.Lines != nil {
			line.Lines = strconv.Itoa(*run.Lines)
		}
		if figure, known := per100Lines(run); known {
			line.Per100, line.Hot = formatUSD(figure), figure > hotAbove
		}
		page.Lines = append(page.Lines, line)
	}
	page.Subtitle = fmt.Sprintf("%s · %s known", countRuns(len(shown)), formatUSD(sum))
}

// per100Lines returns the run's dollars per 100 changed lines.
// It reports false for a run whose cost is unknown or whose landed size is not above zero.
func per100Lines(run LandedCost) (float64, bool) {
	if run.USD == nil || run.Lines == nil || *run.Lines <= 0 {
		return 0, false
	}
	return *run.USD / float64(*run.Lines) * 100, true
}

// median returns the middle of values, the mean of the two middle ones when their count is even, and 0 for none.
func median(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	ordered := slices.Sorted(slices.Values(values))
	middle := len(ordered) / 2
	if len(ordered)%2 == 1 {
		return ordered[middle]
	}
	return (ordered[middle-1] + ordered[middle]) / 2
}

// sortRunCosts sorts runs by the column of key.
// Run and recipe sort ascending, and the rest descending with a run of no figure last.
// The landing time, the default and any key no column has, puts the latest landed first.
// A tie keeps the order the runs came in.
func sortRunCosts(runs []LandedCost, key string) {
	optional := func(a, b *float64) int {
		switch {
		case a == nil && b == nil:
			return 0
		case a == nil:
			return 1
		case b == nil:
			return -1
		}
		return cmp.Compare(*b, *a)
	}
	var compare func(a, b LandedCost) int
	switch key {
	case costSortRun:
		compare = func(a, b LandedCost) int { return cmp.Compare(a.Slug, b.Slug) }
	case costSortRecipe:
		compare = func(a, b LandedCost) int {
			return cmp.Or(cmp.Compare(a.Recipe, b.Recipe), cmp.Compare(a.Profile, b.Profile))
		}
	case costSortCost:
		compare = func(a, b LandedCost) int { return cmp.Compare(b.KnownUSD, a.KnownUSD) }
	case costSortHours:
		compare = func(a, b LandedCost) int { return optional(a.Hours, b.Hours) }
	case costSortLines:
		asFloat := func(lines *int) *float64 {
			if lines == nil {
				return nil
			}
			count := float64(*lines)
			return &count
		}
		compare = func(a, b LandedCost) int { return optional(asFloat(a.Lines), asFloat(b.Lines)) }
	case costSortPer100:
		compare = func(a, b LandedCost) int {
			var figureA, figureB *float64
			if figure, known := per100Lines(a); known {
				figureA = &figure
			}
			if figure, known := per100Lines(b); known {
				figureB = &figure
			}
			return optional(figureA, figureB)
		}
	default:
		compare = func(a, b LandedCost) int { return b.Landed.Compare(a.Landed) }
	}
	slices.SortStableFunc(runs, compare)
}

// formatRunCost returns the run's dollars, its known sum with a "+" when a session's cost is unknown,
// and a dash when no session's cost is known.
func formatRunCost(run LandedCost) string {
	if run.USD != nil {
		return formatUSD(*run.USD)
	}
	sessions := -run.Unknown
	for _, row := range run.Rows {
		sessions += len(row.Sessions)
	}
	if sessions > 0 {
		return formatUSD(run.KnownUSD) + "+"
	}
	return costDash
}

// countRuns returns n with the noun, such as "1 run" or "3 runs".
func countRuns(n int) string {
	if n == 1 {
		return "1 run"
	}
	return strconv.Itoa(n) + " runs"
}

// costRunPage is what the run panel's template renders.
type costRunPage struct {
	// Cause is why the costs do not read, empty when they do.
	Cause string
	// Notice says why no run is shown, empty when one is.
	Notice string
	// Compact leaves out the token split and the sessions.
	Compact bool
	Name    string
	// NameURL links the run in the Runs layout, empty where the hub has none.
	NameURL string
	Cost    string
	// Sessions, Hours, Lines and Unknown are the run's figures as text; Unknown is empty when no session's cost is unknown.
	Sessions string
	Hours    string
	Lines    string
	Unknown  string
	Rows     []runRowCostLine
	// OpenRow names the row whose sessions are listed, and Opened lists them.
	OpenRow string
	Opened  []sessionCostLine
}

// runRowCostLine is one row of the run: its name, its cost and its bar split by token kind.
type runRowCostLine struct {
	Name    string
	URL     string
	Open    bool
	Cost    string
	BarBox  int
	BarRows int
	Parts   []tokenPart
}

// tokenPart is one token kind's part of a row's bar.
type tokenPart struct {
	Class  string
	X      int
	Width  int
	Height int
	Title  string
}

// sessionCostLine is one session of the opened row.
type sessionCostLine struct {
	Role       string
	Model      string
	Input      string
	Output     string
	CacheWrite string
	CacheRead  string
	Cost       string
	Span       string
}

// Smallest implements Panel.
func (costRunPanel) Smallest() Size {
	return Size{Width: 4, Height: 2}
}

// Render implements Panel.
// A tile narrower than five columns or lower than three rows leaves out the token split and the session rows.
func (costRunPanel) Render(w io.Writer, request PanelRequest) error {
	page := costRunPage{Compact: request.Size.Width < costRunFullWidth || request.Size.Height < costRunFullHeight}
	facts, _, err := readCosts(request)
	if err != nil {
		page.Cause = costCause(err)
	} else {
		tag := request.Query.Get(costRunParam)
		window, _ := costWindow(request)
		at := slices.IndexFunc(facts.Landed, func(run LandedCost) bool { return run.Tag == tag })
		switch {
		case tag == "":
			page.Notice = "Pick a run in the landed runs to see what each of its rows cost."
		case at < 0:
			page.Notice = fmt.Sprintf("No landed run has the tag %s in the window of %d days; "+
				"a longer window is picked with the chips of the cost-daily panel.", tag, window)
		default:
			fillRunPage(&page, request, facts.Landed[at])
		}
	}
	markup, err := request.template("costrun.html", costRunTemplate)
	if err != nil {
		return err
	}
	return markup.Execute(w, page)
}

// fillRunPage sets the figures, row lines and opened sessions of page from run.
func fillRunPage(page *costRunPage, request PanelRequest, run LandedCost) {
	page.Name = run.Slug
	if hasRunsLayout(request.dev, request.Hub) {
		page.NameURL = runsPageURL(request.Hub.Shortname, runParam, run.Slug)
	}
	page.Cost = formatRunCost(run)
	sessions := 0
	most := 0.0
	for _, row := range run.Rows {
		sessions += len(row.Sessions)
		most = max(most, row.KnownUSD)
	}
	page.Sessions = countSessions(sessions)
	page.Hours, page.Lines = costDash, costDash
	if run.Hours != nil {
		page.Hours = strconv.FormatFloat(*run.Hours, 'f', 1, 64) + " h"
	}
	if run.Lines != nil {
		page.Lines = strconv.Itoa(*run.Lines) + " lines"
	}
	if run.Unknown > 0 {
		page.Unknown = countSessions(run.Unknown) + " of unknown cost"
	}

	opened := request.Query.Get(costRowParam)
	for _, row := range run.Rows {
		key := cmp.Or(row.Name, costNoRowLabel)
		line := runRowCostLine{Name: key, Open: key == opened, Cost: formatUSD(row.KnownUSD), BarBox: costRunBarWidth, BarRows: costRunBarHeight}
		pick := key
		if line.Open {
			pick = ""
			page.OpenRow = key
			for _, session := range row.Sessions {
				page.Opened = append(page.Opened, sessionLineOf(session))
			}
		}
		line.URL = filterURL(request, map[string]string{costRowParam: pick})
		if most > 0 {
			line.Parts = tokenParts(row, int(math.Round(row.KnownUSD/most*costRunBarWidth)))
		}
		page.Rows = append(page.Rows, line)
	}
}

// tokenParts splits a bar of length pixels among the row's four token sums.
// The order is input, output, cache write, cache read.
// Each part's edges are rounded from the running share, so the parts always add up to length.
func tokenParts(row RowCost, length int) []tokenPart {
	kinds := []struct {
		class, label string
		count        int64
	}{
		{"input", "input", row.Input},
		{"output", "output", row.Output},
		{"cache-write", "cache write", row.CacheWrite},
		{"cache-read", "cache read", row.CacheRead},
	}
	total := row.Input + row.Output + row.CacheWrite + row.CacheRead
	parts := make([]tokenPart, 0, len(kinds))
	var running int64
	edge := 0
	for _, kind := range kinds {
		running += kind.count
		next := 0
		if total > 0 {
			next = int(math.Round(float64(running) / float64(total) * float64(length)))
		}
		parts = append(parts, tokenPart{
			Class: "tok " + kind.class, X: edge, Width: next - edge, Height: costRunBarHeight,
			Title: kind.label + " " + strconv.FormatInt(kind.count, 10),
		})
		edge = next
	}
	return parts
}

// sessionLineOf returns the row of the opened sessions' table for session.
// Its time is the span from its start to its end, as the record holds no active time.
func sessionLineOf(session SessionCost) sessionCostLine {
	count := func(n *int64) string {
		if n == nil {
			return costDash
		}
		return strconv.FormatInt(*n, 10)
	}
	line := sessionCostLine{
		Role: session.Role, Model: session.Model,
		Input: count(session.Input), Output: count(session.Output), CacheWrite: count(session.CacheWrite), CacheRead: count(session.CacheRead),
		Cost: costDash, Span: costDash,
	}
	if session.USD != nil {
		line.Cost = formatUSD(*session.USD)
	}
	if !session.Started.IsZero() && session.Ended.After(session.Started) {
		line.Span = formatSpan(session.Ended.Sub(session.Started))
	}
	return line
}
