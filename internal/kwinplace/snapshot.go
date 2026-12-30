// snapshot.go declares what a query of KWin reports, and the order and the report of a change to its windows.

package kwinplace

import (
	"cmp"
	"maps"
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

// Output is one screen KWin drives.
type Output struct {
	Name     string `json:"name"`
	Geometry Rect   `json:"geometry"`
}

// Tile is one tile of a desktop's tiling, with the internal ids of the windows it holds.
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
// Tiles maps a desktop id to the tiles of that desktop's tiling on the tiling output, in reading order:
// the leaves of its root tile, or the root tile alone when it is not split.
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

// zoneHolding returns the index of the first tile in tiles that holds windowID,
// and reports whether a tile holds it.
func zoneHolding(tiles []Tile, windowID string) (int, bool) {
	for i, tile := range tiles {
		if slices.Contains(tile.Windows, windowID) {
			return i, true
		}
	}
	return 0, false
}

// freeTiles returns the indexes, in reading order, of the tiles of desktop that no window takes up.
// A window takes up a tile when the snapshot shows it open and not minimized,
// and the tile holds it.
// A window that no tile holds takes up each tile of desktop its frame overlaps more than half of.
// It does so only while it is on desktop and on tilingOutput.
// A window for which KWin lists no desktop is on every desktop.
// taken names tile indexes already promised to other windows, which are left out too.
// moving names windows about to go into a tile, which cover no tile.
func (s Snapshot) freeTiles(desktop, tilingOutput string, taken map[int]bool, moving map[string]bool) []int {
	held := map[string]bool{}
	for _, tiles := range s.Tiles {
		for _, tile := range tiles {
			for _, id := range tile.Windows {
				held[id] = true
			}
		}
	}
	open := map[string]bool{}
	var covering []Rect
	for _, window := range s.Windows {
		if window.Minimized {
			continue
		}
		open[window.InternalID] = true
		onDesktop := len(window.Desktops) == 0 || slices.Contains(window.Desktops, desktop)
		if !held[window.InternalID] && !moving[window.InternalID] && onDesktop && window.Output == tilingOutput {
			covering = append(covering, window.Frame)
		}
	}
	var free []int
	for i, tile := range s.Tiles[desktop] {
		if taken[i] || slices.ContainsFunc(tile.Windows, func(id string) bool { return open[id] }) {
			continue
		}
		if slices.ContainsFunc(covering, func(frame Rect) bool { return coversMoreThanHalf(frame, tile.AbsoluteGeometry) }) {
			continue
		}
		free = append(free, i)
	}
	return free
}

// firstFreeTileFor returns the first tile in reading order that is free on desktop for the window id.
// It returns false when none is.
// The window covers no tile for itself, as it leaves its place for the tile it gets.
func (s Snapshot) firstFreeTileFor(id, desktop, tilingOutput string, taken map[int]bool, moving map[string]bool) (int, bool) {
	others := maps.Clone(moving)
	others[id] = true
	free := s.freeTiles(desktop, tilingOutput, taken, others)
	if len(free) == 0 {
		return 0, false
	}
	return free[0], true
}

// coversMoreThanHalf reports whether frame overlaps more than half of the area of tile.
func coversMoreThanHalf(frame, tile Rect) bool {
	width := min(frame.X+frame.Width, tile.X+tile.Width) - max(frame.X, tile.X)
	height := min(frame.Y+frame.Height, tile.Y+tile.Height) - max(frame.Y, tile.Y)
	return width > 0 && height > 0 && width*height > tile.Width*tile.Height/2
}

// Snap puts a window into a tile of the target desktop: Tile indexes that desktop's tiles in reading order.
type Snap struct {
	Window string `json:"window"`
	Tile   int    `json:"tile"`
}

// ApplyOrder names what to do on the target Desktop of TilingOutput.
// The tiling of TilingOutput is never changed.
// Moved names the windows to move onto that desktop alone and onto that output.
// Snaps names the windows to put into that desktop's tiles.
// KeepActive leaves the window that holds the focus where it is, also when Moved or Snaps names it.
type ApplyOrder struct {
	TilingOutput string   `json:"tilingOutput"`
	Desktop      string   `json:"desktop"`
	Moved        []string `json:"moved"`
	Snaps        []Snap   `json:"snaps"`
	KeepActive   bool     `json:"keepActive"`
}

// AppliedWindow is one window once the order is carried out.
// Output is the name of the screen it stands on, "" when KWin names none.
// Zone is the index of the target desktop's tile that holds it, -1 for none.
// Tiled reports whether any tile of any desktop holds it.
// Frame may lag the window's place when read right after the order.
type AppliedWindow struct {
	InternalID string   `json:"internalId"`
	Desktops   []string `json:"desktops"`
	Output     string   `json:"output"`
	Zone       int      `json:"zone"`
	Tiled      bool     `json:"tiled"`
	Frame      Rect     `json:"frameGeometry"`
}

// ApplyReport is what an order reports back: the target desktop's usable area, its tiles and the windows.
type ApplyReport struct {
	Area    Rect
	Tiles   []Tile
	Windows []AppliedWindow
}
