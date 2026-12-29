// reinterpret.go names the renamed beam values and what each now reads.
// It rewrites them in beam.yaml files, run profiles and a board entry's run settings.
// It flags those it leaves in a worktree's files.

package dobbyengine

import (
	"bytes"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strconv"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// The beam.pull_request values the mode names replaced.
const (
	renamedPullRequestOn    = "on"
	renamedPullRequestMerge = "merge"
)

// renamedModes maps each renamed beam.pull_request value to the value that now means the same.
func renamedModes() map[string]map[string]string {
	return map[string]map[string]string{
		PullRequestKey: {renamedPullRequestOn: PullRequestReview, renamedPullRequestMerge: PullRequestTrail},
	}
}

// renamedAutonomyUnattended maps beam.autonomy's unattended to the level that now means the same.
func renamedAutonomyUnattended() map[string]map[string]string {
	return map[string]map[string]string{
		AutonomyKey: {"unattended": beamsetting.AutonomyOn},
	}
}

// renamedAutonomyBooleans maps each beam.autonomy boolean, as its text, to the level that now stands in for it.
// false once meant an earlier level off, which gave the orch fewer steps than the current one.
func renamedAutonomyBooleans() map[string]map[string]string {
	return map[string]map[string]string{
		AutonomyKey: {"false": beamsetting.AutonomyOff, "true": beamsetting.AutonomyOff},
	}
}

// CarryAutonomyLevels renames beam.autonomy's false, true and halts to off and its full to on.
// It rewrites the local beam.yaml files of the told worktrees, and returns one line per file rewritten.
// A boolean in a file is carried as the text of one is.
// In the prime's local file it rewrites a halts or a full, and leaves a boolean as it is.
// Every boolean that still decides a worktree's value is flagged.
// The prime's local value is flagged with the way forward.
// A value in a worktree's own file is flagged as rewritten by the reconcile walk of that worktree.
// A file it cannot rewrite is flagged with the command that sets the new level there.
// A failed read is flagged too.
func CarryAutonomyLevels(worktrees []configengine.HubWorktree) (carried, flagged []string) {
	carried, flagged = rewriteLocalAutonomy(worktrees, renamedAutonomyNames())
	pairs := slices.DeleteFunc(slices.Clone(worktrees), func(worktree configengine.HubWorktree) bool { return worktree.Main })
	carriedBooleans, flaggedBooleans := rewriteLocalAutonomy(pairs, renamedAutonomyBooleans())
	return append(carried, carriedBooleans...), slices.Concat(flagged, flaggedBooleans, flagRetiredValues(worktrees, renamedAutonomyBooleans()))
}

// rewriteLocalAutonomy renames each beam.autonomy value renames maps in the local beam.yaml files of the told worktrees.
// It returns one line per file rewritten, and one with the way forward per file that cannot be rewritten.
// A file that does not read is passed over.
func rewriteLocalAutonomy(worktrees []configengine.HubWorktree, renames map[string]map[string]string) (carried, flagged []string) {
	for _, worktree := range worktrees {
		dirs := configengine.Dirs{Anchor: worktree.Anchor}
		localFile := configengine.LocalFile(worktree.Anchor, beamsetting.Module)
		value, path, _, err := ownTaskSetting(dirs, AutonomyKey)
		if err != nil || path != localFile {
			continue
		}
		text, isText := renamedText(value)
		replacement, renamed := renames[AutonomyKey][text]
		if !isText || !renamed {
			continue
		}
		pairs := []yamlengine.KV{{Key: AutonomyKey, Value: replacement}}
		if err := configengine.Set(dirs, ConfigSpec(), configengine.LayerLocal, pairs); err != nil {
			flagged = append(flagged, fmt.Sprintf("%s could not be rewritten: %v; way forward: run `%s --set %s=%s` in %s",
				localFile, err, beamSetCommand(true), AutonomyKey, replacement, worktreeLabel(worktree)))
			continue
		}
		carried = append(carried, localFile+" "+rewriteLine(AutonomyKey, text, replacement))
	}
	return carried, flagged
}

// renamedText returns the text a value is matched as against the renamed values of a key.
// A string is its own text and a boolean is "true" or "false", so a YAML or JSON boolean matches as its text does.
// Any other value has none, and the second result is false.
func renamedText(value any) (string, bool) {
	switch typed := value.(type) {
	case string:
		return typed, true
	case bool:
		return strconv.FormatBool(typed), true
	}
	return "", false
}

// renameProfileValues replaces each value renames maps in the beam settings of each block of a hub profiles.yaml.
// renames maps a key to its renamed values, each to the value that now means the same.
// It keeps comments and every other key, and returns one rewrote line per replaced value, naming its block.
// A file with no renamed value is returned unchanged, and nothing is ever flagged.
func renameProfileValues(existing []byte, renames map[string]map[string]string) (rewritten []byte, rewrote, flagged []string, err error) {
	var document yaml.Node
	if err := yaml.Unmarshal(existing, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the profiles config: %w", err)
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 {
		return existing, nil, nil, nil
	}
	for profile, recipes := range mappingEntries(document.Content[0]) {
		for recipe, block := range mappingEntries(recipes) {
			for module, settings := range mappingEntries(block) {
				if module != beamsetting.Module {
					continue
				}
				for key, value := range mappingEntries(settings) {
					replacement, renamed := renames[key][value.Value]
					if value.Kind != yaml.ScalarNode || !renamed {
						continue
					}
					rewrote = append(rewrote, profile+"."+recipe+" "+rewriteLine(key, value.Value, replacement))
					setString(value, replacement)
				}
			}
		}
	}
	if len(rewrote) == 0 {
		return existing, nil, nil, nil
	}
	rewritten, err = encodeDocument(&document)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("write the profiles config: %w", err)
	}
	return rewritten, rewrote, nil, nil
}

// mappingEntries yields each key and value node of node in order, and nothing when node is no mapping.
func mappingEntries(node *yaml.Node) iter.Seq2[string, *yaml.Node] {
	return func(yield func(string, *yaml.Node) bool) {
		if node.Kind != yaml.MappingNode {
			return
		}
		for i := 0; i+1 < len(node.Content); i += 2 {
			if !yield(node.Content[i].Value, node.Content[i+1]) {
				return
			}
		}
	}
}

// setString makes the scalar node hold text as a quoted string.
func setString(node *yaml.Node, text string) {
	node.Value = text
	node.Tag = "!!str"
	node.Style = yaml.DoubleQuotedStyle
}

// encodeDocument returns the YAML bytes of document, indented by two spaces.
func encodeDocument(document *yaml.Node) ([]byte, error) {
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(document); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// renamedValues lists every renaming of a per-task value, each mapping a key to its renamed values,
// and each of those to the value that now means the same.
func renamedValues() []map[string]map[string]string {
	return []map[string]map[string]string{renamedModes(), renamedAutonomyUnattended(), renamedAutonomyBooleans(), renamedAutonomyNames()}
}

// layerValues returns the top-level values of beam.yaml's one layer file under dirs, nil when that file is absent.
func layerValues(dirs configengine.Dirs, layer configengine.Layer) (map[string]any, error) {
	layers, err := configengine.Layers(dirs, ConfigSpec())
	if err != nil {
		return nil, err
	}
	for _, doc := range layers {
		if doc.Layer != layer {
			continue
		}
		var values map[string]any
		if err := yaml.Unmarshal(doc.Bytes, &values); err != nil {
			return nil, configengine.MarkInvalid(fmt.Errorf("config file %s: %w", doc.Path, err))
		}
		return values, nil
	}
	return nil, nil
}

// RenameWorktreeValues rewrites each renamed per-task value that the worktree file of the worktree at anchor holds.
// The new value is the one that now means the same, and every other key of the file is kept.
// That file is tracked with the worktree's records.
// Its beam.autonomy_cells entries of retired rows and level names are folded too.
// They wait until the hub's own beam.yaml is carried to the current level names.
// An entry at off goes only from an unmarked file that still holds one of these:
// a retired beam.autonomy value, or an earlier level name.
// A call that renames beam.autonomy in such a file drops those entries at once.
// Rewriting the rewritten file again changes nothing.
// A once-per-hub or once-per-machine marker must not guard this call, since one would pass over a worktree.
// boardDir is the hub's Bolt checkout, whose default file the worktree file stacks over.
// It returns one line per value rewritten or cell folded, naming the file.
// An absent file, or one with no renamed value or retired cell, is left as it is.
func RenameWorktreeValues(boardDir, anchor string) (lines []string, err error) {
	values, err := layerValues(configengine.Dirs{Anchor: anchor}, configengine.LayerWorktree)
	if err != nil {
		return nil, err
	}
	path := configengine.ConfigFile(anchor, ConfigSpec().Name)
	var pairs []yamlengine.KV
	renamesAutonomy := false
	for _, renames := range renamedValues() {
		for _, key := range slices.Sorted(maps.Keys(renames)) {
			text, isText := renamedText(values[key])
			replacement, renamed := renames[key][text]
			if !isText || !renamed {
				continue
			}
			pairs = append(pairs, yamlengine.KV{Key: key, Value: replacement})
			lines = append(lines, path+" "+rewriteLine(key, text, replacement))
			renamesAutonomy = renamesAutonomy || key == AutonomyKey
		}
	}
	var cellUnset []string
	switch {
	case cellNamesMarked(configengine.ConfigFile(boardDir, ConfigSpec().Name)):
		cellPairs, unset, cellLines := foldWorktreeCells(values, path)
		pairs = append(pairs, cellPairs...)
		lines = append(lines, cellLines...)
		cellUnset = unset
	case renamesAutonomy && !usesCurrentCellNames(path, values):
		// The rename removes the sign that these entries are of the earlier level, so they cannot wait for the fold.
		unset, cellLines := foldEarlierOffCells(values, path)
		lines = append(lines, cellLines...)
		cellUnset = unset
	}
	if len(pairs) == 0 && len(cellUnset) == 0 {
		return lines, nil
	}
	dirs := configengine.Dirs{Anchor: anchor, Board: boardDir}
	// One write: a file that lost its old cell names and never got the new ones could not be carried again.
	if err := configengine.UnsetAndSet(dirs, ConfigSpec(), configengine.LayerWorktree, cellUnset, pairs); err != nil {
		return nil, fmt.Errorf("rewrite the retired beam values in %s: %w", path, err)
	}
	return lines, nil
}

// RenameRunSettingsValues replaces a renamed beam.pull_request or beam.autonomy value in run settings.
// It looks in the beam settings of a board entry's run_settings.
// The replacement is the value that now means the same.
// A beam.pull_request of merge-in has no replacement and is deleted.
// A beam's merge task gets merge-in with no value set.
// It changes settings in place and returns it, with one line per replaced or deleted value.
// Settings with none come back as they were, with no line.
func RenameRunSettingsValues(settings map[string]any) (map[string]any, []string) {
	beam, isMapping := settings[beamsetting.Module].(map[string]any)
	if !isMapping {
		return settings, nil
	}
	var lines []string
	for _, renames := range renamedValues() {
		for key, replacements := range renames {
			value, _ := renamedText(beam[key])
			replacement, renamed := replacements[value]
			if !renamed {
				continue
			}
			beam[key] = replacement
			lines = append(lines, rewriteLine(key, value, replacement))
		}
	}
	if beam[PullRequestKey] == PullRequestMergeIn {
		delete(beam, PullRequestKey)
		lines = append(lines, fmt.Sprintf("%s: %s is dropped, since the per-task lookup answers it for a beam's merge task itself", keyName(PullRequestKey), PullRequestMergeIn))
	}
	return settings, lines
}

// rewriteHubFile replaces each value of the hub's beam.yaml bytes that replacements maps.
// It keeps comments and every other key.
// replacements maps a key to its replaced values, each to the value that stands in for it.
// rewrote has one line per replaced value.
// A file with no replaced value comes back as it was.
func rewriteHubFile(existing []byte, replacements map[string]map[string]string) (rewritten []byte, rewrote []string, err error) {
	var document yaml.Node
	if err := yaml.Unmarshal(existing, &document); err != nil {
		return nil, nil, fmt.Errorf("parse the beam config: %w", err)
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		return existing, nil, nil
	}
	mapping := document.Content[0]
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		key, value := mapping.Content[i].Value, mapping.Content[i+1]
		replacement, retired := replacements[key][value.Value]
		if value.Kind != yaml.ScalarNode || !retired {
			continue
		}
		rewrote = append(rewrote, rewriteLine(key, value.Value, replacement))
		setString(value, replacement)
	}
	if len(rewrote) == 0 {
		return existing, nil, nil
	}
	rewritten, err = encodeDocument(&document)
	if err != nil {
		return nil, nil, fmt.Errorf("write the beam config: %w", err)
	}
	return rewritten, rewrote, nil
}

// worktreeLabel names a worktree in a way forward: the prime, or the worktree called by its name.
func worktreeLabel(worktree configengine.HubWorktree) string {
	if worktree.Main {
		return "the prime"
	}
	return "the worktree " + worktree.Name
}

// flagRetiredValues returns one line for each worktree whose own beam.yaml files set a beam.autonomy replacements maps.
// A value in a worktree's local file is flagged with the way forward.
// One in its own file is flagged as rewritten by the reconcile walk of that worktree, with no way forward.
// A worktree whose files cannot be read gives one line naming the failure, and the rest are still read.
func flagRetiredValues(worktrees []configengine.HubWorktree, replacements map[string]map[string]string) (flagged []string) {
	for _, worktree := range worktrees {
		label := worktreeLabel(worktree)
		value, path, _, err := ownTaskSetting(configengine.Dirs{Anchor: worktree.Anchor}, AutonomyKey)
		if err != nil {
			flagged = append(flagged, fmt.Sprintf("the beam.yaml files of %s could not be read: %v; way forward: fix the file the error names", label, err))
			continue
		}
		text, isText := renamedText(value)
		replacement, retired := replacements[AutonomyKey][text]
		if !isText || !retired {
			continue
		}
		if path != configengine.LocalFile(worktree.Anchor, beamsetting.Module) {
			flagged = append(flagged, fmt.Sprintf("%s sets %s: %s, which is retired; the reconcile walk of %s rewrites it to %s and commits the file",
				path, keyName(AutonomyKey), text, label, replacement))
			continue
		}
		flagged = append(flagged, fmt.Sprintf("%s sets %s: %s, which is retired, so beam.yaml stops loading there; way forward: run `%s --set %s=%s` in %s, which keeps what it meant",
			path, keyName(AutonomyKey), text, beamSetCommand(true), AutonomyKey, replacement, label))
	}
	return flagged
}

// rewriteLine returns the line that reports a retired value of key as replaced.
func rewriteLine(key, retired, replacement string) string {
	return fmt.Sprintf("%s: %s is retired; it now reads %s, %s", keyName(key), retired, replacement, retiredMeaning(key, retired))
}

// retiredMeaning says what the replacement of the retired value of key does for the hub.
func retiredMeaning(key, retired string) string {
	switch {
	case key == PullRequestKey && retired == renamedPullRequestOn:
		return "which keeps what on meant, except that the review now ends only on the operator's word whatever " +
			keyName(AutonomyKey) + " says, since no parent review ends it"
	case key == AutonomyKey && retired == "false":
		return autonomyOffWidening
	default:
		return "which keeps what it meant"
	}
}
