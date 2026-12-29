// autonomycells.go declares beam.autonomy_cells, the operator's per-cell overrides of the settlement table,
// and the check that refuses an override its row does not allow.

package dobbyengine

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// AutonomyCells is what the lookup of beam.autonomy_cells read over a chain, per cell.
type AutonomyCells struct {
	// Overrides holds the allowed override of each cell, from the nearest place that sets the cell with an accepted verdict.
	Overrides map[stopclass.Cell]stopclass.Override
	// Refused holds each entry a row does not allow, read as unset, with its way forward.
	Refused []stopclass.RefusedOverride
	// Unread holds the places that may hold overrides but did not read.
	Unread []stopclass.UnreadPlace
}

// Reading returns the reading of the autonomy level, whether the level was read, and the overrides read with it.
func (c AutonomyCells) Reading(level AutonomyLevel, read bool) stopclass.Reading {
	return stopclass.Reading{
		Level:     stopclass.Level(level),
		Read:      read,
		Overrides: c.Overrides,
		Refused:   c.Refused,
		Unread:    c.Unread,
	}
}

// LookupAutonomyCells resolves beam.autonomy_cells per cell over the chain, nearest place first.
// It reads the tracked beam.yaml of each beam place whose worktree is on this machine, and the prime's Bolt file,
// or its worktree file when the prime has no Bolt directory.
// It never reads a board entry's place, a local file or a run_settings value.
// The first place that sets a cell with an accepted verdict decides it; a refused entry reads as unset.
// An entry a build retired, of a removed row or with a verdict its cell no longer allows, is skipped.
// An entry at a level's earlier name reads as the cell at its current name.
// One file may set a cell under both names.
// The current name then counts in a file that is carried to the current level names.
// In any other file the stricter verdict of the two counts.
// A file not yet carried may still hold a retired beam.autonomy value or an earlier level name.
// An entry at off in such a file is skipped:
// it is of an earlier level off that is gone.
// A beam whose worktree is not on this machine, a parent the chain lists as absent
// and a file that does not read or parse are unread places.
// A file that does not exist sets nothing.
func LookupAutonomyCells(chain TaskSettingChain) AutonomyCells {
	cells := AutonomyCells{Overrides: map[stopclass.Cell]stopclass.Override{}}
	for _, at := range chain.Places {
		switch {
		case at.Entry:
			continue
		case at.Absent:
			cells.Unread = append(cells.Unread, absentBeamPlace(at.Name))
		case at.Board != "":
			cells.readFile(configengine.ConfigFile(at.Board, beamsetting.Module), true)
		case at.Anchor != "":
			cells.readFile(configengine.ConfigFile(at.Anchor, beamsetting.Module), false)
		}
	}
	for _, slug := range chain.AbsentParents {
		cells.Unread = append(cells.Unread, absentBeamPlace(slug))
	}
	return cells
}

// absentBeamPlace names a beam whose worktree is not on this machine as an unread place.
func absentBeamPlace(slug string) stopclass.UnreadPlace {
	return stopclass.UnreadPlace{
		Place:      fmt.Sprintf("the beam %q", slug),
		WayForward: fmt.Sprintf("make the worktree of %q on this machine", slug),
	}
}

// readFile adds the entries of beam.autonomy_cells in the beam.yaml at path.
// hubFile says the file is the prime's Bolt file.
func (c *AutonomyCells) readFile(path string, hubFile bool) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		c.markUnread(path, err)
		return
	}
	var document map[string]any
	if err := yaml.Unmarshal(data, &document); err != nil {
		c.markUnread(path, err)
		return
	}
	raw := document[beamsetting.AutonomyCellsKey]
	if raw == nil {
		return
	}
	entries, isMap := raw.(map[string]any)
	if !isMap {
		c.markUnread(path, fmt.Errorf("%s is no map of cell names to verdicts", beamsetting.AutonomyCellsKey))
		return
	}
	current := usesCurrentCellNames(path, document)
	inFile := map[stopclass.Cell]stopclass.Verdict{}
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		cellName, gone := currentCellName(name, entries, current)
		if gone || retiredAutonomyCell(cellName, entries[name]) {
			continue
		}
		cell, verdict, err := checkAutonomyCell(name, cellName, entries[name], path, hubFile)
		if err != nil {
			c.Refused = append(c.Refused, stopclass.RefusedOverride{
				Name: name, Value: fmt.Sprint(entries[name]), Source: path, WayForward: err.Error(),
			})
			continue
		}
		inFile[cell] = stopclass.Verdict(stricterVerdict(string(inFile[cell]), string(verdict)))
	}
	for cell, verdict := range inFile {
		if _, decided := c.Overrides[cell]; !decided {
			c.Overrides[cell] = stopclass.Override{Verdict: verdict, Source: path}
		}
	}
}

