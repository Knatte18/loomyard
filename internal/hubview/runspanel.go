// runspanel.go implements the run list.
// It also holds what every run panel shares.
// That is the run the page's query selects, the facts of each row a run reached and the strip of a run's recipe rows.

package hubview

import (
	"cmp"
	"embed"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/viewconfig"
)

const (
	runsPanelName = "runs"
	// runsLayoutSegment is the URL segment of the shipped Runs layout, which a run's links open.
	runsLayoutSegment = "runs"
	// runParam is the page's query parameter that selects the run the run panels show.
	runParam = "run"
	// The page's query parameters of the run list's state, recipe and beam filters and of its sort.
	runsStateParam  = "runs-state"
	runsRecipeParam = "runs-recipe"
	runsBeamParam   = "runs-beam"
	runsSortParam   = "runs-sort"
	// runsInFlight and runsAll are the state filters of the runs in flight, the default, and of every run.
	// Any other value of the state filter is one run state.
	runsInFlight = "in-flight"
	runsAll      = "all"
	// runsSortTime is the default sort, by time at row, longest first.
	runsSortTime = "time"
	// stripPitch is the distance between the left edges of two boxes of a row strip, in its view box's units.
	stripPitch = 10
)

// listedInFlight are the states the run list shows by default: those in flight, but neither queued nor parked.
var listedInFlight = []runfsm.State{
	runfsm.Starting, runfsm.Running, runfsm.Halted, runfsm.Paused, runfsm.Landing, runfsm.Cancelling,
}

// runsChips are the run list's state filters, in the order the panel offers them.
var runsChips = []struct{ value, label string }{
	{runsInFlight, "in flight"},
	{string(runfsm.Queued), "queued"},
	{string(runfsm.Parked), "parked"},
	{string(runfsm.Landed), "landed"},
	{string(runfsm.Cancelled), "cancelled"},
	{runsAll, "all"},
}

// runsColumn is one column of the run list: its head and the sort its head picks.
type runsColumn struct {
	sort  string
	label string
	// wide marks a column the smallest tile leaves out.
	wide bool
}

// runsColumns are the run list's columns in order; the row strip's column has no sort.
var runsColumns = []runsColumn{
	{"state", "State", false},
	{"run", "Run", false},
	{"title", "Title", true},
	{"recipe", "Recipe", false},
	{"beam", "Beam", true},
	{"", "Rows", false},
	{"row", "At row", false},
	{runsSortTime, "Time at row", false},
	{"machine", "Machine", true},
}

//go:embed templates/runs.html
var runsFiles embed.FS

var runsTemplate = parsedOnce(runsFiles, "templates/runs.html")

// runsPanel lists the runs of the page's hub.
type runsPanel struct{}

// runsLink is one link of the run list's chips, pickers or column heads.
type runsLink struct {
	Label   string
	URL     string
	Current bool
}

// runListLine is one run as the run list shows it.
type runListLine struct {
	Name  string
	Title string
	State runfsm.State
	// StateLabel is the text that shows the state.
	StateLabel string
	Recipe     string
	Beam       string
	Row        string
	Time       string
	Machine    string
	URL        string
	Selected   bool
	Strip      rowStrip
}

// Smallest implements Panel.
func (runsPanel) Smallest() Size {
	return Size{Width: 6, Height: 2}
}

