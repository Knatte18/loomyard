// cells.go declares the cells of the action rows, the overrides an operator may set on them and the reading Decide takes.

package stopclass

import (
	"slices"
	"strings"
)

// CellSeparator joins an action and a level in the name of a cell.
const CellSeparator = "@"

// Cell is one cell of the action rows: the verdict of one action at one autonomy level.
type Cell struct {
	// Action is the row of the cell.
	Action Action
	// Level is the column of the cell.
	Level Level
}

// Name renders the cell as `<action>@<level>`, the name it takes under the config key that overrides cells.
func (c Cell) Name() string {
	return string(c.Action) + CellSeparator + string(c.Level)
}

// ParseCell reads a name that Cell.Name renders back into its cell.
// It reports false for a name with no separator, an action the table has no row for, or a level outside Levels.
func ParseCell(name string) (Cell, bool) {
	action, level, found := strings.Cut(name, CellSeparator)
	if !found {
		return Cell{}, false
	}
	if _, ok := actionTable[Action(action)]; !ok {
		return Cell{}, false
	}
	if !slices.Contains(Levels(), Level(level)) {
		return Cell{}, false
	}
	return Cell{Action: Action(action), Level: Level(level)}, true
}

// Override is the verdict an operator set for a cell, with the place that set it.
type Override struct {
	// Verdict is the verdict the override gives the cell.
	Verdict Verdict
	// Source names the place that set the override, for display.
	Source string
}

// RefusedOverride is an override read as unset because its row does not allow its verdict at its level.
// It is kept for display.
type RefusedOverride struct {
	// Name is the cell's name as written in the place that set it.
	Name string
	// Value is the verdict text the place gave the cell.
	Value string
	// Source names the place that set it.
	Source string
	// WayForward names the verdicts the cell allows, or says it takes no override.
	WayForward string
}

// UnreadPlace is a place that may hold overrides but did not read:
// a file that could not be read or parsed, or a place absent from this machine.
type UnreadPlace struct {
	// Place names the file or place that did not read.
	Place string
	// WayForward names how to make the place read.
	WayForward string
}

// Reading is what a caller read before it asks a row: the level and the overrides read with it.
// Its zero value beside a level, Reading{Level: level, Read: read}, holds no override and no unread place.
type Reading struct {
	// Level is the autonomy level read.
	Level Level
	// Read reports whether the level was read.
	// When it is false, Decide answers the row's unread verdict whatever else the reading holds.
	Read bool
	// Overrides holds the allowed or disallowed override read for each cell; Decide applies an allowed one.
	Overrides map[Cell]Override
	// Refused holds the overrides read as unset, for display.
	Refused []RefusedOverride
	// Unread holds the places that did not read.
	// While it is not empty, an overridable cell answers the narrowest verdict it allows.
	Unread []UnreadPlace
}

// ResolvedCell is one cell of the action rows as a reading resolves it, for display.
type ResolvedCell struct {
	// Action is the row of the cell.
	Action Action
	// Level is the column of the cell.
	Level Level
	// Verdict is what Decide answers for the cell under the reading.
	Verdict Verdict
	// Shipped is the verdict the table ships for the cell.
	Shipped Verdict
	// Reports reports whether the row has the orch report the action to the operator.
	Reports bool
	// Source names the place of the override whose verdict the cell holds; empty when none does.
	Source string
	// UnreadPlace names the first unread place when it narrowed the cell off its shipped verdict; empty otherwise.
	UnreadPlace string
}

// ResolveCells returns one cell per row and level, in row order and level order.
// Each Verdict is what Decide answers for a reading at that level that read.
// The reading's overrides and unread places apply; its own level and Read are ignored.
func ResolveCells(reading Reading) []ResolvedCell {
	var cells []ResolvedCell
	for _, action := range actionOrder {
		for _, level := range Levels() {
			cell := Cell{Action: action, Level: level}
			atLevel := Reading{Level: level, Read: true, Overrides: reading.Overrides, Unread: reading.Unread}
			resolved := ResolvedCell{
				Action:  action,
				Level:   level,
				Verdict: Decide(action, atLevel),
				Shipped: Decide(action, Reading{Level: level, Read: true}),
				Reports: actionTable[action].reports,
			}
			allowed := AllowedOverrides(cell)
			override, overridden := reading.Overrides[cell]
			switch {
			case allowed == nil:
			case len(reading.Unread) > 0:
				if resolved.Verdict != resolved.Shipped {
					resolved.UnreadPlace = reading.Unread[0].Place
				}
			case overridden && slices.Contains(allowed, override.Verdict) && resolved.Verdict == override.Verdict:
				resolved.Source = override.Source
			}
			cells = append(cells, resolved)
		}
	}
	return cells
}

// AllowedOverrides returns the verdicts an operator may give the cell, narrowest first.
// It returns nil for a cell closed to overrides.
// A row whose every verdict is operator, orch or held allows operator and orch at each level,
// and the row that holds a round over an open BLOCKING finding also allows held at the level full alone.
// A row marked as taking no override, and a row with a verdict of lym, none or setting, allow none.
func AllowedOverrides(cell Cell) []Verdict {
	row, ok := actionTable[cell.Action]
	if !ok || row.noOverride || !row.everyVerdictIsAnAsk() || !slices.Contains(Levels(), cell.Level) {
		return nil
	}
	if cell.Action == ActionAcceptHeld && cell.Level == LevelFull {
		return []Verdict{VerdictHeld, VerdictOperator, VerdictOrch}
	}
	return []Verdict{VerdictOperator, VerdictOrch}
}

// everyVerdictIsAnAsk reports whether each of the row's verdicts is operator, orch or held.
func (r actionRow) everyVerdictIsAnAsk() bool {
	for _, verdict := range []Verdict{r.off, r.halts, r.full} {
		if verdict != VerdictOperator && verdict != VerdictOrch && verdict != VerdictHeld {
			return false
		}
	}
	return true
}
