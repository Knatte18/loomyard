// autonomyfold.go carries a hub across the renames of beam.autonomy's levels to off and on.
// It words the notice of what the move to two levels changes for the hub.
// It renames the levels in the hub's beam.yaml and its run profiles.
// It folds the beam.autonomy_cells entries of retired rows and level names.

package dobbyengine

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// AutonomyTwoLevelsReinterpretationID names the change that left beam.autonomy with two levels.
const AutonomyTwoLevelsReinterpretationID = "beam-autonomy-two-levels"

// ProfileAutonomyTwoLevelsReinterpretationID names the change to two levels for the hub's run profiles.
const ProfileAutonomyTwoLevelsReinterpretationID = "profiles-autonomy-two-levels"

// AutonomyOffOnReinterpretationID names the change that renamed beam.autonomy's halts to off and full to on.
// Its marker beside a beam.yaml says that the file's beam.autonomy_cells entries use the current level names.
const AutonomyOffOnReinterpretationID = "beam-autonomy-off-on"

// ProfileAutonomyOffOnReinterpretationID names that rename for the hub's run profiles.
const ProfileAutonomyOffOnReinterpretationID = "profiles-autonomy-off-on"

// earlierOff is the level an earlier build had below the current off, and the ending of its cells' names.
const earlierOff = "off"

// renamedAutonomyNames maps each earlier name of a beam.autonomy level to its current name.
func renamedAutonomyNames() map[string]map[string]string {
	return map[string]map[string]string{
		AutonomyKey: {"halts": beamsetting.AutonomyOff, "full": beamsetting.AutonomyOn},
	}
}

// cellNamesCurrent reports whether the beam.autonomy_cells entries of the beam.yaml at path use the current level names.
func cellNamesCurrent(path string) bool {
	marker := filepath.Base(configengine.ReinterpretedMarkerRel(AutonomyOffOnReinterpretationID))
	_, err := os.Stat(filepath.Join(filepath.Dir(path), marker))
	return err == nil
}

// currentCellName returns the name the entry name of a beam.autonomy_cells map reads as.
// An entry at a level's earlier name reads as the cell at its current name.
// current says that the map uses the current level names.
// gone reports an entry that names no cell of its own any more:
// one of the earlier level off, or one whose current name entries holds too in a map that uses the current names.
func currentCellName(name string, entries map[string]any, current bool) (cellName string, gone bool) {
	action, level, found := strings.Cut(name, stopclass.CellSeparator)
	if !found {
		return name, false
	}
	if level == earlierOff && !current {
		return name, true
	}
	renamed, isEarlier := stopclass.RenamedLevel(level)
	if !isEarlier {
		return name, false
	}
	cellName = action + stopclass.CellSeparator + string(renamed)
	_, held := entries[cellName]
	return cellName, held && current
}

// foldedNoteRows are the rows the note-to-task row took the place of.
var foldedNoteRows = []stopclass.Action{
	"task-from-note", "darn-from-triage", "darn-from-note", "motif-from-note",
	"triage-agent-start", "triage-agent-darn", "triage-agent-skip",
}

// runStopRows are the removed rows that settled a run's stops, whose operator-kept cells the orch now takes.
var runStopRows = []stopclass.Action{
	"resume", "decision-add", "design-question", "accept-clean", "accept-held", "scope-note", "hold", "promote-sketch",
}

// heldVerdict is the verdict the run-stop rows once took for a step the operator kept.
const heldVerdict = "held"

// verdictStrictness ranks the verdicts a fold weighs, strictest first: the operator, then the orch, then the module.
var verdictStrictness = []stopclass.Verdict{stopclass.VerdictOperator, stopclass.VerdictOrch, stopclass.VerdictModule}

// cellFold is what a fold does to one beam.autonomy_cells map: unset first, then set, since a name may be in both.
type cellFold struct {
	// set maps each entry name the fold writes to its verdict.
	set map[string]string
	// unset holds the entry names the fold removes, each one the map held.
	unset []string
	// lines holds one line per move or drop.
	lines []string
	// keptByOperator holds each removed run-stop row's cell the operator or a hold kept, as `<name>: <verdict>`.
	keptByOperator []string
}

