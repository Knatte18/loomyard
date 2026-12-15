// runrows.go implements the panel of the selected run's rows:
// its row strip, one line per row it reached on a shared time axis, and the actions of its title bar.

package hubview

import (
	"cmp"
	"embed"
	"fmt"
	"html/template"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

const (
	runRowsPanelName = "run-rows"
	// runRowsShown is how many of the latest rows the smallest tile shows, folding the earlier ones.
	runRowsShown = 4
	// axisWidth is the width of a row's time axis in its view box's units.
	axisWidth = 1000
	// clockFormat is how a run panel shows a moment.
	clockFormat = "01-02 15:04"
)

// rowsUnreadRefusal refuses an action on a run whose task worktree stands here and whose recipe rows do not read.
// It is formatted with the run's slug.
const rowsUnreadRefusal = "the recipe rows of %s do not read on this machine; " +
	"way forward: see the view server's log for the cause"

//go:embed templates/runrows.html templates/runs.html templates/inbox.html
var runRowsFiles embed.FS

// runRowsTemplate executes runrows.html, which draws the strip of runs.html and the status line of inbox.html.
var runRowsTemplate = template.Must(template.ParseFS(runRowsFiles,
	"templates/runrows.html", "templates/runs.html", "templates/inbox.html"))

// runRowsPanel shows the rows of the run the page's query selects.
type runRowsPanel struct{}

// runRowsPage is what the panel's template renders.
type runRowsPage struct {
	// Notice is why no run shows, empty when one does.
	Notice  string
	Compact bool
	Name    string
	Title   string
	// Meta names the run's recipe, beam and start.
	Meta     string
	InFlight bool
	Actions  runActionsView
	Strip    rowStrip
	// AxisFrom is when the time axis starts, the run's first start.
	AxisFrom string
	// Earlier are the rows the smallest tile folds, and Lines the rows it shows.
	Earlier    []rowLine
	Lines      []rowLine
	NotReached string
}

// rowLine is one row a run reached, as the panel shows it.
type rowLine struct {
	Row     string
	Started string
	Took    string
	Outcome string
	Repeats int
	// Gate is the gate's re-prompt count of the row's latest gated call, empty for a row with no gate.
	Gate string
	// Round is the review round the row reached, empty for a row that writes no review.
	Round string
	// Halted marks the current row of a halted run.
	Halted bool
	// Bar is the row on the time axis; its zero value draws none.
	Bar rowBar
}

// rowBar is a row's span on the run's time axis, with its gate spans and halt ticks, drawn as SVG.
type rowBar struct {
	X     int
	Width int
	Title string
	Marks []barMark
}

// barMark is one gate span or halt tick inside a row's bar.
type barMark struct {
	X     int
	Width int
	Class string
	Title string
}

// runActionsView is what the actions of a run's title bar are drawn from.
type runActionsView struct {
	Slug      string
	ActionURL string
	Rows      []string
	// Refusal disables every action, with itself as the tooltip, for a run another machine owns.
	Refusal string
	// RowsRefusal disables the actions that run in the task worktree.
	RowsRefusal string
	// PauseRefusal, ResumeRefusal, GotoRefusal and DecisionRefusal each disable their own action.
	PauseRefusal    string
	ResumeRefusal   string
	GotoRefusal     string
	DecisionRefusal string
	// Status is the run's latest action, the zero actionStatus when it shows none.
	Status actionStatus
}

// Smallest implements Panel.
func (runRowsPanel) Smallest() Size {
	return Size{Width: 6, Height: 3}
}

// Render implements Panel.
// A tile smaller than 8×4 draws no time axis, folds the earlier rows and folds the actions into a menu.
func (runRowsPanel) Render(w io.Writer, request PanelRequest) error {
	markup, err := request.template("runrows.html", runRowsTemplate)
	if err != nil {
		return err
	}
	run, notice := selectedRun(request)
	if notice != "" {
		return markup.Execute(w, runRowsPage{Notice: notice})
	}
	compact := request.Size.Width < 8 || request.Size.Height < 4
	facts := reachedRows(run, request.Now)
	page := runRowsPage{
		Compact: compact, Name: run.Name(), Title: run.Title, InFlight: run.InFlight(),
		Actions: runActions(request, run), Strip: runStrip(run, facts),
	}
	lines, axisStart := rowLines(run, facts, rowRounds(request.Hub, run), request.Now)
	meta := []string{run.Recipe}
	if run.Beam != "" {
		meta = append(meta, "beam "+run.Beam)
	}
	if !axisStart.IsZero() {
		page.AxisFrom = axisStart.Local().Format(clockFormat)
		meta = append(meta, "started "+page.AxisFrom)
	}
	page.Meta = strings.Join(slices.DeleteFunc(meta, func(part string) bool { return part == "" }), " · ")
	if compact {
		for index := range lines {
			lines[index].Bar = rowBar{}
		}
		if len(lines) > runRowsShown {
			page.Earlier, lines = lines[:len(lines)-runRowsShown], lines[len(lines)-runRowsShown:]
		}
	}
	page.Lines = lines
	var missing []string
	for _, row := range run.Rows {
		if !slices.ContainsFunc(facts, func(fact rowFact) bool { return fact.row == row }) {
			missing = append(missing, row)
		}
	}
	page.NotReached = strings.Join(missing, ", ")
	return markup.Execute(w, page)
}

// rowLines returns one line for each fact, placed on a time axis from the run's first start to now.
// It also returns when the axis starts, zero when no row's start is known.
func rowLines(run HubRun, facts []rowFact, rounds map[string]int, now time.Time) ([]rowLine, time.Time) {
	var axisStart time.Time
	for _, fact := range facts {
		if !fact.start.IsZero() && (axisStart.IsZero() || fact.start.Before(axisStart)) {
			axisStart = fact.start
		}
	}
	span := max(now.Sub(axisStart), time.Second)
	place := func(at time.Time) int {
		return min(max(int(float64(at.Sub(axisStart))/float64(span)*axisWidth), 0), axisWidth)
	}
	lines := make([]rowLine, 0, len(facts))
	for _, fact := range facts {
		line := rowLine{
			Row: fact.row, Took: formatSpan(fact.took()), Outcome: fact.outcome, Repeats: fact.repeats,
			Halted: fact.current && run.State == runfsm.Halted,
		}
		if !fact.start.IsZero() {
			line.Started = fact.start.Local().Format(clockFormat)
		}
		if halts := len(fact.halts); halts > 0 {
			line.Outcome += fmt.Sprintf(" · %d halts", halts)
		}
		if fact.gateAttempts != nil {
			line.Gate = strconv.Itoa(*fact.gateAttempts)
		}
		if round := rounds[fact.row]; round > 0 {
			line.Round = strconv.Itoa(round)
		}
		x := place(fact.start)
		line.Bar = rowBar{
			X: x, Width: max(place(fact.end)-x, 2),
			Title: fmt.Sprintf("%s · %s · %s", fact.row, line.Started, line.Took),
		}
		for _, gate := range fact.gateSpans {
			start, end := parseStamp(gate.Start), parseStamp(gate.End)
			if gate.Kind != shedengine.GateSpanKindGate || start.IsZero() || end.IsZero() {
				continue
			}
			gateX := place(start)
			line.Bar.Marks = append(line.Bar.Marks, barMark{
				X: gateX, Width: max(place(end)-gateX, 1), Class: "gate",
				Title: fmt.Sprintf("gate %s · %s", gate.Gate, formatSpan(end.Sub(start))),
			})
		}
		for _, halt := range fact.halts {
			at := parseStamp(halt.At)
			if at.IsZero() {
				continue
			}
			line.Bar.Marks = append(line.Bar.Marks, barMark{
				X: place(at), Width: 3, Class: "halt",
				Title: fmt.Sprintf("halt %s · %s", at.Local().Format(clockFormat), cmp.Or(halt.Class, "no class")),
			})
		}
		lines = append(lines, line)
	}
	return lines, axisStart
}

// rowRounds returns the review round each row of run reached, read from the review findings the run wrote.
// A run another machine owns, or whose records do not read, gives none.
func rowRounds(hub Hub, run HubRun) map[string]int {
	rounds := map[string]int{}
	if run.OwnedElsewhere {
		return rounds
	}
	records, err := hub.records(run.Slug)
	if err != nil {
		return rounds
	}
	for _, record := range records {
		if record.Path != "" && record.Round > rounds[record.Row] {
			rounds[record.Row] = record.Round
		}
	}
	return rounds
}

// runActions returns what the actions of run's title bar are drawn from.
// A refusal of the run's latest action shows until the run reaches another row.
func runActions(request PanelRequest, run HubRun) runActionsView {
	view := runActionsView{
		Slug: run.Slug, ActionURL: hubURL(request.Hub.Shortname) + "/a", Rows: run.Rows,
		PauseRefusal: run.PauseRefusal, ResumeRefusal: run.ResumeRefusal,
		GotoRefusal: run.GotoRefusal, DecisionRefusal: run.DecisionRefusal,
	}
	if run.OwnedElsewhere {
		view.Refusal = InboxItem{Owner: run.Owner, AdoptSubject: run.AdoptSubject}.ownerRefusal()
	}
	switch {
	case !run.WorktreeHere:
		view.RowsRefusal = fmt.Sprintf(worktreeAbsentRefusal, run.Slug)
	case len(run.Rows) == 0:
		view.RowsRefusal = fmt.Sprintf(rowsUnreadRefusal, run.Slug)
	}
	if request.Flights != nil {
		key := runActionKey(run.Slug)
		if latest, found := request.Flights(key); found && (!latest.done || latest.refusal != "" && !latest.finished.Before(run.RowSince)) {
			view.Status = statusOf(latest, request.Now, request.Hub.Shortname, key)
		}
	}
	return view
}
