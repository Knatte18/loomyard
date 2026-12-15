// hubspanel.go implements the panel that lists every live hub of the machine with its runs and inbox count.

package hubview

import (
	"embed"
	"html/template"
	"io"
	"slices"

	"github.com/Knatte18/loomyard/internal/runfsm"
)

const (
	hubsPanelName = "hubs"
	// hubsFilterParam is the page's query parameter that holds the panel's filter; a page without it lists all hubs.
	hubsFilterParam = "hubs"
	// hubsFilterUnreadable lists only the hubs that cannot be read.
	hubsFilterUnreadable = "unreadable"
	// nowLayoutSegment is the URL segment of the shipped Now layout, which a hub's inbox count links to.
	nowLayoutSegment = "now"
)

// countedStates lists the run states the panel counts, in the order it shows them.
var countedStates = []runfsm.State{
	runfsm.Halted, runfsm.Running, runfsm.Landing, runfsm.Paused, runfsm.Parked, runfsm.Starting, runfsm.Cancelling,
	runfsm.Queued, runfsm.Landed, runfsm.Cancelled,
}

//go:embed templates/hubs.html
var hubsFiles embed.FS

var hubsTemplate = template.Must(template.ParseFS(hubsFiles, "templates/hubs.html"))

// hubsPanel lists every live hub, whatever hub the page belongs to.
type hubsPanel struct{}

// hubsFilterLink is one link that renders the page again under a filter.
type hubsFilterLink struct {
	Label string
	URL   string
}

// hubBlock is one hub as the panel shows it.
type hubBlock struct {
	Hub    Hub
	Counts []stateCount
	Lines  []runLine
	// Inbox is the count of the hub's inbox items the operator settles, and InboxURL the hub's Now layout.
	Inbox    int
	InboxURL string
	// RunsCause is why the hub's runs cannot be read, empty when they read.
	RunsCause string
}

// stateCount is the number of a hub's runs in one state.
type stateCount struct {
	State runfsm.State
	Count int
	// URL is the run list of the hub's Runs layout, filtered to the state, and empty where the count is no link.
	URL string
}

// runLine is one run in flight as the panel shows it.
type runLine struct {
	Name   string
	Title  string
	Row    string
	State  runfsm.State
	Halted bool
}

// Smallest implements Panel.
func (hubsPanel) Smallest() Size {
	return Size{Width: 4, Height: 2}
}

// Render implements Panel.
// A tile of two rows keeps one line per hub with its counts and drops the run lines.
func (hubsPanel) Render(w io.Writer, request PanelRequest) error {
	listed := request.Hubs
	if request.Query.Get(hubsFilterParam) == hubsFilterUnreadable {
		listed = slices.DeleteFunc(slices.Clone(listed), func(hub Hub) bool { return hub.Cause == "" })
	}
	blocks := make([]hubBlock, 0, len(listed))
	for _, hub := range listed {
		blocks = append(blocks, readHubBlock(hub))
	}
	markup, err := request.template("hubs.html", hubsTemplate)
	if err != nil {
		return err
	}
	return markup.Execute(w, struct {
		Filters  []hubsFilterLink
		Hubs     []hubBlock
		RunLines bool
	}{
		Filters: []hubsFilterLink{
			{Label: "All hubs", URL: filterURL(request, map[string]string{hubsFilterParam: ""})},
			{Label: "Unreadable hubs", URL: filterURL(request, map[string]string{hubsFilterParam: hubsFilterUnreadable})},
		},
		Hubs:     blocks,
		RunLines: request.Size.Height > 2,
	})
}

// readHubBlock reads the runs of hub and counts them by state, lists those in flight and counts its inbox.
func readHubBlock(hub Hub) hubBlock {
	block := hubBlock{Hub: hub}
	if hub.Cause != "" || hub.Shortname == "" {
		return block
	}
	runs, err := hub.runs()
	if err != nil {
		block.RunsCause = "its runs cannot be read: " + err.Error()
		return block
	}
	byState := map[runfsm.State]int{}
	for _, run := range runs {
		byState[run.State]++
		if run.InFlight() {
			block.Lines = append(block.Lines, runLine{
				Name: run.Name(), Title: run.Title, Row: run.Row, State: run.State, Halted: run.State == runfsm.Halted,
			})
		}
	}
	for _, state := range countedStates {
		if byState[state] > 0 {
			block.Counts = append(block.Counts, stateCount{
				State: state, Count: byState[state], URL: runsPageURL(hub.Shortname, runsStateParam, string(state)),
			})
		}
	}
	block.Inbox = OperatorCount(InboxItems(runs))
	block.InboxURL = layoutPageURL(hub.Shortname, nowLayoutSegment)
	return block
}
