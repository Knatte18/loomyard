// accountconfig.go declares the numbered Claude accounts: their numbers and their config directories.

package claudeengine

import (
	"path/filepath"
	"strconv"
	"strings"
)

// numberedConfigDirPrefix starts the name of a numbered account's config directory under the home directory.
// The account's number follows it.
const numberedConfigDirPrefix = ".claude-account"

// numberedAccount is a registered account resolved for use.
type numberedAccount struct {
	// number is the account's number; the account is the login in the home directory's `.claude-account<number>`.
	number int
	// configDir is the account's config directory.
	configDir string
}

// id returns the text that names the account: its number.
func (a numberedAccount) id() string {
	return strconv.Itoa(a.number)
}

// numberedConfigDir returns the config directory of the account number under home.
func numberedConfigDir(home string, number int) string {
	return filepath.Join(home, numberedConfigDirPrefix+strconv.Itoa(number))
}

// parseAccountNumber returns the account number text spells.
// It reports false unless text is a positive integer in plain decimal, with no sign and no leading zero.
func parseAccountNumber(text string) (int, bool) {
	number, err := strconv.Atoi(text)
	if err != nil || number < 1 || strconv.Itoa(number) != text {
		return 0, false
	}
	return number, true
}

// registeredNumbersText names the registered numbers of accounts.
func registeredNumbersText(accounts []numberedAccount) string {
	if len(accounts) == 0 {
		return "no account number is registered on this machine"
	}
	numbers := make([]string, 0, len(accounts))
	for _, account := range accounts {
		numbers = append(numbers, account.id())
	}
	return "the registered numbers are " + strings.Join(numbers, ", ")
}
