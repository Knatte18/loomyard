// boardrow.go builds the Board panel's row of one entry: its columns, its state in one word and its detail.

package hubview

import (
	"html/template"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/boardengine"
)

// The states of an entry that no status names.
// Every other state is the word of the entry's status.
const (
	stateReady   = "ready"
	stateWaiting = "waiting"
	stateParked  = "parked"
	// stateScheduled is the state of a chore that is not parked.
	stateScheduled = "scheduled"
)

// boardRow is one entry of the table, with its detail when it is expanded.
type boardRow struct {
	// Expand opens or closes the entry's detail.
	Expand panelLink
	Handle string
	Type   string
	Title  string
	State  boardState
	// Waits lists what the entry waits on.
	Waits  string
	Recipe string
	// Revised is how long ago the entry was revised, and RevisedAt when.
	Revised, RevisedAt string
	// Written marks the entry a write just changed.
	Written bool
	// Actions is nil where the panel draws no write control.
	Actions *boardActions
	// Form is the form open on the entry, and Hold the refusal of a button of its row.
	Form   *boardForm
	Hold   string
	Detail *boardDetail
}

// boardState is where an entry stands.
type boardState struct {
	// Word is the state the filter and the colour go by.
	Word string
	// Text is what the row shows of it: the word, or when a chore files next.
	Text string
	// Row is the recipe row a run stands at, and URL the page of that run, empty where there is none.
	Row, URL string
	// Tip explains the state on hover.
	Tip string
}

// Parked reports whether the state is that of a parked entry.
func (s boardState) Parked() bool { return s.Word == stateParked }

// boardDetail is what an expanded entry shows under its row.
type boardDetail struct {
	Brief string
	Facts []string
	// Queue is the entry's place in its release queue, 0 for none, and Moves the buttons that change it.
	Queue int
	Moves []boardAction
	Files []boardFile
	Body  template.HTML
}

// boardFile is a link to one file of the board.
type boardFile struct{ Name, URL string }

// boardFact is one named value of a detail.
type boardFact struct{ key, value string }

// factLines returns one line for each fact that has a value.
func factLines(facts []boardFact) []string {
	var lines []string
	for _, fact := range facts {
		if fact.value != "" {
			lines = append(lines, fact.key+": "+fact.value)
		}
	}
	return lines
}

// isDoneEntry reports whether e is done.
func isDoneEntry(e boardengine.ViewEntry) bool {
	return e.Section == doneSection || e.Status == boardengine.StatusDone
}

// parkText returns the reason of e's park, led by the project it is parked under when the park is not its own.
func parkText(e boardengine.ViewEntry) string {
	if e.ParkedBy != "" {
		return "under " + e.ParkedBy + ": " + e.Parked
	}
	return e.Parked
}

// stateOf returns the state of e with no link to its run.
func stateOf(e boardengine.ViewEntry) boardState {
	state := boardState{Word: stateReady}
	runState, held := boardengine.RunStatusState(&e.Status)
	switch {
	case isDoneEntry(e):
		state.Word, state.Tip = boardengine.StatusDone, e.Settled
	case held:
		row, _ := boardengine.RunStatusProducer(&e.Status)
		state.Word, state.Row, state.Tip = runState, row, e.At
	case e.Parked != "" && e.Status != boardengine.StatusRunning:
		state.Word, state.Tip = stateParked, parkText(e)
	case e.Status != "":
		state.Word, state.Tip = e.Status, e.Settled
	case e.NextFiling != "":
		return boardState{Word: stateScheduled, Text: e.NextFiling, Tip: e.Recurrence}
	case len(e.WaitsOn) > 0:
		state.Word = stateWaiting
	}
	state.Text = state.Word
	return state
}

// typesOf returns the types e is filtered under: its type labels, or its kind alone when it carries none.
func typesOf(e boardengine.ViewEntry) []string {
	if len(e.Types) > 0 {
		return e.Types
	}
	return []string{e.Kind}
}

// typeOf returns the type e is listed under: the first of its types.
func typeOf(e boardengine.ViewEntry) string {
	return typesOf(e)[0]
}

// row returns the row of e.
func (c boardContext) row(e boardengine.ViewEntry) (boardRow, error) {
	row := boardRow{
		Expand: c.toggleLink(boardOpenParam, e.Slug), Handle: e.Handle, Type: typeOf(e), Title: e.Title, State: stateOf(e),
		Waits: strings.Join(e.WaitsOn, ", "), Recipe: e.Recipe,
		Revised: boardengine.FormatAge(parseStamp(e.Revised), c.request.Now), RevisedAt: e.Revised,
		Actions: c.rowActions(e),
	}
	if e.Recipe != "" && e.Profile != "" {
		row.Recipe += " (" + e.Profile + ")"
	}
	if row.State.Row != "" && c.hasRuns {
		row.State.URL = runsPageURL(c.request.Hub.Shortname, runParam, e.Slug)
	}
	if a := c.answer; a != nil && a.slug == e.Slug {
		row.Written = a.landed
		if a.formName == "" {
			row.Hold = a.refusal
		}
	}
	if c.form != nil && c.form.Slug == e.Slug {
		row.Form = c.form
	}
	if slices.Contains(c.open, e.Slug) {
		detail, err := c.detail(e)
		if err != nil {
			return boardRow{}, err
		}
		row.Detail = &detail
	}
	return row, nil
}

// detail returns what an expanded entry shows: its brief, facts, queue place, file links and body.
func (c boardContext) detail(e boardengine.ViewEntry) (boardDetail, error) {
	status := e.Status
	if e.Kind == boardengine.KindAction {
		status = boardengine.ActionStatusText(&status)
	}
	detail := boardDetail{Brief: e.Brief, Queue: e.Queue, Facts: factLines([]boardFact{
		{"slug", e.Slug}, {"labels", strings.Join(slices.Concat(e.Types, e.Areas), ", ")}, {"priority", e.Priority},
		{"status", status}, {"at", e.At}, {"parked", parkText(e)},
		{"script", e.Script}, {"last run", e.Settled}, {"waited on by", strings.Join(e.WaitedOnBy, ", ")},
		{"recipe", e.Recipe}, {"profile", e.Profile}, {"files", e.Recurrence}, {"chore", e.Chore},
		{"owner", e.Owner}, {"account", e.Account},
		{"waits on", strings.Join(e.WaitsOn, ", ")}, {"depends on", strings.Join(e.DependsOn, ", ")}, {"beam", e.ParentBeam},
		{"age", boardengine.FormatAge(parseStamp(e.Created), c.request.Now)}, {"created", e.Created}, {"revised", e.Revised},
	})}
	if c.writes && queueable(e) {
		detail.Moves = c.queueButtons(e)
	}
	for _, name := range []string{e.DesignFile, e.DecisionFile} {
		if name != "" {
			detail.Files = append(detail.Files, boardFile{Name: name, URL: boardFileURL(c.request.Hub.Shortname, name)})
		}
	}
	if e.Body != "" {
		body, err := renderMarkdown([]byte(e.Body))
		if err != nil {
			return boardDetail{}, err
		}
		detail.Body = body
	}
	return detail, nil
}