// changed reports whether the fold writes or removes an entry.
func (f cellFold) changed() bool {
	return len(f.set) > 0 || len(f.unset) > 0
}

// planCellFold plans the fold of the beam.autonomy_cells entries of one file.
// current says that the file uses the current level names, so an entry at off is one of the current level.
// Otherwise an entry at off is of the earlier level off, and goes.
// An entry at a level's earlier name moves to the current name, or goes where the current name is set in a current file.
// An entry of a row the note-to-task row took the place of moves to note-to-task at its level.
// Where several meet, the strictest verdict wins: the operator over the orch over the module.
// An entry of any other removed row goes,
// and an operator or held entry of a run-stop row is listed as a step the orch now takes.
// An entry whose verdict its cell no longer allows goes too, the folded ones included.
// An entry whose name holds no cell separator is left as it is.
func planCellFold(entries map[string]any, current bool) cellFold {
	fold := cellFold{set: map[string]string{}}
	result := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		value := fmt.Sprint(entries[name])
		cellName, gone := currentCellName(name, entries, current)
		action, level, found := strings.Cut(cellName, stopclass.CellSeparator)
		switch {
		case !found:
		case gone && cellName == name:
			fold.unset = append(fold.unset, name)
			fold.lines = append(fold.lines, fmt.Sprintf("%s: %s goes, since it is of an earlier level off that is gone", name, value))
		case gone:
			fold.unset = append(fold.unset, name)
			fold.lines = append(fold.lines, fmt.Sprintf("%s: %s goes, since %s is set", name, value, cellName))
		case slices.Contains(foldedNoteRows, stopclass.Action(action)):
			fold.unset = append(fold.unset, name)
			if !slices.Contains(verdictStrictness, stopclass.Verdict(value)) {
				fold.lines = append(fold.lines, fmt.Sprintf("%s: %s goes, since its row is gone", name, value))
				continue
			}
			target := string(stopclass.ActionNoteToTask) + stopclass.CellSeparator + level
			result[target] = stricterVerdict(result[target], value)
			fold.lines = append(fold.lines, fmt.Sprintf("%s: %s moves to %s", name, value, target))
		case removedAutonomyRows[stopclass.Action(action)]:
			fold.unset = append(fold.unset, name)
			if slices.Contains(runStopRows, stopclass.Action(action)) && (value == string(stopclass.VerdictOperator) || value == heldVerdict) {
				fold.keptByOperator = append(fold.keptByOperator, name+": "+value)
				continue
			}
			fold.lines = append(fold.lines, fmt.Sprintf("%s: %s goes, since its row is gone", name, value))
		default:
			if cellName != name {
				fold.unset = append(fold.unset, name)
				fold.lines = append(fold.lines, fmt.Sprintf("%s: %s moves to %s", name, value, cellName))
			}
			result[cellName] = stricterVerdict(result[cellName], value)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(result)) {
		value := result[name]
		cell, parsed := stopclass.ParseCell(name)
		_, held := entries[name]
		held = held && !slices.Contains(fold.unset, name)
		if parsed && !slices.Contains(stopclass.AllowedOverrides(cell), stopclass.Verdict(value)) &&
			slices.Contains(verdictStrictness, stopclass.Verdict(value)) {
			if held {
				fold.unset = append(fold.unset, name)
			}
			fold.lines = append(fold.lines, fmt.Sprintf("%s: %s goes, since the cell no longer takes %s; %s", name, value, value, closedCellWayForward(cell)))
			continue
		}
		if !held || fmt.Sprint(entries[name]) != value {
			fold.set[name] = value
		}
	}
	slices.Sort(fold.unset)
	return fold
}

// closedCellWayForward says who now takes the step of a cell that no longer takes the orch.
func closedCellWayForward(cell stopclass.Cell) string {
	if stopclass.Decide(cell.Action, stopclass.Reading{Level: cell.Level, Read: true}) == stopclass.VerdictModule {
		return "the autonomy module takes it there, and an override may give it only to the operator"
	}
	return "the operator keeps it at that level, since the autonomy module, which hands the orch such a step, runs only at on"
}

// stricterVerdict returns the stricter of two verdicts, the operator over the orch over the module;
// an empty one yields to the other.
// A verdict that is none of these wins over one that is, so an unknown entry stays as the file wrote it.
func stricterVerdict(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	if slices.Index(verdictStrictness, stopclass.Verdict(b)) < slices.Index(verdictStrictness, stopclass.Verdict(a)) {
		return b
	}
	return a
}