// Render implements Panel.
// A tile narrower than the grid or lower than three rows leaves out title, beam and machine.
// It also folds the state chips into a picker.
func (runsPanel) Render(w io.Writer, request PanelRequest) error {
	runs, err := request.Hub.runs()
	cause := ""
	if err != nil {
		cause = "the runs of this hub cannot be read: " + err.Error()
	}
	// An entry with no slug holds the sessions of the hub's prime and is no run.
	runs = slices.DeleteFunc(slices.Clone(runs), func(run HubRun) bool { return run.Slug == "" })
	query := request.Query
	state := cmp.Or(query.Get(runsStateParam), runsInFlight)
	recipe, beam := query.Get(runsRecipeParam), query.Get(runsBeamParam)
	sortKey := cmp.Or(query.Get(runsSortParam), runsSortTime)
	compact := request.Size.Width < gridColumns || request.Size.Height < 3

	var chips []runsLink
	chipLabel := state
	for _, chip := range runsChips {
		count := 0
		for _, run := range runs {
			if runStateMatches(chip.value, run.State) {
				count++
			}
		}
		current := chip.value == state
		if current {
			chipLabel = chip.label
		}
		chips = append(chips, runsLink{
			Label: fmt.Sprintf("%s %d", chip.label, count), Current: current,
			URL: filterURL(request, map[string]string{runsStateParam: chip.value}),
		})
	}
	inState := slices.DeleteFunc(slices.Clone(runs), func(run HubRun) bool { return !runStateMatches(state, run.State) })
	listed := slices.DeleteFunc(slices.Clone(inState), func(run HubRun) bool {
		return recipe != "" && run.Recipe != recipe || beam != "" && run.Beam != beam
	})
	sortRuns(listed, sortKey)

	var heads []runsLink
	for _, column := range runsColumns {
		if compact && column.wide {
			continue
		}
		head := runsLink{Label: column.label, Current: column.sort == sortKey}
		if column.sort != "" {
			head.URL = filterURL(request, map[string]string{runsSortParam: column.sort})
		}
		heads = append(heads, head)
	}
	selected := query.Get(runParam)
	opensRuns := opensRunsLayout(request)
	lines := make([]runListLine, 0, len(listed))
	for _, run := range listed {
		line := runListLine{
			Name: run.Name(), Title: run.Title, State: run.State, StateLabel: run.StateLabel(),
			Recipe: run.Recipe, Beam: run.Beam, Row: run.Row,
			Machine: run.Owner, Selected: run.Slug == selected,
			URL:   filterURL(request, map[string]string{runParam: run.Slug}),
			Strip: runStrip(run, reachedRows(run, request.Now)),
		}
		if opensRuns {
			line.URL = runsPageURL(request.Hub.Shortname, runParam, run.Slug)
		}
		if !run.RowSince.IsZero() {
			line.Time = formatSpan(request.Now.Sub(run.RowSince))
		}
		if run.OwnedElsewhere && !run.PushedAt.IsZero() {
			line.Machine += ", pushed " + formatSpan(request.Now.Sub(run.PushedAt)) + " ago"
		}
		lines = append(lines, line)
	}
	markup, err := request.template("runs.html", runsTemplate())
	if err != nil {
		return err
	}
	return markup.Execute(w, struct {
		Compact   bool
		Cause     string
		Chips     []runsLink
		ChipLabel string
		Recipe    string
		Recipes   []runsLink
		Beam      string
		Beams     []runsLink
		Heads     []runsLink
		OpensRuns bool
		Lines     []runListLine
	}{
		Compact:   compact,
		Cause:     cause,
		Chips:     chips,
		ChipLabel: chipLabel,
		Recipe:    cmp.Or(recipe, runsAll),
		Recipes:   pickerLinks(request, runsRecipeParam, recipe, inState, func(run HubRun) string { return run.Recipe }),
		Beam:      cmp.Or(beam, runsAll),
		Beams:     pickerLinks(request, runsBeamParam, beam, inState, func(run HubRun) string { return run.Beam }),
		Heads:     heads,
		OpensRuns: opensRuns,
		Lines:     lines,
	})
}

// runStateMatches reports whether a run in state passes the state filter: in flight, all, or one state.
func runStateMatches(filter string, state runfsm.State) bool {
	switch filter {
	case runsInFlight:
		return slices.Contains(listedInFlight, state)
	case runsAll:
		return true
	default:
		return string(state) == filter
	}
}

// pickerLinks returns the links of a picker on param: all, then each value of runs that is not empty, in order.
func pickerLinks(request PanelRequest, param, current string, runs []HubRun, value func(HubRun) string) []runsLink {
	links := []runsLink{{Label: runsAll, URL: filterURL(request, map[string]string{param: ""}), Current: current == ""}}
	var values []string
	for _, run := range runs {
		if v := value(run); v != "" && !slices.Contains(values, v) {
			values = append(values, v)
		}
	}
	slices.Sort(values)
	for _, v := range values {
		links = append(links, runsLink{Label: v, URL: filterURL(request, map[string]string{param: v}), Current: v == current})
	}
	return links
}

