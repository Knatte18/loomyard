// accountrename.go renames the account values an older build wrote to the forms they read as:
// default to auto, and an account number from 1 to 26 to the letter at that position.
// It also lists the letters those renames write, so the hub's letter list can take them first.

package dobbyengine

import (
	"fmt"
	"slices"
	"strconv"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
)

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

// AccountLetterList is the hub's claude.account_letters, empty while the hub sets none.
type AccountLetterList []string

// Holds reports whether letter is one of the hub's letters: any letter while the hub sets no list.
func (l AccountLetterList) Holds(letter string) bool {
	return len(l) == 0 || slices.Contains(l, letter)
}

// accountKeys returns the beam.yaml keys whose values name an account.
func accountKeys() []string {
	return []string{AccountKey, TaskAccountKey}
}

// legacyAccountRename reads an account value an older build wrote and returns what it is renamed to.
// old is the value as text: a YAML integer reads in plain decimal.
// default renames to auto with no letter, and a number from 1 to 26 to the letter at that position.
// Any other value reports false and stays as it is, a number above 26 included, since it has no letter.
func legacyAccountRename(value any) (old, replacement, letter string, renamed bool) {
	old, isText := value.(string)
	if number, isInt := value.(int); isInt {
		old, isText = strconv.Itoa(number), true
	}
	if !isText {
		return "", "", "", false
	}
	if old == beamsetting.AccountLegacyDefault {
		return old, beamsetting.AccountAuto, "", true
	}
	if letter, form := beamsetting.ReadAccount(old); form == beamsetting.AccountFormLegacyNumber {
		return old, letter, letter, true
	}
	return "", "", "", false
}

// RenameEntryAccount renames an older build's value in a board entry's account field.
// It returns the value the field holds after the rename and one line naming the rename, or account and no line.
// held reports a legacy account number whose letter letters lacks: it stays until the list takes that letter.
// With holdNumbers every legacy number is held, whatever letters lists, while default is still renamed.
// A caller sets it when letters is not the committed list.
func RenameEntryAccount(account string, letters AccountLetterList, holdNumbers bool) (renamedTo, line string, held bool) {
	old, replacement, letter, renamed := legacyAccountRename(account)
	if !renamed {
		return account, "", false
	}
	if letter != "" && (holdNumbers || !letters.Holds(letter)) {
		return account, "", true
	}
	return replacement, rewriteLine(AccountKey, old, replacement), false
}

// RenamedAccountLetters returns each letter a rename of a legacy account number writes, sorted and without repeats.
// It reads the account field of every entry of the board at boardDir,
// and the beam.account and beam.task_account of each told worktree's own worktree file.
// A worktree whose beam.yaml cannot be read is passed over, since its rename fails on the same read.
// The error is set only when the board cannot be read.
func RenamedAccountLetters(boardDir string, worktrees []configengine.HubWorktree) ([]string, error) {
	tasks, err := boardengine.ReadTasks(boardDir)
	if err != nil {
		return nil, fmt.Errorf("read the account fields of the board in %s: %w", boardDir, err)
	}
	var letters []string
	for _, task := range tasks {
		if _, _, letter, renamed := legacyAccountRename(task.Account); renamed && letter != "" {
			letters = append(letters, letter)
		}
	}
	for _, worktree := range worktrees {
		values, err := layerValues(configengine.Dirs{Anchor: worktree.Anchor}, configengine.LayerWorktree)
		if err != nil {
			continue
		}
		for _, key := range accountKeys() {
			if _, _, letter, renamed := legacyAccountRename(values[key]); renamed && letter != "" {
				letters = append(letters, letter)
			}
		}
	}
	slices.Sort(letters)
	return slices.Compact(letters), nil
}
