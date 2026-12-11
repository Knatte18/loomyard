// accountletters.go checks a hub-wide write of the hub's account letter list against every place that names a letter:
// each board entry's account field and the prime's and each beam's own beam.yaml on this machine.

package hubgeom

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// HubConfigChecks returns, by config module, the check a hub-wide write of that module runs over the board directory.
// A write that leaves the check failing with a new error is undone, as one the module's loader refuses.
func HubConfigChecks() map[string]func(boardDir string) error {
	return map[string]func(string) error{beamsetting.AccountLettersModule: checkAccountLetterList}
}

// namedLetter is one account letter a place of the hub names.
type namedLetter struct {
	// letter is the account letter.
	letter string
	// place names where it is set: a board entry's account field or a beam.yaml.
	place string
}

// checkAccountLetterList refuses the hub's account letter list while it lacks a letter a place of the hub names.
// The places are every board entry's account field and, on this machine, the prime's and each beam's own beam.yaml.
// Only a value written as a letter counts; auto, an older build's default and its legacy account number do not.
// A hub that sets no list passes, and so does one where no engine keeps accounts.
func checkAccountLetterList(boardDir string) error {
	keeper, ok := shuttleengines.AccountKeeper(configengine.Dirs{Board: boardDir}, shuttleengine.Worktree{})
	if !ok {
		return nil
	}
	letters, listed, err := keeper.HubLetters()
	if err != nil || !listed {
		return err
	}
	named, err := namedAccountLetters(boardDir)
	if err != nil {
		return err
	}
	return checkNamedLetters(letters, named)
}

// checkNamedLetters refuses the hub's letter list letters while it lacks a letter of named, naming each such place.
func checkNamedLetters(letters []string, named []namedLetter) error {
	var missing []string
	for _, name := range named {
		if !slices.Contains(letters, name.letter) {
			missing = append(missing, fmt.Sprintf("%s in %s", name.letter, name.place))
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("%s holds %s, but the hub names letters it lacks: %s; way forward: keep those letters in the list, or move each of those places to a listed letter or %s first",
		configengine.KeyName(beamsetting.AccountLettersModule, beamsetting.AccountLettersKey), strings.Join(letters, ", "), strings.Join(missing, "; "), beamsetting.AccountAuto)
}

// namedAccountLetters returns every letter, written as a letter, that the hub whose board directory is boardDir names.
// It reads each board entry's account field, then the prime's and each beam's own beam.yaml on this machine.
// The prime's own beam.yaml is the Bolt checkout's, its tracked config.
func namedAccountLetters(boardDir string) ([]namedLetter, error) {
	tasks, err := boardengine.ReadTasks(boardDir)
	if err != nil {
		return nil, err
	}
	var named []namedLetter
	anchors := map[string]string{}
	for _, task := range tasks {
		if letter, form := beamsetting.ReadAccount(task.Account); form == beamsetting.AccountFormLetter {
			named = append(named, namedLetter{letter: letter, place: fmt.Sprintf("the account of the board entry %q", task.Slug)})
		}
		if task.Kind == boardengine.KindProject && task.Beam {
			anchors[task.Slug] = ""
		}
	}
	prime, err := primeOfBoard(boardDir)
	if err != nil {
		return nil, err
	}
	beams := make([]string, 0, len(anchors))
	for slug := range anchors {
		beams = append(beams, slug)
	}
	slices.Sort(beams)
	places := []configengine.Dirs{OwnSettingDirs(prime)}
	for _, slug := range beams {
		anchor, present, err := worktreeAnchor(prime, slug)
		if err != nil {
			return nil, err
		}
		if present {
			places = append(places, configengine.Dirs{Anchor: anchor})
		}
	}
	for _, place := range places {
		value, path, set, err := configengine.TopLevelValue(place, dobbyengine.ConfigSpec(), dobbyengine.AccountKey)
		if err != nil {
			return nil, fmt.Errorf("hubgeom: read %s's own %s: %w", place.Anchor, dobbyengine.AccountKey, err)
		}
		text, isText := value.(string)
		if !set || !isText {
			continue
		}
		if letter, form := beamsetting.ReadAccount(text); form == beamsetting.AccountFormLetter {
			named = append(named, namedLetter{letter: letter, place: path})
		}
	}
	return named, nil
}