// sortRuns sorts runs by the column of key, ascending.
// Time at row, the default and any key no column has, sorts the longest first, with a run of no known time last.
func sortRuns(runs []HubRun, key string) {
	text := map[string]func(HubRun) string{
		"state":   func(run HubRun) string { return string(run.State) },
		"run":     HubRun.Name,
		"title":   func(run HubRun) string { return run.Title },
		"recipe":  func(run HubRun) string { return run.Recipe },
		"beam":    func(run HubRun) string { return run.Beam },
		"row":     func(run HubRun) string { return run.Row },
		"machine": func(run HubRun) string { return run.Owner },
	}
	if value, found := text[key]; found {
		slices.SortStableFunc(runs, func(a, b HubRun) int { return strings.Compare(value(a), value(b)) })
		return
	}
	slices.SortStableFunc(runs, func(a, b HubRun) int {
		if a.RowSince.IsZero() || b.RowSince.IsZero() {
			return cmp.Compare(boolOrder(a.RowSince.IsZero()), boolOrder(b.RowSince.IsZero()))
		}
		return a.RowSince.Compare(b.RowSince)
	})
}

// boolOrder returns 1 for true and 0 for false, so that false sorts first.
func boolOrder(b bool) int {
	if b {
		return 1
	}
	return 0
}

// runsPageURL returns the URL of the Runs layout of the hub that reads shortname, with the query parameter set.
func runsPageURL(shortname, param, value string) string {
	return layoutPageURL(shortname, runsLayoutSegment) + "?" + url.Values{param: {value}}.Encode()
}

// servedLayouts returns the layouts that serve hub's pages, those of dev's directory in dev mode.
// Layouts that do not read are none.
func servedLayouts(dev *devFiles, hub Hub) viewconfig.Config {
	load := func() (viewconfig.Config, error) { return viewconfig.LoadConfig(hub.ConfigDirs) }
	if dev != nil {
		load = dev.layouts
	}
	cfg, err := load()
	if err != nil {
		return viewconfig.Config{}
	}
	return cfg
}

// hasRunsLayout reports whether the layouts that serve hub's pages hold the Runs layout, which a run's links open.
func hasRunsLayout(dev *devFiles, hub Hub) bool {
	return findLayout(servedLayouts(dev, hub), runsLayoutSegment) >= 0
}

// opensRunsLayout reports whether a line of the run list opens its run on the Runs layout.
// It does on a layout with no panel that shows the selected run, where the hub has a Runs layout.
func opensRunsLayout(request PanelRequest) bool {
	if request.Layout == runsLayoutSegment {
		return false
	}
	cfg := servedLayouts(request.dev, request.Hub)
	current := findLayout(cfg, request.Layout)
	if current < 0 || findLayout(cfg, runsLayoutSegment) < 0 {
		return false
	}
	return !slices.ContainsFunc(cfg.Layouts[current].Tiles, func(tile viewconfig.Tile) bool {
		return slices.Contains([]string{runRowsPanelName, runHaltsPanelName, runRecordsPanelName}, tile.Panel)
	})
}

// selectedRun returns the run of the page's hub that the page's query selects.
// When it returns no run, the line says why.
func selectedRun(request PanelRequest) (HubRun, string) {
	slug := request.Query.Get(runParam)
	if slug == "" {
		return HubRun{}, "Pick a run in the run list."
	}
	runs, err := request.Hub.runs()
	if err != nil {
		return HubRun{}, "the runs of this hub cannot be read: " + err.Error()
	}
	at := slices.IndexFunc(runs, func(run HubRun) bool { return run.Slug == slug })
	if at < 0 {
		return HubRun{}, fmt.Sprintf("This hub has no run %s; pick one in the run list.", slug)
	}
	return runs[at], ""
}

