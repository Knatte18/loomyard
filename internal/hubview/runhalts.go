// runhalts.go implements the panel of the selected run's halts, newest first, each with how it ended.

package hubview

import (
	"cmp"
	"embed"
	"html/template"
	"io"
	"slices"

	"github.com/Knatte18/loomyard/internal/shedengine"
)

const runHaltsPanelName = "run-halts"

//go:embed templates/runhalts.html
var runHaltsFiles embed.FS

var runHaltsTemplate = template.Must(template.ParseFS(runHaltsFiles, "templates/runhalts.html"))

// runHaltsPanel lists the halts of the run the page's query selects.
type runHaltsPanel struct{}

// haltLine is one halt of a run as the panel shows it.
type haltLine struct {
	At      string
	Row     string
	Class   string
	Settler string
	// Ended says how the halt ended; it is empty for an open halt.
	Ended string
	Open  bool
}

// Smallest implements Panel.
func (runHaltsPanel) Smallest() Size {
	return Size{Width: 4, Height: 2}
}

// Render implements Panel.
// The panel has one rendering, whatever its tile.
func (runHaltsPanel) Render(w io.Writer, request PanelRequest) error {
	markup, err := request.template("runhalts.html", runHaltsTemplate)
	if err != nil {
		return err
	}
	run, notice := selectedRun(request)
	return markup.Execute(w, struct {
		Notice string
		Halts  []haltLine
	}{Notice: notice, Halts: runHalts(run)})
}

// runHalts returns every halt of run's history, newest first.
// A halt ends with the first later entry that is no skipped row:
// a goto to a row, a resume, which names who resumed it, or the run going on.
// A halt no such entry follows is open, unless the run is running again, as a resume that has written no entry leaves it.
func runHalts(run HubRun) []haltLine {
	var lines []haltLine
	for index, entry := range run.History {
		if entry.Halt == "" {
			continue
		}
		line := haltLine{Row: entry.Producer, Class: cmp.Or(entry.Class, "no class"), Settler: cmp.Or(entry.Settle, "unknown")}
		if at := parseStamp(entry.At); !at.IsZero() {
			line.At = at.Local().Format(clockFormat)
		}
		later := run.History[index+1:]
		end := slices.IndexFunc(later, func(e shedengine.HistoryEntry) bool { return e.Outcome != shedengine.OutcomeSkipped })
		switch {
		case end >= 0:
			next := later[end]
			by, when := "", ""
			if next.By != "" {
				by = " by " + next.By
			}
			// A call's start is when the run went on; a goto's entry records only when it was made.
			if at := cmp.Or(parseStamp(next.StartedAt), parseStamp(next.At)); !at.IsZero() {
				when = ", " + at.Local().Format(clockFormat)
			}
			switch {
			case next.Outcome == shedengine.OutcomeGoto:
				line.Ended = "goto " + next.Producer + by + when
			case next.By != "":
				line.Ended = "resumed" + by + when
			default:
				line.Ended = "went on" + when
			}
		case run.Running:
			line.Ended = "resumed"
		default:
			line.Open = true
		}
		lines = append(lines, line)
	}
	slices.Reverse(lines)
	return lines
}
