// askparentcarry.go carries a hub across the change of drift.judge_ask_parent's default to true.
// An explicit false once had a meaning only at the level off, which is gone,
// so each place that holds one drops it once, and a false set after the carry is a choice it keeps.
// It also flags each place that sets drift.judge_interactive to true, which now applies at every level.

package driftengine

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
)

// JudgeAskParentDefaultReinterpretationID names the change of drift.judge_ask_parent's default to true.
// It is the hub base file's change and marks the carry of the board entries' run_settings too.
const JudgeAskParentDefaultReinterpretationID = "drift-judge-ask-parent-default"

// ProfileJudgeAskParentDefaultReinterpretationID names that change for the blocks of the hub's run profiles.
const ProfileJudgeAskParentDefaultReinterpretationID = "profiles-drift-judge-ask-parent-default"

// keyJudgeInteractive is the drift.yaml key that makes the judge a session with the operator in its pane.
const keyJudgeInteractive = "judge_interactive"

// askParentDropped says what the carry of an explicit false did and why.
const askParentDropped = "is dropped, since an explicit false had a meaning only at the level off, which is gone; " +
	"the key now defaults to true, so the judge asks the run's parent and an ask that ends unanswered halts the run; " +
	"to keep the judge from asking, set it to false again"

// judgeInteractiveMeaning says what a true drift.judge_interactive now does.
const judgeInteractiveMeaning = "which now has every Drift judge rule in a session with the operator in its pane at both autonomy levels, " +
	"where halts and full had it rule with the run's parent"

// DropJudgeAskParentFalse carries a hub drift.yaml across the change of drift.judge_ask_parent's default to true.
// A top-level judge_ask_parent: false is removed, other keys and comments kept, and the removal is reported.
// A judge_interactive: true in the file is flagged, and so is one in a told worktree's local file.
// A local file that does not read is flagged and never fails the reinterpretation.
// An absent hub file (nil existing) is read as holding neither key.
func DropJudgeAskParentFalse(existing []byte, worktrees []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	var document yaml.Node
	if err := yaml.Unmarshal(existing, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the drift config: %w", err)
	}
	rewritten = existing
	if document.Kind == yaml.DocumentNode && len(document.Content) > 0 && document.Content[0].Kind == yaml.MappingNode {
		root := document.Content[0]
		if setsTrue(mappingValue(root, keyJudgeInteractive)) {
			flagged = append(flagged, fmt.Sprintf("sets %s: true, %s; way forward: to have the judge rule with the parent, run `lym config drift --set %s=false` from the prime",
				keyName(keyJudgeInteractive), judgeInteractiveMeaning, keyJudgeInteractive))
		}
		if dropFalseKey(root, KeyJudgeAskParent) {
			rewrote = append(rewrote, keyName(KeyJudgeAskParent)+": false "+askParentDropped)
			if rewritten, err = encodeDriftDocument(&document); err != nil {
				return nil, nil, nil, err
			}
		}
	}
	for _, worktree := range worktrees {
		path := configengine.LocalFile(worktree.Anchor, ConfigModule)
		values, err := readLocalValues(path)
		if err != nil {
			flagged = append(flagged, fmt.Sprintf("%s could not be read for %s: %v; way forward: fix the file the error names", path, keyName(keyJudgeInteractive), err))
			continue
		}
		if values[keyJudgeInteractive] == true {
			flagged = append(flagged, fmt.Sprintf("%s sets %s: true, %s; way forward: to have the judge rule with the parent, run `lym config drift --layer local --set %s=false` in that worktree",
				path, keyName(keyJudgeInteractive), judgeInteractiveMeaning, keyJudgeInteractive))
		}
	}
	return rewritten, rewrote, flagged, nil
}

// DropProfileJudgeAskParentFalse removes drift.judge_ask_parent: false from each block of a hub profiles.yaml.
// The value sits in the drift settings of a `<profile>.<recipe>` block.
// It keeps comments and every other key, and returns one rewrote line per removed value, naming its block.
// The worktrees argument is unused, as the rewrite judges the file alone.
func DropProfileJudgeAskParentFalse(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	var document yaml.Node
	if err := yaml.Unmarshal(existing, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the profiles config: %w", err)
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		return existing, nil, nil, nil
	}
	profiles := document.Content[0]
	for i := 0; i+1 < len(profiles.Content); i += 2 {
		recipes := profiles.Content[i+1]
		if recipes.Kind != yaml.MappingNode {
			continue
		}
		for j := 0; j+1 < len(recipes.Content); j += 2 {
			block := recipes.Content[j+1]
			if block.Kind != yaml.MappingNode {
				continue
			}
			settings := mappingValue(block, ConfigModule)
			if settings == nil || settings.Kind != yaml.MappingNode || !dropFalseKey(settings, KeyJudgeAskParent) {
				continue
			}
			rewrote = append(rewrote, fmt.Sprintf("%s.%s %s: false %s", profiles.Content[i].Value, recipes.Content[j].Value, keyName(KeyJudgeAskParent), askParentDropped))
		}
	}
	if len(rewrote) == 0 {
		return existing, nil, nil, nil
	}
	if rewritten, err = encodeDriftDocument(&document); err != nil {
		return nil, nil, nil, err
	}
	return rewritten, rewrote, nil, nil
}