// foldLines returns the fold's lines, with its kept run-stop cells under their heading, each line led by where.
func (f cellFold) foldLines(where string) []string {
	var lines []string
	for _, line := range f.lines {
		lines = append(lines, where+" "+keyName(beamsetting.AutonomyCellsKey)+"."+line)
	}
	if len(f.keptByOperator) > 0 {
		lines = append(lines, fmt.Sprintf("%s: steps the operator had kept that the orch now takes, since their rows are gone and the orch settles every stop of the runs it parents: %s",
			where, strings.Join(f.keptByOperator, ", ")))
	}
	return lines
}

// autonomyOffWidening says what off does where the earlier level off stood.
// The three rows that read the operator there now read the orch.
const autonomyOffWidening = "which hands the orch the start queue's moves, the per-worktree and run_settings keys and the capacity keys " +
	"the operator took at an earlier level off; the orch still reports each queue move and capacity change"

// The fixed lines of the notice, each a change a hub gets with no key set.
const (
	// offChangesLine names what a hub at off that sets none of the keys gets.
	offChangesLine = "at off with none of the keys set, lym settles go to the batched report instead of waking the orch at once, " +
		"since beam.orch_wake_batched ships as lym-settle and now applies at every level; " +
		"the answerer, the nudge, the piecer, the knock-off post, the landing re-run, the arbiter's rulings, " +
		"the escalation to the arbiter of a round past its budget with an open BLOCKING finding, the hard cap's extra round, " +
		"the tackler's hand-back and the hold on a settle: operator halt now run there"
	// onChangesLine names what a hub at on gets as new.
	onChangesLine = "at on, the arbiter now accepts a round past its budget with a green gate and readable inputs " +
		"whose every open BLOCKING finding the current fixer report defers"
	// operatorStepLine names what both levels do with a step only the operator can take.
	operatorStepLine = "at both levels, a run waiting on a step only the operator can take is held, " +
		"so the stall watch, the piecer and the chase leave it alone; " +
		"the run relay files one user note on the board naming the step and the commands that close the note, " +
		"lift the hold and resume the run, and nothing goes to Slack"
	// noLevelSetLine names the widening a hub whose beam.yaml sets no level gets.
	noLevelSetLine = "sets no beam.autonomy, so it runs on the template's off, " + autonomyOffWidening
)

// ReinterpretAutonomyTwoLevels reports what the move of beam.autonomy to two levels changes for a hub.
// An off in the hub file or in a told worktree's own files is flagged with the steps it now hands the orch.
// It also flags the changes a hub gets with no key set, and a hub file that sets no level gets a line on that widening.
// A failed read of a worktree's files is only flagged.
// The hub file's bytes come back unchanged.
func ReinterpretAutonomyTwoLevels(existing []byte, worktrees []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	rewritten, _, flagged, err = flagSetBeamValues(existing, worktrees, AutonomyKey,
		func(value any) bool { return value == any(earlierOff) },
		func(bool, string) string { return autonomyOffWidening })
	if err != nil {
		return nil, nil, nil, err
	}
	var keys map[string]any
	if err := yaml.Unmarshal(existing, &keys); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the beam config: %w", err)
	}
	if _, setsLevel := keys[AutonomyKey]; !setsLevel {
		flagged = append(flagged, noLevelSetLine)
	}
	return rewritten, nil, append(flagged, offChangesLine, onChangesLine, operatorStepLine), nil
}

// ReinterpretProfileAutonomyTwoLevels flags each block of a hub profiles.yaml that sets beam.autonomy to off.
// Each line names its block and the steps the level now hands the orch, and the bytes come back unchanged.
// The worktrees argument is unused, as the judgement reads the file alone.
func ReinterpretProfileAutonomyTwoLevels(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	return flagProfileBeamValues(existing, AutonomyKey, func(value string) bool { return value == earlierOff },
		func(profile, recipe, value string) string {
			return fmt.Sprintf("%s.%s sets %s: %s, %s", profile, recipe, keyName(AutonomyKey), value, autonomyOffWidening)
		})
}

