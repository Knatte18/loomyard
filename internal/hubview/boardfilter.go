// boardfilter.go holds the Board panel's filters by state and type: what each shows, and the choices offered.

package hubview

import (
	"net/url"
	"slices"

	"github.com/Knatte18/loomyard/internal/boardengine"
)

const (
	// boardStateParam and boardTypeParam are the page's query parameters of the two filters.
	boardStateParam = "board-state"
	boardTypeParam  = "board-type"
	// boardAllStates is the state filter that shows every entry, done ones included.
	boardAllStates = "all"
)

// boardStateOrder is the order the state filter offers states in; a state it lacks comes after them.
var boardStateOrder = []string{
	boardengine.StatusRunning, stateReady, stateWaiting, boardengine.StatusDraft, stateParked, stateScheduled, boardengine.StatusFailed,
}

// boardFilter is what the page's query asks the table to show.
type boardFilter struct {
	// state is one state or boardAllStates.
	// It is empty for every entry that is not done, and every done action with a failure.
	state string
	// kind is one type, empty for all.
	kind string
}

// boardFilterChoices is one filter above the table.
type boardFilterChoices struct {
	Label   string
	Choices []boardFilterChoice
}

// boardFilterChoice is one value of a filter.
type boardFilterChoice struct {
	Label   string
	Current bool
	Link    panelLink
}

// boardFilterOf returns the filter of the page's query.
func boardFilterOf(query url.Values) boardFilter {
	return boardFilter{state: query.Get(boardStateParam), kind: query.Get(boardTypeParam)}
}

// narrows reports whether the filter picks a type, or one state.
func (f boardFilter) narrows() bool {
	return f.kind != "" || f.state != "" && f.state != boardAllStates
}

// matches reports whether the filter shows e.
func (f boardFilter) matches(e boardengine.ViewEntry) bool {
	if f.kind != "" && !slices.Contains(typesOf(e), f.kind) {
		return false
	}
	switch f.state {
	case "":
		return !isDoneEntry(e) || e.Kind == boardengine.KindAction && e.Failure != ""
	case boardAllStates:
		return true
	}
	return stateOf(e).Word == f.state
}

// shows reports whether the table holds a row for e.
// An entry with an open form or the answer to a write shows whatever the filter.
func (c boardContext) shows(e boardengine.ViewEntry) bool {
	return c.filter.matches(e) || c.form != nil && c.form.Slug == e.Slug || c.answer != nil && c.answer.slug == e.Slug
}

// filterChoices returns the state filter and the type filter.
// The first offers the states that entries hold, the second the types of the entries the chosen state shows.
// A chosen value stays offered when no entry holds it any more.
func (c boardContext) filterChoices(entries []boardengine.ViewEntry) []boardFilterChoices {
	var held, types []string
	byState := boardFilter{state: c.filter.state}
	for _, entry := range entries {
		held = append(held, stateOf(entry).Word)
		if byState.matches(entry) {
			types = append(types, typesOf(entry)...)
		}
	}
	states := presentIn(boardStateOrder, held, c.filter.state)
	states = slices.DeleteFunc(states, func(state string) bool { return state == boardengine.StatusDone || state == boardAllStates })
	return []boardFilterChoices{
		c.choices("State", boardStateParam, c.filter.state, "open", append(states, boardengine.StatusDone, boardAllStates)),
		c.choices("Type", boardTypeParam, c.filter.kind, "all", presentIn(c.view.Types, types, c.filter.kind)),
	}
}

// presentIn returns each value of held once, and chosen when it is not empty.
// Those of order come first, in its order.
func presentIn(order, held []string, chosen string) []string {
	if chosen != "" {
		held = append(held, chosen)
	}
	var present []string
	for _, value := range slices.Concat(order, held) {
		if slices.Contains(held, value) && !slices.Contains(present, value) {
			present = append(present, value)
		}
	}
	return present
}

// choices returns the filter label over the query parameter param, whose value now is current.
// Its first choice, unfiltered, clears the parameter.
func (c boardContext) choices(label, param, current, unfiltered string, values []string) boardFilterChoices {
	filter := boardFilterChoices{Label: label}
	add := func(text, value string) {
		filter.Choices = append(filter.Choices, boardFilterChoice{
			Label: text, Current: value == current, Link: linkPanel(c.request, boardPanelName, map[string]string{param: value}),
		})
	}
	add(unfiltered, "")
	for _, value := range values {
		add(value, value)
	}
	return filter
}