// DropRunSettingsJudgeAskParentFalse removes drift.judge_ask_parent: false from a board entry's run settings.
// It returns the settings and one line when it removed the value; settings with none come back as they were.
func DropRunSettingsJudgeAskParentFalse(settings map[string]any) (map[string]any, []string) {
	drift, isMapping := settings[ConfigModule].(map[string]any)
	if !isMapping || drift[KeyJudgeAskParent] != false {
		return settings, nil
	}
	delete(drift, KeyJudgeAskParent)
	if len(drift) == 0 {
		delete(settings, ConfigModule)
	}
	return settings, []string{keyName(KeyJudgeAskParent) + ": false " + askParentDropped}
}

// CarryJudgeAskParentDefault removes drift.judge_ask_parent: false from the local drift files of the told worktrees.
// The local layer is untracked, so each machine of a hub carries its own.
// It leaves the prime's local file as it is and flags it with the command that removes the value there.
// It returns one line per file rewritten, and flags a file it cannot read or rewrite with the way forward.
func CarryJudgeAskParentDefault(worktrees []configengine.HubWorktree) (carried, flagged []string) {
	for _, worktree := range worktrees {
		path := configengine.LocalFile(worktree.Anchor, ConfigModule)
		values, err := readLocalValues(path)
		if err != nil {
			flagged = append(flagged, fmt.Sprintf("%s could not be read for %s: %v; way forward: fix the file the error names", path, keyName(KeyJudgeAskParent), err))
			continue
		}
		if values[KeyJudgeAskParent] != false {
			continue
		}
		unset := fmt.Sprintf("lym config drift --layer local --unset %s", KeyJudgeAskParent)
		if worktree.Main {
			flagged = append(flagged, fmt.Sprintf("%s sets %s: false, which the carry leaves in the prime; it now keeps the judge from asking the run's parent at both autonomy levels; way forward: to let it ask, run `%s` in the prime",
				path, keyName(KeyJudgeAskParent), unset))
			continue
		}
		if err := configengine.Unset(configengine.Dirs{Anchor: worktree.Anchor}, ConfigSpec(), configengine.LayerLocal, []string{KeyJudgeAskParent}); err != nil {
			flagged = append(flagged, fmt.Sprintf("%s could not be rewritten: %v; way forward: run `%s` in the worktree %s", path, err, unset, worktree.Name))
			continue
		}
		carried = append(carried, path+" "+keyName(KeyJudgeAskParent)+": false "+askParentDropped)
	}
	return carried, flagged
}

// readLocalValues returns the top-level values of the YAML file at path, and none for an absent file.
func readLocalValues(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var values map[string]any
	if err := yaml.Unmarshal(data, &values); err != nil {
		return nil, err
	}
	return values, nil
}

// setsTrue reports whether node is the YAML boolean true.
func setsTrue(node *yaml.Node) bool {
	var value bool
	return node != nil && node.Kind == yaml.ScalarNode && node.Decode(&value) == nil && value
}

// dropFalseKey removes key from mapping when it holds the YAML boolean false, and reports whether it did.
func dropFalseKey(mapping *yaml.Node, key string) bool {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		value := mapping.Content[i+1]
		var set bool
		if mapping.Content[i].Value != key || value.Kind != yaml.ScalarNode || value.Decode(&set) != nil || set {
			continue
		}
		mapping.Content = slices.Delete(mapping.Content, i, i+2)
		return true
	}
	return false
}

// encodeDriftDocument returns the YAML bytes of document, indented by two spaces.
func encodeDriftDocument(document *yaml.Node) ([]byte, error) {
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(document); err != nil {
		return nil, fmt.Errorf("write the drift config: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return nil, fmt.Errorf("write the drift config: %w", err)
	}
	return out.Bytes(), nil
}
