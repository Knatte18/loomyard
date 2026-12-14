// panel.go defines what every panel implements and is handed, and the registry of panels by name.

package hubview

import (
	"io"
	"net/url"
	"time"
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
}

// panels returns every panel by the name a layout's tile refers to it with.
func panels() map[string]Panel {
	return map[string]Panel{
		hubsPanelName:     hubsPanel{},
		gateRunsPanelName: gateRunsPanel{},
		inboxPanelName:    inboxPanel{},
	}
}
