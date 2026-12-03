// accountletters.go reads the hub's account letters and this machine's map of letters to account numbers.
// It resolves an account setting value, auto or a letter, to the letter and the account number it runs under.

package claudeengine

import (
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
)

const (
	// accountLettersKey is the claude.yaml key of the hub's list of account letters.
	accountLettersKey = beamsetting.AccountLettersKey
	// accountNumbersKey is the claude.yaml key of this machine's map of account letters to account numbers.
	accountNumbersKey = "account_numbers"
)

// accountLettersKeyName is the full name of the hub's list of account letters.
var accountLettersKeyName = keyName(accountLettersKey)

// letterMap is the hub's account letters as this machine maps them to account numbers.
type letterMap struct {
	// listed is the hub's list of account letters, nil while the hub sets none.
	listed []string
	// numbers maps each letter this machine maps to its account number.
	numbers map[string]int
}

// newLetterMap returns the letter map claude holds.
func newLetterMap(claude Config) letterMap {
	letters := letterMap{numbers: claude.AccountNumbers}
	if len(claude.AccountLetters) > 0 {
		letters.listed = claude.AccountLetters
	}
	return letters
}

// letterMap returns the hub's letters as this machine maps them.
// An engine told no config directories reads no list and no map, so every letter maps to its position.
func (c *Claude) letterMap() (letterMap, error) {
	if c.dirs.Board == "" && c.dirs.Anchor == "" {
		return letterMap{}, nil
	}
	claude, err := loadConfigOrRefuse(c.dirs)
	if err != nil {
		return letterMap{}, err
	}
	return newLetterMap(claude), nil
}

// accountContext returns the accounts this machine registers, in ascending number, and the hub's letter map.
func (c *Claude) accountContext() ([]numberedAccount, letterMap, error) {
	letters, err := c.letterMap()
	if err != nil {
		return nil, letterMap{}, err
	}
	accounts, err := c.registeredAccounts()
	if err != nil {
		return nil, letterMap{}, err
	}
	return accounts, letters, nil
}

// number returns the account number letter maps to: its entry in the machine's map, or else its position, A as 1.
func (m letterMap) number(letter string) int {
	if number, mapped := m.numbers[letter]; mapped {
		return number
	}
	position, _ := beamsetting.AccountLetterPosition(letter)
	return position
}

// isListed reports whether letter is one of the hub's: any letter while the hub sets no list.
func (m letterMap) isListed(letter string) bool {
	return m.listed == nil || slices.Contains(m.listed, letter)
}

// hubLetters returns the hub's letters in alphabetical order.
// They are the hub's list while it sets one, and otherwise every letter whose number accounts holds.
func (m letterMap) hubLetters(accounts []numberedAccount) []string {
	if m.listed != nil {
		letters := slices.Clone(m.listed)
		slices.Sort(letters)
		return slices.Compact(letters)
	}
	var letters []string
	for _, letter := range beamsetting.AccountLetters() {
		if _, registered := findAccount(accounts, m.number(letter)); registered {
			letters = append(letters, letter)
		}
	}
	return letters
}

// lettersOf returns the letters of hub that map to number, in the order hub holds them.
func (m letterMap) lettersOf(number int, hub []string) []string {
	var letters []string
	for _, letter := range hub {
		if m.number(letter) == number {
			letters = append(letters, letter)
		}
	}
	return letters
}

// lettersNow returns the hub letters that map to number now, in alphabetical order.
// It reads the machine's registry only while the hub sets no list, since the hub's letters then follow it.
func (c *Claude) lettersNow(number int) ([]string, error) {
	letters, err := c.letterMap()
	if err != nil {
		return nil, err
	}
	var accounts []numberedAccount
	if letters.listed == nil {
		if accounts, err = c.registeredAccounts(); err != nil {
			return nil, err
		}
	}
	return letters.lettersOf(number, letters.hubLetters(accounts)), nil
}

// hubCandidates returns the accounts of accounts that one of the hub's letters maps to, in ascending number.
// It also returns, by number, the first hub letter in alphabetical order that maps to each.
func (m letterMap) hubCandidates(accounts []numberedAccount) ([]numberedAccount, map[int]string) {
	letterOf := map[int]string{}
	for _, letter := range m.hubLetters(accounts) {
		if _, seen := letterOf[m.number(letter)]; !seen {
			letterOf[m.number(letter)] = letter
		}
	}
	var candidates []numberedAccount
	for _, account := range accounts {
		if _, lettered := letterOf[account.number]; lettered {
			candidates = append(candidates, account)
		}
	}
	return candidates, letterOf
}

// hubLettersText names the hub's letters with the number each maps to, and the registered numbers, for a refusal.
func (m letterMap) hubLettersText(accounts []numberedAccount) string {
	hub := m.hubLetters(accounts)
	if len(hub) == 0 {
		return "the hub has no letter whose account number this machine registers; " + registeredNumbersText(accounts)
	}
	mapped := make([]string, 0, len(hub))
	for _, letter := range hub {
		mapped = append(mapped, fmt.Sprintf("%s on %d", letter, m.number(letter)))
	}
	return "the hub's letters map to " + strings.Join(mapped, ", ") + "; " + registeredNumbersText(accounts)
}