// rowFact is what a run's history says of one row it reached.
type rowFact struct {
	row   string
	start time.Time
	end   time.Time
	// outcome is the outcome of the row's latest call,
	// and the text that shows the run's state for the current row of a run in flight.
	outcome string
	repeats int
	// gateAttempts is the gate's re-prompt count of the row's latest gated call, nil when no call was gated.
	gateAttempts *int
	gateSpans    []shedengine.GateSpan
	halts        []shedengine.HistoryEntry
	current      bool
}

// reachedRows returns a fact for each row run reached, in the order it first reached them.
// A goto's entry is no call of its row, so it reaches no row.
// The current row of a run in flight ends at now and takes the text that shows the run's state as its outcome.
func reachedRows(run HubRun, now time.Time) []rowFact {
	at := map[string]int{}
	var facts []rowFact
	var lastEnd time.Time
	for _, entry := range run.History {
		if entry.Outcome == shedengine.OutcomeGoto {
			continue
		}
		end := cmp.Or(parseStamp(entry.LastAt), parseStamp(entry.At))
		start := cmp.Or(parseStamp(entry.StartedAt), parseStamp(entry.At))
		index, seen := at[entry.Producer]
		if !seen {
			index = len(facts)
			at[entry.Producer] = index
			facts = append(facts, rowFact{row: entry.Producer, start: start})
		}
		fact := &facts[index]
		if fact.start.IsZero() || !start.IsZero() && start.Before(fact.start) {
			fact.start = start
		}
		if end.After(fact.end) {
			fact.end = end
		}
		if end.After(lastEnd) {
			lastEnd = end
		}
		fact.outcome = string(entry.Outcome)
		fact.repeats += entry.Repeats
		if entry.GateAttempts != nil {
			fact.gateAttempts = entry.GateAttempts
		}
		fact.gateSpans = append(fact.gateSpans, entry.GateSpans...)
		if entry.Halt != "" {
			fact.halts = append(fact.halts, entry)
		}
	}
	if run.Row != "" && run.InFlight() {
		index, seen := at[run.Row]
		if !seen {
			index = len(facts)
			facts = append(facts, rowFact{row: run.Row, start: cmp.Or(run.RowSince, lastEnd)})
		}
		facts[index].current, facts[index].end, facts[index].outcome = true, now, run.StateLabel()
	}
	return facts
}

// parseStamp returns the time of an RFC 3339 stamp, zero for an empty or unreadable one.
func parseStamp(stamp string) time.Time {
	at, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return time.Time{}
	}
	return at
}

// took returns how long the row's calls took, from its first start to its last end.
func (f rowFact) took() time.Duration {
	if f.start.IsZero() || f.end.IsZero() {
		return 0
	}
	return f.end.Sub(f.start)
}

// rowStrip is a run's recipe rows as a strip of boxes, drawn as SVG.
type rowStrip struct {
	// Width is the strip's width in its view box's units and in pixels.
	Width int
	Boxes []stripBox
}

// stripBox is one row of a strip: its place, its class and its tooltip.
type stripBox struct {
	X     int
	Class string
	Title string
}

// runStrip returns the strip of run's rows in recipe order, each done, current or not reached.
// The current box takes the run's state as its class.
// A run whose recipe rows are not read shows the rows it reached alone.
func runStrip(run HubRun, facts []rowFact) rowStrip {
	byRow := map[string]rowFact{}
	reached := make([]string, 0, len(facts))
	for _, fact := range facts {
		byRow[fact.row] = fact
		reached = append(reached, fact.row)
	}
	rows := run.Rows
	if len(rows) == 0 {
		rows = reached
	}
	strip := rowStrip{Width: len(rows) * stripPitch}
	for index, row := range rows {
		box := stripBox{X: index * stripPitch, Class: "box", Title: row + " · not reached"}
		if fact, found := byRow[row]; found {
			box.Class = "box done"
			if fact.current {
				box.Class = "box at-" + string(run.State)
			}
			box.Title = fmt.Sprintf("%s · %s · %s", row, fact.outcome, formatSpan(fact.took()))
		}
		strip.Boxes = append(strip.Boxes, box)
	}
	return strip
}
