// hubspanel.go implements the panel that lists every live hub of the machine as one table, a row per hub.
// It also counts a hub's runs and inbox items, which the header of the hub's own pages shows too.

package hubview

import (
	"embed"
	"io"
	"slices"

	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

const (
	hubsPanelName = "hubs"
	// hubsFilterParam is the page's query parameter that holds the panel's filter;
	// a page without it lists all hubs.
	hubsFilterParam = "hubs"
	// hubsFilterUnreadable lists only the hubs that cannot be read.
	hubsFilterUnreadable = "unreadable"
	// nowLayoutSegment is the URL segment of the shipped Now layout.
	nowLayoutSegment = "now"
)

// countedStates lists the run states a hub's counts tell apart, in the order they show.
var countedStates = []runfsm.State{
	runfsm.Halted, runfsm.Running, runfsm.Landing, runfsm.Paused, runfsm.Parked, runfsm.Starting, runfsm.Cancelling,
	runfsm.Queued, runfsm.Landed, runfsm.Cancelled,
}

//go:embed templates/hubs.html
var hubsFiles embed.FS

var hubsTemplate = parsedOnce(hubsFiles, "templates/hubs.html")

// hubsPanel lists every live hub, whatever hub the page belongs to.
type hubsPanel struct{}

// hubsFilterLink is one link that renders the page again under a filter.
type hubsFilterLink struct {
	Label string
	URL   string
}

// hubBlock is what a page shows of one hub's runs.
type hubBlock struct {
	Hub    Hub
	Counts []stateCount
	// InFlight is the count of the hub's runs in flight, and Halted that of the halted ones among them.
	InFlight int
	Halted   int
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

// hubLine is one row of the panel's table.
type hubLine struct {
	hubBlock
	// URL is the hub's page, empty for a hub that cannot be read.
	URL string
	// Level is the autonomy level of the hub's prime, empty when it is not read.
	Level stopclass.Level
}

// Smallest implements Panel.
func (hubsPanel) Smallest() Size {
	return Size{Width: 4, Height: 2}
}

// Render implements Panel.
func (hubsPanel) Render(w io.Writer, request PanelRequest) error {
	listed := request.Hubs
	if request.Query.Get(hubsFilterParam) == hubsFilterUnreadable {
		listed = slices.DeleteFunc(slices.Clone(listed), func(hub Hub) bool { return hub.Cause == "" })
	}
	lines := make([]hubLine, 0, len(listed))
	for _, hub := range listed {
		line := hubLine{hubBlock: readHubBlock(hub)}
		if hub.Cause == "" {
			line.URL = hubURL(hub.Shortname)
		}
		if hub.ReadAutonomy != nil {
			line.Level = hub.ReadAutonomy()
		}
		lines = append(lines, line)
	}
	markup, err := request.template("hubs.html", hubsTemplate())
	if err != nil {
		return err
	}
	return markup.Execute(w, struct {
		Filters []hubsFilterLink
		Hubs    []hubLine
	}{
		Filters: []hubsFilterLink{
			{Label: "All hubs", URL: filterURL(request, map[string]string{hubsFilterParam: ""})},
			{Label: "Unreadable hubs", URL: filterURL(request, map[string]string{hubsFilterParam: hubsFilterUnreadable})},
		},
		Hubs: lines,
	})
}

// readHubBlock returns the counts of hub's runs, by state and in flight, and of its inbox.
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
			block.InFlight++
		}
	}
	block.Halted = byState[runfsm.Halted]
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
