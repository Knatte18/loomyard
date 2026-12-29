// cellkeys.go reads the autonomy cell names of one beam.yaml for the config writes that meet an earlier level name.

package hubgeom

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// FindUncarriedOffCells returns the beam.autonomy_cells names at off that a save adds or gives another verdict.
// The names come sorted.
// The saved file is the beam.yaml under dir, a board dir or a worktree's anchor.
// before and after are its bytes around the save.
// It returns none where the file is marked as carried to the current level names, and none for bytes that do not parse.
func FindUncarriedOffCells(dir string, before, after []byte) []string {
	if hubreconcile.CellNamesCurrent(dir) {
		return nil
	}
	held, err := readCellEntries(before)
	if err != nil {
		return nil
	}
	saved, err := readCellEntries(after)
	if err != nil {
		return nil
	}
	var names []string
	for _, name := range slices.Sorted(maps.Keys(saved)) {
		if !strings.HasSuffix(name, stopclass.CellSeparator+string(stopclass.LevelOff)) {
			continue
		}
		// The verdicts compare as text, since an entry may hold any YAML value.
		if old, found := held[name]; !found || fmt.Sprint(old) != fmt.Sprint(saved[name]) {
			names = append(names, name)
		}
	}
	return names
}

// CurrentCellKeys returns keys, config keys of the beam module, with cell entries renamed to current level names.
// It renames a beam.autonomy_cells entry at a level's earlier name that the beam.yaml at path does not hold.
// Every other key comes back unchanged.
// So does every key of a file that does not read or parse.
func CurrentCellKeys(path string, keys []string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return keys
	}
	held, err := readCellEntries(data)
	if err != nil {
		return keys
	}
	current := slices.Clone(keys)
	for i, key := range keys {
		name, isCell := strings.CutPrefix(key, beamsetting.AutonomyCellsKey+".")
		if _, holds := held[name]; !isCell || holds {
			continue
		}
		action, level, _ := strings.Cut(name, stopclass.CellSeparator)
		if renamed, isEarlier := stopclass.RenamedLevel(level); isEarlier {
			current[i] = beamsetting.AutonomyCellsKey + "." + action + stopclass.CellSeparator + string(renamed)
		}
	}
	return current
}

// readCellEntries returns the beam.autonomy_cells entries of the beam.yaml bytes, none where they hold no such map.
func readCellEntries(data []byte) (map[string]any, error) {
	var document map[string]any
	if err := yaml.Unmarshal(data, &document); err != nil {
		return nil, err
	}
	entries, _ := document[beamsetting.AutonomyCellsKey].(map[string]any)
	return entries, nil
}
