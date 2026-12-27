// layout.go derives from a configured layout its URL segment, its validation and the stylesheet that places its tiles.

package hubview

import (
	"bytes"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/viewconfig"
)

// gridColumns is the width of a layout's grid in cells.
const gridColumns = 12

var layoutSegmentPattern = regexp.MustCompile(`^[a-z0-9-]+$`)

// layoutSegment returns the URL segment a layout is served under.
func layoutSegment(layout viewconfig.Layout) string {
	return strings.ToLower(layout.Name)
}

// layoutRefusal returns the error that refuses layout for the formatted cause, naming where to change it.
func layoutRefusal(layout viewconfig.Layout, format string, args ...any) error {
	return fmt.Errorf("layout %q: %s; change %s with `lym config view` from the prime",
		layout.Name, fmt.Sprintf(format, args...),
		configengine.KeyName(viewconfig.ModuleName, viewconfig.LayoutsKey))
}

// validateLayoutName checks that the name of the layout at index of cfg gives it a URL segment of its own.
func validateLayoutName(cfg viewconfig.Config, index int) error {
	layout := cfg.Layouts[index]
	segment := layoutSegment(layout)
	if !layoutSegmentPattern.MatchString(segment) {
		return layoutRefusal(layout, "its name, lower-cased, is its URL segment and needs one or more of a-z, 0-9 and -")
	}
	sharesSegment := func(earlier viewconfig.Layout) bool { return layoutSegment(earlier) == segment }
	if slices.ContainsFunc(cfg.Layouts[:index], sharesSegment) {
		return layoutRefusal(layout, "needs a name of its own, but an earlier layout has the URL segment %q", segment)
	}
	return nil
}

// validateLayout checks the layout at index of cfg, so that one bad layout refuses itself and no other.
func validateLayout(cfg viewconfig.Config, index int) error {
	if err := validateLayoutName(cfg, index); err != nil {
		return err
	}
	layout := cfg.Layouts[index]
	registry := panels()
	for tileIndex, tile := range layout.Tiles {
		if len(tile.Unknown) > 0 {
			return layoutRefusal(layout, "tile %d (panel %q) holds the unknown keys %s; its keys are panel, col, row, width and height",
				tileIndex, tile.Panel, strings.Join(slices.Sorted(maps.Keys(tile.Unknown)), ", "))
		}
		if slices.Contains(removedPanels, tile.Panel) {
			return layoutRefusal(layout, "tile %d (panel %q) names a panel that is gone from the hub view; "+
				"take the tile out, or the whole layout when it holds no other tile", tileIndex, tile.Panel)
		}
		panel, known := registry[tile.Panel]
		if !known {
			return layoutRefusal(layout, "tile %d (panel %q) needs a known panel, one of: %s",
				tileIndex, tile.Panel, strings.Join(slices.Sorted(maps.Keys(registry)), ", "))
		}
		// The width is compared with the room left of col, since the sum of the two can overflow.
		if tile.Col < 0 || tile.Row < 0 || tile.Col > gridColumns || tile.Width > gridColumns-tile.Col {
			return layoutRefusal(layout, "tile %d (panel %q) needs a col and row of 0 or more and an end within the %d columns",
				tileIndex, tile.Panel, gridColumns)
		}
		smallest := panel.Smallest()
		if tile.Width < smallest.Width || tile.Height < smallest.Height {
			return layoutRefusal(layout, "tile %d (panel %q) needs a width of at least %d and a height of at least %d",
				tileIndex, tile.Panel, smallest.Width, smallest.Height)
		}
	}
	return nil
}

// layoutStylesheet returns one CSS class per tile of layout, `.tile-<index>`, which places the tile on the grid.
// It lets a page place its tiles under a Content-Security-Policy that admits no style attribute.
func layoutStylesheet(layout viewconfig.Layout) []byte {
	var sheet bytes.Buffer
	for index, tile := range layout.Tiles {
		// CSS grid lines count from 1, a tile's column and row from 0.
		fmt.Fprintf(&sheet, ".tile-%d { grid-column: %d / span %d; grid-row: %d / span %d; }\n",
			index, tile.Col+1, tile.Width, tile.Row+1, tile.Height)
	}
	return sheet.Bytes()
}