// markUnread records the file at path as an unread place, with the read error as its way forward.
func (c *AutonomyCells) markUnread(path string, readErr error) {
	c.Unread = append(c.Unread, stopclass.UnreadPlace{Place: path, WayForward: fmt.Sprintf("fix %s: %v", path, readErr)})
}

// ConfigPerNameMaps returns the dotted paths of beam.yaml's per-name maps.
// Each entry of such a map is one dot-free name the operator chose, holding a scalar.
func ConfigPerNameMaps() []string {
	return []string{beamsetting.AutonomyCellsKey}
}

// autonomyCellCommands returns the commands that set and unset the entry name of beam.autonomy_cells.
// They act on the file that holds the entry.
// hubFile says the prime's Bolt file holds the entry, which only the default layer writes, from the prime worktree.
// Otherwise the entry sits in a beam's tracked beam.yaml, which the operator or the beam's orch writes in that worktree.
func autonomyCellCommands(name string, hubFile bool) (set, unset string) {
	entry := beamsetting.AutonomyCellsKey + "." + name
	if hubFile {
		return "lym config beam --layer default --set " + entry + "=<verdict>, run from the prime worktree",
			"lym config beam --layer default --unset " + entry + ", run from the prime worktree"
	}
	return "lym config beam --set " + entry + "=<verdict>, run in that beam's worktree by the operator or the beam's orch",
		"lym config beam --unset " + entry + ", run in that beam's worktree by the operator or the beam's orch"
}

// removedAutonomyRows holds the settlement-table rows a build has dropped.
// An override of one is ignored and not reported, so a leftover blocks no config write.
// A newly written one is ignored the same way, since a check of the stacked files cannot tell it from a leftover.
var removedAutonomyRows = map[stopclass.Action]bool{
	"accept-clean":       true,
	"accept-held":        true,
	"answerer-start":     true,
	"arbiter-ruling":     true,
	"autonomy-route":     true,
	"beam-drained":       true,
	"blocking-escalate":  true,
	"budget-accept":      true,
	"chase":              true,
	"darn-from-note":     true,
	"darn-from-triage":   true,
	"decision-add":       true,
	"deploy":             true,
	"design-question":    true,
	"discussion":         true,
	"drift-judge":        true,
	"file-recurring":     true,
	"hard-cap-extend":    true,
	"held-round-hold":    true,
	"hold":               true,
	"knock-off":          true,
	"landing-rerun":      true,
	"motif-from-note":    true,
	"nudge-await":        true,
	"orch-wake":          true,
	"piecer-goto":        true,
	"piecer-hold":        true,
	"piecer-nudge":       true,
	"piecer-respawn":     true,
	"piecer-resume":      true,
	"piecer-start":       true,
	"promote-sketch":     true,
	"raddle-proposal":    true,
	"resume":             true,
	"scope-note":         true,
	"tackler-hand-back":  true,
	"task-from-note":     true,
	"triage-agent-darn":  true,
	"triage-agent-skip":  true,
	"triage-agent-start": true,
}

// narrowedAutonomyCells maps each cell whose allowed overrides a build narrowed to the verdicts it took away.
// Such an override is ignored like a removed row's, since it once was allowed and a hub may still hold it.
var narrowedAutonomyCells = map[string][]stopclass.Verdict{
	"note-to-task@off":  {stopclass.VerdictOrch},
	"note-to-task@on":   {stopclass.VerdictOrch},
	"release-draft@off": {stopclass.VerdictOrch},
}

// retiredAutonomyCell reports whether the entry of the cell name with value is an override a build retired:
// a cell of a removed row, or a verdict a narrowed cell no longer allows.
func retiredAutonomyCell(name string, value any) bool {
	action, _, found := strings.Cut(name, stopclass.CellSeparator)
	if !found {
		return false
	}
	if removedAutonomyRows[stopclass.Action(action)] {
		return true
	}
	text, isText := value.(string)
	return isText && slices.Contains(narrowedAutonomyCells[name], stopclass.Verdict(text))
}

