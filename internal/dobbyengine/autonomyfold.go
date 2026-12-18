// autonomyfold.go carries a hub across the move of beam.autonomy to two levels, halts and full.
// It renames the retired level off to halts in the hub's beam.yaml and its run profiles.
// It folds the beam.autonomy_cells entries of the rows and levels that went into the table as it now reads.
// It also words the notice that names what the move changes for the hub.

package dobbyengine

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// AutonomyTwoLevelsReinterpretationID names the change that retired beam.autonomy's off and folded the note rows.
const AutonomyTwoLevelsReinterpretationID = "beam-autonomy-two-levels"

// ProfileAutonomyTwoLevelsReinterpretationID names the retirement of beam.autonomy's off for the hub's run profiles.
const ProfileAutonomyTwoLevelsReinterpretationID = "profiles-autonomy-two-levels"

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

// cellFold is what a fold does to one beam.autonomy_cells map.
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
// An entry of a row the note-to-task row took the place of moves to note-to-task at its level.
// Where several meet, the strictest verdict wins: the operator over the orch over the module.
// An entry at the level off, or of any other removed row, goes,
// and an operator or held entry of a run-stop row is listed as a step the orch now takes.
// An entry whose verdict its cell no longer allows goes too, the folded ones included.
// An entry whose name holds no cell separator is left for the beam.yaml check to refuse.
func planCellFold(entries map[string]any) cellFold {
	fold := cellFold{set: map[string]string{}}
	result := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		value := fmt.Sprint(entries[name])
		action, level, found := strings.Cut(name, stopclass.CellSeparator)
		switch {
		case !found:
		case removedAutonomyLevels[stopclass.Level(level)]:
			fold.unset = append(fold.unset, name)
			fold.lines = append(fold.lines, fmt.Sprintf("%s: %s goes, since the level off is gone", name, value))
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
			result[name] = value
		}
	}
	for _, name := range slices.Sorted(maps.Keys(result)) {
		value := result[name]
		cell, parsed := stopclass.ParseCell(name)
		_, held := entries[name]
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
	return "the operator keeps it at that level, since the autonomy module, which hands the orch such a step, runs only at full"
}

// stricterVerdict returns the stricter of two verdicts by verdictStrictness; an empty one yields to the other.
// Both verdicts must be in verdictStrictness; the caller drops any other first.
func stricterVerdict(a, b string) string {
	if a == "" {
		return b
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

// The fixed lines of the notice, each a change a hub gets with no key set.
const (
	// haltsChangesLine names what a hub at halts that sets none of the keys gets.
	haltsChangesLine = "at halts with none of the keys set, landings and lym settles go to the batched report instead of waking the orch at once, " +
		"since beam.orch_wake_batched ships as landing,lym-settle and now applies at every level; " +
		"the answerer, the nudge, the piecer, the knock-off post, the landing re-run, the arbiter's rulings, " +
		"the escalation to the arbiter of a round past its budget with an open BLOCKING finding, the hard cap's extra round, " +
		"the tackler's hand-back and the hold on a settle: operator halt now run there"
	// fullChangesLine names what a hub at full gets as new.
	fullChangesLine = "at full, the arbiter now accepts a round past its budget with a green gate and readable inputs " +
		"whose every open BLOCKING finding the current fixer report defers"
	// operatorStepLine names what both levels do with a step only the operator can take.
	operatorStepLine = "at both levels, a run waiting on a step only the operator can take is held, " +
		"so the stall watch, the piecer and the chase leave it alone; the step reaches the operator on Slack, " +
		"and the run relay files one user note on the board naming the step and the commands that close the note, " +
		"lift the hold and resume the run"
	// noLevelSetLine names the widening a hub whose beam.yaml sets no level gets.
	noLevelSetLine = "sets no beam.autonomy, so the template default moves from off to halts with no value rewritten, " + autonomyOffWidening
)

// ReinterpretAutonomyTwoLevels carries a hub's beam config across the move of beam.autonomy to halts and full.
// An off in the hub file becomes halts, which gives the orch the three steps autonomyOffWidening names.
// The file's beam.autonomy_cells entries are folded as planCellFold plans, comments outside that map kept.
// An off in a told worktree's own files is flagged:
// the reconcile walk of that worktree rewrites its tracked file, and each walk rewrites its local file but the prime's.
// It also flags the changes a hub gets with no key set, and a hub file that sets no level gets the widening line.
// A read of a worktree's files that fails is flagged and never fails the reinterpretation.
func ReinterpretAutonomyTwoLevels(existing []byte, worktrees []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	rewritten, rewrote, flagged, err = rewriteHubFile(existing, renamedAutonomyOff())
	if err != nil {
		return nil, nil, nil, err
	}
	var document yaml.Node
	if err := yaml.Unmarshal(rewritten, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the beam config: %w", err)
	}
	var mapping *yaml.Node
	if document.Kind == yaml.DocumentNode && len(document.Content) > 0 && document.Content[0].Kind == yaml.MappingNode {
		mapping = document.Content[0]
	}
	if cells := mappingValue(mapping, beamsetting.AutonomyCellsKey); cells != nil && cells.Kind == yaml.MappingNode {
		entries := map[string]any{}
		for name, value := range mappingEntries(cells) {
			entries[name] = value.Value
		}
		fold := planCellFold(entries)
		rewrote = append(rewrote, fold.foldLines("the hub file's")...)
		if fold.changed() {
			applyCellFold(cells, fold)
			if rewritten, err = encodeDocument(&document); err != nil {
				return nil, nil, nil, fmt.Errorf("write the beam config: %w", err)
			}
		}
	}
	if mappingValue(mapping, AutonomyKey) == nil {
		flagged = append(flagged, noLevelSetLine)
	}
	worktreeFlags, _ := flagRetiredValues(worktrees, renamedAutonomyOff())
	flagged = append(flagged, worktreeFlags...)
	flagged = append(flagged, haltsChangesLine, fullChangesLine, operatorStepLine)
	return rewritten, rewrote, flagged, nil
}

// ReinterpretProfileAutonomyTwoLevels renames beam.autonomy's retired off to halts in the bytes of a hub profiles.yaml.
// The values sit in the beam settings of each `<profile>.<recipe>` block.
// It keeps comments and every other key, and returns one rewrote line per replaced value, naming its block.
// The worktrees argument is unused, as the rewrite judges the file alone.
func ReinterpretProfileAutonomyTwoLevels(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	return renameProfileValues(existing, renamedAutonomyOff())
}

// mappingValue returns the value node of key in mapping, nil when mapping is nil or holds no key.
func mappingValue(mapping *yaml.Node, key string) *yaml.Node {
	if mapping == nil {
		return nil
	}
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
	fold := planCellFold(entries)
	for _, name := range slices.Sorted(maps.Keys(fold.set)) {
		pairs = append(pairs, yamlengine.KV{Key: beamsetting.AutonomyCellsKey + "." + name, Value: fold.set[name]})
	}
	for _, name := range fold.unset {
		unset = append(unset, beamsetting.AutonomyCellsKey+"."+name)
	}
	return pairs, unset, fold.foldLines(path)
}