// ReinterpretAutonomyOffOn renames beam.autonomy's halts to off and full to on in the bytes of a hub's beam.yaml.
// The rename keeps what each value meant.
// The file's beam.autonomy_cells entries are folded too.
// An entry at halts or full moves to off or on.
// One at off goes, since it is of an earlier level that is gone.
// One of a retired row moves to the row that took its place or goes.
// Comments outside that map stay.
// The worktrees argument is unused: an earlier name in a worktree's files still reads,
// and the reconcile walk of the worktree rewrites it.
func ReinterpretAutonomyOffOn(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	rewritten, rewrote, flagged, err = rewriteHubFile(existing, renamedAutonomyNames())
	if err != nil {
		return nil, nil, nil, err
	}
	var document yaml.Node
	if err := yaml.Unmarshal(rewritten, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the beam config: %w", err)
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 {
		return rewritten, rewrote, flagged, nil
	}
	cells := mappingValue(document.Content[0], beamsetting.AutonomyCellsKey)
	if cells == nil || cells.Kind != yaml.MappingNode {
		return rewritten, rewrote, flagged, nil
	}
	entries := map[string]any{}
	for name, value := range mappingEntries(cells) {
		entries[name] = value.Value
	}
	fold := planCellFold(entries, false)
	rewrote = append(rewrote, fold.foldLines("the hub file's")...)
	if fold.changed() {
		applyCellFold(cells, fold)
		if rewritten, err = encodeDocument(&document); err != nil {
			return nil, nil, nil, fmt.Errorf("write the beam config: %w", err)
		}
	}
	return rewritten, rewrote, flagged, nil
}

// ReinterpretProfileAutonomyOffOn renames beam.autonomy's halts to off and full to on in a hub profiles.yaml's bytes.
// The values sit in the beam settings of each `<profile>.<recipe>` block.
// It keeps comments and every other key, and returns one rewrote line per replaced value, naming its block.
// The worktrees argument is unused, as the rewrite judges the file alone.
func ReinterpretProfileAutonomyOffOn(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	return renameProfileValues(existing, renamedAutonomyNames())
}

// mappingValue returns the value node of key in mapping, nil when mapping is no mapping or holds no key.
func mappingValue(mapping *yaml.Node, key string) *yaml.Node {
	for name, value := range mappingEntries(mapping) {
		if name == key {
			return value
		}
	}
	return nil
}

// applyCellFold removes the fold's unset entries from the cells mapping and writes its set entries, in name order.
func applyCellFold(cells *yaml.Node, fold cellFold) {
	var content []*yaml.Node
	for i := 0; i+1 < len(cells.Content); i += 2 {
		name := cells.Content[i].Value
		if slices.Contains(fold.unset, name) {
			continue
		}
		if verdict, set := fold.set[name]; set {
			setString(cells.Content[i+1], verdict)
		}
		content = append(content, cells.Content[i], cells.Content[i+1])
	}
	for _, name := range slices.Sorted(maps.Keys(fold.set)) {
		if slices.ContainsFunc(content, func(node *yaml.Node) bool { return node.Value == name }) {
			continue
		}
		value := &yaml.Node{Kind: yaml.ScalarNode}
		setString(value, fold.set[name])
		content = append(content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: name}, value)
	}
	cells.Content = content
	cells.Style = 0
}

// foldWorktreeCells folds the beam.autonomy_cells entries values holds, the worktree file at path's values.
// It returns the pairs to set and the keys to unset, each under beam.autonomy_cells, and one line per move or drop.
func foldWorktreeCells(values map[string]any, path string) (pairs []yamlengine.KV, unset, lines []string) {
	entries, isMap := values[beamsetting.AutonomyCellsKey].(map[string]any)
	if !isMap {
		return nil, nil, nil
	}
	fold := planCellFold(entries, cellNamesCurrent(path))
	for _, name := range slices.Sorted(maps.Keys(fold.set)) {
		pairs = append(pairs, yamlengine.KV{Key: beamsetting.AutonomyCellsKey + "." + name, Value: fold.set[name]})
	}
	for _, name := range fold.unset {
		unset = append(unset, beamsetting.AutonomyCellsKey+"."+name)
	}
	return pairs, unset, fold.foldLines(path)
}