// accountChoice is an account setting value as read: auto, or a letter and the account number this machine maps it to.
type accountChoice struct {
	// auto reports that the value lets the engine pick; letter and number are then empty.
	auto bool
	// letter is the hub letter the value names.
	letter string
	// number is the account number this machine maps letter to.
	number int
}

// readChoice reads the account setting value.
// auto and the legacy default read as auto.
// A letter, or a legacy number from 1 to 26 read as its letter, maps through the machine's map.
// A legacy number counts as listed even while the hub's list lacks its letter.
// A value in no form, a number above 26 and a letter written as a letter that the hub's list lacks are refused.
func (m letterMap) readChoice(value string) (accountChoice, error) {
	letter, form := beamsetting.ReadAccount(value)
	switch form {
	case beamsetting.AccountFormAuto:
		return accountChoice{auto: true}, nil
	case beamsetting.AccountFormInvalid:
		return accountChoice{}, fmt.Errorf("account %q is none of %s; way forward: name %s or a letter of %s",
			value, beamsetting.AccountFormsText, beamsetting.AccountAuto, accountLettersKeyName)
	case beamsetting.AccountFormUnlettered:
		return accountChoice{}, fmt.Errorf("account %q is an account number above 26, which has no letter in %s; way forward: name %s or a letter of %s instead",
			value, accountLettersKeyName, beamsetting.AccountAuto, accountLettersKeyName)
	case beamsetting.AccountFormLetter:
		if !m.isListed(letter) {
			return accountChoice{}, m.unlistedRefusal(letter)
		}
	}
	return accountChoice{letter: letter, number: m.number(letter)}, nil
}

// unlistedRefusal refuses letter, which the hub's list lacks, naming the list and the command that adds it.
func (m letterMap) unlistedRefusal(letter string) error {
	widened := append(slices.Clone(m.listed), letter)
	slices.Sort(widened)
	return fmt.Errorf("account %s is not in the hub's %s, which holds %s; way forward: add it from the prime with `lym config claude --layer default --set '%s=[%s]'`, or name a listed letter or %s",
		letter, accountLettersKeyName, strings.Join(m.listed, ", "), beamsetting.AccountLettersKey, strings.Join(widened, ", "), beamsetting.AccountAuto)
}

// mapWayForward names the way forward that maps letter to another account number on this machine.
func mapWayForward(letter string) string {
	return fmt.Sprintf("map %s to a registered number in %s with `lym config claude --layer machine --set '%s={%s: <n>}'` from the prime, which sets the whole map",
		letter, keyName(accountNumbersKey), accountNumbersKey, letter)
}

// checkAccountLetterKeys refuses an entry of claude.account_letters that is no single upper-case letter or repeats one.
// It also refuses an entry of claude.account_numbers whose key is no such letter or whose number is not positive.
func checkAccountLetterKeys(claude Config) error {
	seen := map[string]bool{}
	for _, letter := range claude.AccountLetters {
		if _, isLetter := beamsetting.AccountLetterPosition(letter); !isLetter || seen[letter] {
			return configengine.MarkInvalid(fmt.Errorf("%s holds %q, which is no single upper-case letter A to Z or repeats one; way forward: list each letter once with `lym config claude --layer default --set '%s=[A, B]'` from the prime",
				accountLettersKeyName, letter, beamsetting.AccountLettersKey))
		}
		seen[letter] = true
	}
	for letter, number := range claude.AccountNumbers {
		if _, isLetter := beamsetting.AccountLetterPosition(letter); !isLetter || number < 1 {
			return configengine.MarkInvalid(fmt.Errorf("%s maps %q to %d, but each key is one upper-case letter A to Z and each number a positive account number; way forward: %s",
				keyName(accountNumbersKey), letter, number, mapWayForward("A")))
		}
	}
	return nil
}

// refuseWorktreeAccountLetters refuses a worktree layer of a hub that sets claude.account_letters.
// The hub names its letters once, in its default layer, for every worktree.
// A worktree outside a hub has no hub to name letters for, so its own file passes.
func refuseWorktreeAccountLetters(dirs configengine.Dirs) error {
	if dirs.Board == "" {
		return nil
	}
	docs, err := configengine.Layers(dirs, ConfigSpec())
	if err != nil {
		return err
	}
	for _, doc := range docs {
		if doc.Layer != configengine.LayerWorktree {
			continue
		}
		var keys struct {
			AccountLetters yaml.Node `yaml:"account_letters"`
		}
		if err := yaml.Unmarshal(doc.Bytes, &keys); err != nil {
			return configengine.MarkInvalid(fmt.Errorf("unmarshal claude config file %s: %w", doc.Path, err))
		}
		if keys.AccountLetters.Kind != 0 {
			return configengine.MarkInvalid(fmt.Errorf("claude config file %s sets %s, which the hub sets once for every worktree; way forward: remove it with `lym config claude --unset %s` in that worktree, and set it from the prime with `lym config claude --layer default --set '%s=[A, B]'`",
				doc.Path, accountLettersKeyName, beamsetting.AccountLettersKey, beamsetting.AccountLettersKey))
		}
	}
	return nil
}
