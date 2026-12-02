// snapshot.go declares what a query of KWin reports, what an apply is told and what it reports back.

package kwinplace

import (
	"cmp"
	"slices"
	"strings"
)

// konsoleResourceClass is the resource class KWin reports for a Konsole window on Wayland, Konsole's app_id.
const konsoleResourceClass = "org.kde.konsole"

// Rect is a rectangle in KWin's logical pixels.
type Rect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Desktop is one virtual desktop, Order being its position among them from 0.
type Desktop struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Order int    `json:"order"`
}

// NewDesktop is a virtual desktop KWin is told to create: its position among the desktops from 0, and its name.
// An empty name leaves the name to the script that creates it.
type NewDesktop struct {
	Position int    `json:"position"`
	Name     string `json:"name"`
}

// Output is one screen KWin drives.
type Output struct {
	Name     string `json:"name"`
	Geometry Rect   `json:"geometry"`
}

// Tile is one leaf zone of a desktop's tiling grid, with the internal ids of the windows it holds.
type Tile struct {
	AbsoluteGeometry Rect     `json:"absoluteGeometry"`
	Padding          float64  `json:"padding"`
	Windows          []string `json:"windows"`
}

// Window is one normal window KWin manages.
// Desktops holds the ids of the desktops it is on, and Stacking its index in the stacking order, bottom first.
type Window struct {
	InternalID    string   `json:"internalId"`
	PID           int      `json:"pid"`
	ResourceClass string   `json:"resourceClass"`
	Caption       string   `json:"caption"`
	Desktops      []string `json:"desktops"`
	Output        string   `json:"output"`
	Minimized     bool     `json:"minimized"`
	Stacking      int      `json:"stacking"`
	Frame         Rect     `json:"frameGeometry"`
}

// Matches reports whether the window is the Konsole window of process pid whose caption holds title.
func (w Window) Matches(pid int, title string) bool {
	return w.PID == pid && w.ResourceClass == konsoleResourceClass && strings.Contains(w.Caption, title)
}

// Snapshot is KWin's state as one query saw it.
// Tiles maps a desktop id to the leaf zones of that desktop's grid on the tiling output, in reading order.
type Snapshot struct {
	CurrentDesktop   string            `json:"currentDesktop"`
	Desktops         []Desktop         `json:"desktops"`
	Outputs          []Output          `json:"outputs"`
	PerDesktopTiling bool              `json:"perDesktopTiling"`
	Windows          []Window          `json:"windows"`
	Tiles            map[string][]Tile `json:"tiles"`
}

// orderedDesktops returns the snapshot's desktops in position order.
func (s Snapshot) orderedDesktops() []Desktop {
	return slices.SortedFunc(slices.Values(s.Desktops), func(a, b Desktop) int { return cmp.Compare(a.Order, b.Order) })
}

func (s Snapshot) hasDesktop(id string) bool {
	return slices.ContainsFunc(s.Desktops, func(d Desktop) bool { return d.ID == id })
}

// desktopLabel returns the name of the snapshot's desktop of id desktop, for a log, else the id itself.
func (s Snapshot) desktopLabel(desktop string) string {
	if i := slices.IndexFunc(s.Desktops, func(d Desktop) bool { return d.ID == desktop }); i >= 0 && s.Desktops[i].Name != "" {
		return s.Desktops[i].Name
	}
	return desktop
}

// homeOf returns the id of the snapshot's desktop that the entry's home is, "" when none is.
func (s Snapshot) homeOf(entry Entry) string {
	return homeIn(s.Desktops, entry)
}

// wantsNewHome reports whether the entry's home is no desktop of the snapshot but stood past its last one.
// Creating desktops up to that position then brings it back.
func (s Snapshot) wantsNewHome(entry Entry) bool {
	return entry.Home != "" && s.homeOf(entry) == "" && entry.HomeNumber > len(s.Desktops)
}

func zoneHolding(tiles []Tile, windowID string) (int, bool) {
	for i, tile := range tiles {
		if slices.Contains(tile.Windows, windowID) {
			return i, true
		}
	}
	return 0, false
}

// ApplyOrder tells an apply what to build: a Rows by Cols grid on the target Desktop of TilingOutput.
// Zones names the window of each zone in reading order, "" for an empty one.
// Moved names the windows to move onto that desktop alone and onto that output.
type ApplyOrder struct {
	TilingOutput string   `json:"tilingOutput"`
	Desktop      string   `json:"desktop"`
	Rows         int      `json:"rows"`
	Cols         int      `json:"cols"`
	Zones        []string `json:"zones"`
	Moved        []string `json:"moved"`
}

// AppliedWindow is one window as an apply reports it after building the grid.
// Zone is the index of the target desktop's zone that holds it, -1 for none.
// Tiled reports whether any tile of any desktop holds it.
// Frame may lag the window's place when read right after the apply.
type AppliedWindow struct {
	InternalID string   `json:"internalId"`
	Desktops   []string `json:"desktops"`
	Zone       int      `json:"zone"`
	Tiled      bool     `json:"tiled"`
	Frame      Rect     `json:"frameGeometry"`
}

// ApplyReport is what an apply reports: the target desktop's usable area, its zones and the windows.
type ApplyReport struct {
	Area    Rect
	Tiles   []Tile
	Windows []AppliedWindow
}
