// accountletters.go reads the hub's account letter list from its default layer.
// It widens the list by the letters the walk renames an older build's account numbers to.

package hubreconcile

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// accountLettersKeyName is the full name of the hub's account letter list.
var accountLettersKeyName = configengine.KeyName(beamsetting.AccountLettersModule, beamsetting.AccountLettersKey)

// accountLettersSpec returns the layered-load spec of the config module that holds the hub's account letter list.
func accountLettersSpec() configengine.Spec {
	module, registered := configreg.Lookup(beamsetting.AccountLettersModule)
	if !registered {
		panic("hubreconcile: no config module " + beamsetting.AccountLettersModule + " is registered to hold " + accountLettersKeyName)
	}
	return module.Spec()
}

// hubAccountLetters returns the account letter list the default layer of the hub at boardDir holds.
// The list is empty while the hub sets none.
// A value that is no list of text is refused, naming the file and the way forward.
func hubAccountLetters(boardDir string) (dobbyengine.AccountLetterList, error) {
	value, path, set, err := configengine.TopLevelValue(configengine.Dirs{Board: boardDir}, accountLettersSpec(), beamsetting.AccountLettersKey)
	if err != nil || !set || value == nil {
		return nil, err
	}
	refusal := fmt.Errorf("%s sets %s to %v, which is no list of letters; way forward: list each letter once with `lym config %s --layer default --set '%s=[A, B]'` from the prime",
		path, accountLettersKeyName, value, beamsetting.AccountLettersModule, beamsetting.AccountLettersKey)
	items, isList := value.([]any)
	if !isList {
		return nil, refusal
	}
	letters := make(dobbyengine.AccountLetterList, 0, len(items))
	for _, item := range items {
		letter, isText := item.(string)
		if !isText {
			return nil, refusal
		}
		letters = append(letters, letter)
	}
	return letters, nil
}

// accountLettersForRename returns the account letter list the walk judges a rename of an older build's account number by.
// holdNumbers reports that the board file holding the list has uncommitted changes.
// The list on disk may then differ from the one other machines read, so no number is to be renamed.
func accountLettersForRename(boardDir string) (letters dobbyengine.AccountLetterList, holdNumbers bool, err error) {
	letters, err = hubAccountLetters(boardDir)
	if err != nil {
		return nil, false, err
	}
	holdNumbers, err = fabricengine.NewBolt(boardDir).FileUncommitted(configengine.ConfigFileRel(beamsetting.AccountLettersModule))
	if err != nil {
		return nil, false, fmt.Errorf("check the file holding %s for uncommitted changes: %w", accountLettersKeyName, err)
	}
	return letters, holdNumbers, nil
}

// addRenamedAccountLetters adds to the hub's account letter list every letter the walk's renames write that it lacks.
// Those renames turn an older build's account number into the letter at that position.
// They cover a board entry's account field and a walked worktree's own beam.yaml.
// A hub that sets no list is left as it is, since every letter is then the hub's.
// It writes the list into the default layer at boardDir.
// It returns that file board-relative and one line naming the letters added.
// With none to add, it returns neither.
func addRenamedAccountLetters(boardDir string, worktrees []fabriclayout.CodeWorktree) (written, lines []string, err error) {
	letters, err := hubAccountLetters(boardDir)
	if err != nil || len(letters) == 0 {
		return nil, nil, err
	}
	renamed, err := dobbyengine.RenamedAccountLetters(boardDir, hubWorktrees(worktrees))
	if err != nil {
		return nil, nil, err
	}
	var missing []string
	for _, letter := range renamed {
		if !letters.Holds(letter) {
			missing = append(missing, letter)
		}
	}
	if len(missing) == 0 {
		return nil, nil, nil
	}
	widened := append(slices.Clone([]string(letters)), missing...)
	pair := yamlengine.KV{Key: beamsetting.AccountLettersKey, Value: "[" + strings.Join(widened, ", ") + "]"}
	if _, err := configengine.Set(configengine.Dirs{Board: boardDir}, accountLettersSpec(), configengine.LayerDefault, []yamlengine.KV{pair}); err != nil {
		return nil, nil, fmt.Errorf("add %s to %s: %w", strings.Join(missing, ", "), accountLettersKeyName, err)
	}
	line := fmt.Sprintf("%s.yaml %s: added %s, the letters the walk renames an older build's account numbers to", beamsetting.AccountLettersModule, accountLettersKeyName, strings.Join(missing, ", "))
	return []string{configengine.ConfigFileRel(beamsetting.AccountLettersModule)}, []string{line}, nil
}
