// types.go defines render's closed display vocabulary: the Anchor kinds a strand may declare and its Display settings.
// It also holds the decode remap of the retired anchor spellings.

// Package render owns the closed display vocabulary a spawner names when it places a strand.
// It is a pure leaf: it does no I/O and depends on no other part of reed.
//
// The vocabulary is own-window, overview and hidden.
// The package also offers the one check a display passes before reed stores it.
package render

import (
	"encoding/json"
	"fmt"
)

// Anchor is the closed set of placement strategies a strand's Display may declare.
// Render recognizes exactly these three values.
type Anchor string

const (
	// AnchorOwnWindow gives a strand a tmux window of its own, or its group's shared window, apart from the shell window.
	AnchorOwnWindow Anchor = "own-window"
	// AnchorOverview gives a strand a window of its own among the session's first windows, in ascending Display.Order.
	AnchorOverview Anchor = "overview"
	// AnchorHidden places a strand in no window.
	// A hidden strand never owns a pane.
	AnchorHidden Anchor = "hidden"
)

// UnmarshalJSON decodes a JSON string into the anchor.
// It reads the retired spellings "below-parent" and "top" as AnchorOwnWindow,
// so a strand an older binary recorded loads as the window it now gets.
// Every other string is kept as written.
func (a *Anchor) UnmarshalJSON(data []byte) error {
	var spelling string
	if err := json.Unmarshal(data, &spelling); err != nil {
		return fmt.Errorf("anchor: %w", err)
	}
	switch spelling {
	case "below-parent", "top":
		*a = AnchorOwnWindow
	default:
		*a = Anchor(spelling)
	}
	return nil
}

// Display carries the per-strand settings render validates.
// Its JSON tags are load-bearing: Display is persisted verbatim inside the reed.json strand record,
// so these lowerCamel keys are the on-disk contract that callers read and write.
type Display struct {
	// Anchor selects which placement strategy governs this strand.
	Anchor Anchor `json:"anchor"`
	// Focus marks this strand as the one that should receive tmux input focus.
	Focus bool `json:"focus"`
	// KeepViewer marks an own-window strand whose new window never takes the viewer from another agent's window.
	// It still takes a viewer who stands on the paused window, or on the shell window having typed nothing there.
	// An unset one may let the viewer follow the run onto the new window.
	// Focus wins when both are set.
	KeepViewer bool `json:"keepViewer,omitempty"`
	// Window names the window group the spawner puts the strand in; empty for a strand that wants a window to itself.
	// It is read only for an own-window strand.
	// Reed decides from it and WindowSize whether the group shares one window.
	Window string `json:"window,omitempty"`
	// WindowSize is the number of strands the spawner puts in the Window group; 0 reads as 1.
	// It is read only for an own-window strand.
	WindowSize int `json:"windowSize,omitempty"`
	// Title names the overview window; empty names it overview.
	// It is read only for an overview strand.
	Title string `json:"title,omitempty"`
	// Order is the overview strand's place among the session's overview windows, lowest first.
	// It is read only for an overview strand, and its zero value is the first place.
	Order int `json:"order,omitempty"`
}