// checkAutonomyCell reads one entry of beam.autonomy_cells: the cell cellName spells and the verdict its value gives it.
// name is the entry's name as the file writes it, which cellName differs from where the file uses a level's earlier name.
// where names the file the entry was read from, and hubFile says it is the prime's Bolt file.
// A refusal is marked [configengine.ErrInvalid] and names the full key, where it was read and the way forward.
func checkAutonomyCell(name, cellName string, value any, where string, hubFile bool) (stopclass.Cell, stopclass.Verdict, error) {
	key := configengine.KeyName(beamsetting.Module, beamsetting.AutonomyCellsKey+"."+name)
	setCommand, unsetCommand := autonomyCellCommands(name, hubFile)
	cell, parsed := stopclass.ParseCell(cellName)
	if !parsed {
		return stopclass.Cell{}, "", configengine.MarkInvalid(fmt.Errorf(
			"config key %q in %s names no cell; way forward: unset it with `%s`, and name a row id `lym beam autonomy` prints and a level, %s, joined by %s, as in queue-move@on",
			key, where, unsetCommand, strings.Join(levelNames(), ", "), stopclass.CellSeparator))
	}
	allowed := stopclass.AllowedOverrides(cell)
	if len(allowed) == 0 {
		return stopclass.Cell{}, "", configengine.MarkInvalid(fmt.Errorf(
			"config key %q in %s: the row %s takes no override; way forward: unset it with `%s`",
			key, where, cell.Action, unsetCommand))
	}
	text, isText := value.(string)
	if isText {
		for _, verdict := range allowed {
			if text == string(verdict) {
				return cell, verdict, nil
			}
		}
	}
	return stopclass.Cell{}, "", configengine.MarkInvalid(fmt.Errorf(
		"config key %q in %s is %v: must be one of %s; way forward: set one of them with `%s`, or unset it with `%s`",
		key, where, value, verdictNames(allowed), setCommand, unsetCommand))
}

// levelNames returns the autonomy levels a cell name may end in, as text.
func levelNames() []string {
	names := make([]string, 0, len(stopclass.Levels()))
	for _, level := range stopclass.Levels() {
		names = append(names, string(level))
	}
	return names
}

// verdictNames returns the verdicts as one comma-separated text.
func verdictNames(verdicts []stopclass.Verdict) string {
	names := make([]string, 0, len(verdicts))
	for _, verdict := range verdicts {
		names = append(names, string(verdict))
	}
	return strings.Join(names, ", ")
}

// CheckAutonomyCells refuses a stack of beam.yaml layers under dirs that holds an override its row does not allow.
// It checks every layer's beam.autonomy_cells map, so a write over a file already holding a refused entry is refused too.
// The refusal of an entry names the file that holds it.
// An entry a build retired, of a removed row or with a verdict its cell no longer allows, is skipped.
// So is one at off in a file not yet carried that still holds a retired beam.autonomy value or an earlier level name.
// The default layer's file is the prime's Bolt beam.yaml, whose way forward is a default-layer write from the prime.
func CheckAutonomyCells(dirs configengine.Dirs) error {
	stack, err := configengine.StackLayers(dirs, ConfigSpec())
	if err != nil {
		return err
	}
	key := configengine.KeyName(beamsetting.Module, beamsetting.AutonomyCellsKey)
	for _, layer := range stack.Layers {
		var document map[string]any
		if err := yaml.Unmarshal(layer.Bytes, &document); err != nil {
			return configengine.MarkInvalid(fmt.Errorf("config file %s: %w", layer.Path, err))
		}
		raw, held := document[beamsetting.AutonomyCellsKey]
		if !held || raw == nil {
			continue
		}
		cells, isMap := raw.(map[string]any)
		if !isMap {
			return configengine.MarkInvalid(fmt.Errorf("config key %q in %s is %v: must be a map of `<action>@<level>` names to verdicts; way forward: replace it with `%s: {}` in that file",
				key, layer.Path, raw, beamsetting.AutonomyCellsKey))
		}
		current := usesCurrentCellNames(layer.Path, document)
		for _, name := range slices.Sorted(maps.Keys(cells)) {
			cellName, gone := currentCellName(name, cells, current)
			if gone || retiredAutonomyCell(cellName, cells[name]) {
				continue
			}
			if _, _, err := checkAutonomyCell(name, cellName, cells[name], layer.Path, layer.Layer == configengine.LayerDefault); err != nil {
				return err
			}
		}
	}
	return nil
}
