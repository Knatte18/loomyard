// panel.go defines what every panel implements and is handed, and the registry of panels by name.

package hubview

import (
	"html/template"
	"io"
	"net/url"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
)

// panelRefresh is how often a panel refreshes itself on an open page.
const panelRefresh = 5 * time.Second

// Size is a tile's extent in grid cells.
type Size struct {
	Width  int
	Height int
}

// Panel is one kind of content a layout's tile can show.
type Panel interface {
	// Smallest returns the smallest tile the panel fits.
	Smallest() Size
	// Render writes the panel's markup for one tile to w.
	Render(w io.Writer, request PanelRequest) error
}

// PanelRequest is what a panel renders one tile from.
type PanelRequest struct {
	// Hub is the hub of the page.
	Hub Hub
	// Hubs holds every live hub of the machine.
	Hubs []Hub
	// Layout is the page's layout segment of its URL.
	Layout string
	// Size is the tile's extent.
	Size Size
	// Query is the page's query, which carries the panels' filters and sorts.
	Query url.Values
	// Now is the moment the panel shows ages and progress at.
	Now time.Time
	// Flights returns the latest action of the page hub's item of a key;
	// nil reports none.
	Flights func(key string) (flight, bool)
	// dev is the server's dev directory, nil outside dev mode.
	dev *devFiles
	// board is the answer to the board write the Board panel is drawn after, nil for a plain read.
	board *boardAnswer
	// gateRecords reads the tier-run records of the page's hub.
	gateRecords *gateslot.RunRecordReader
}

// template returns the template a panel renders name with:
// embedded, or in dev mode the dev directory's file of that name parsed anew.
func (r PanelRequest) template(name string, embedded *template.Template) (*template.Template, error) {
	return r.dev.parse(name, embedded)
}

// panels returns every panel by the name a layout's tile refers to it with.
func panels() map[string]Panel {
	return map[string]Panel{
		hubsPanelName:       hubsPanel{},
		gateRunsPanelName:   gateRunsPanel{},
		inboxPanelName:      inboxPanel{},
		farmPanelName:       farmPanel{},
		runsPanelName:       runsPanel{},
		runRowsPanelName:    runRowsPanel{},
		runHaltsPanelName:   runHaltsPanel{},
		runRecordsPanelName: runRecordsPanel{},
		boardPanelName:      boardPanel{},
		profilesPanelName:   profilesPanel{},
		settingsPanelName:   settingsPanel{},
	}
}

// removedPanels names the panels the view once had, which a hub's own layouts may still name.
var removedPanels = []string{"cost-daily", "cost-live", "cost-landed", "cost-run"}
