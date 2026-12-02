// accountconfig.go declares claude.yaml's `claude.registered_accounts` key and the numbered accounts it registers.
// It also holds the checks that keep the key machine-local and valid, and the warning for the retired account keys.

package claudeengine

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/logger"
)

const (
	// registeredAccountsKey is the claude.yaml key that maps each account number registered for the hub to its windows.
	registeredAccountsKey = "registered_accounts"
	// retiredAccountsKey is the retired claude.yaml key of the named account list.
	retiredAccountsKey = "accounts"
	// retiredAccountPinsKey is the retired claude.yaml key of the account pins.
	retiredAccountPinsKey = "account_pins"
)

// accountMachineWayForward is the way forward every refusal of the registered accounts ends with.
const accountMachineWayForward = "set it with `lym config claude --layer machine`"

// accountWindows are the usage windows a registered account's `windows` map may name, in the order they are shown.
var accountWindows = []string{"five_hour", "seven_day"}

// numberedConfigDirPrefix starts the name of a numbered account's config directory under the home directory.
// The account's number follows it.
const numberedConfigDirPrefix = ".claude-account"

// RegisteredAccount is one Claude account number registered for the hub on this machine.
type RegisteredAccount struct {
	// Windows maps a usage window name to the used percentage at or above which a pick passes the account over.
	Windows map[string]int `yaml:"windows"`
}

// numberedAccount is a registered account resolved for use.
type numberedAccount struct {
	// number is the account's number; the account is the login in the home directory's `.claude-account<number>`.
	number int
	// configDir is the account's config directory.
	configDir string
	// windows maps a usage window name to the used percentage at or above which a pick passes the account over.
	windows map[string]int
}

// id returns the text the account file, the usage records and the status line name the account by: its number.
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

// registeredAccounts returns the registered accounts in ascending number, each with its config directory under home.
// LoadConfig refuses a key that is no account number, so every key of a loaded config yields an account.
func registeredAccounts(claude Config, home string) []numberedAccount {
	accounts := make([]numberedAccount, 0, len(claude.RegisteredAccounts))
	for key, registered := range claude.RegisteredAccounts {
		number, ok := parseAccountNumber(key)
		if !ok {
			continue
		}
		accounts = append(accounts, numberedAccount{number: number, configDir: numberedConfigDir(home, number), windows: registered.Windows})
	}
	slices.SortFunc(accounts, func(a, b numberedAccount) int { return a.number - b.number })
	return accounts
}

// registeredNumbersText names the registered numbers a refusal offers in place of the one asked for.
func registeredNumbersText(accounts []numberedAccount) string {
	if len(accounts) == 0 {
		return keyName(registeredAccountsKey) + " registers no number"
	}
	numbers := make([]string, 0, len(accounts))
	for _, account := range accounts {
		numbers = append(numbers, account.id())
	}
	return "the registered numbers are " + strings.Join(numbers, ", ")
}

// checkAccountLayers refuses a non-empty `claude.registered_accounts` in the default or worktree layer.
// Those files are tracked, and the numbers registered for a hub are a fact of one machine.
// It also warns of each retired account key the machine layer still holds.
func checkAccountLayers(dirs configengine.Dirs) error {
	docs, err := configengine.Layers(dirs, ConfigSpec())
	if err != nil {
		return err
	}
	for _, doc := range docs {
		var keys struct {
			RegisteredAccounts map[string]yaml.Node `yaml:"registered_accounts"`
			Accounts           any                  `yaml:"accounts"`
			AccountPins        any                  `yaml:"account_pins"`
		}
		if err := yaml.Unmarshal(doc.Bytes, &keys); err != nil {
			return configengine.MarkInvalid(fmt.Errorf("unmarshal claude config file %s: %w", doc.Path, err))
		}
		switch doc.Layer {
		case configengine.LayerDefault, configengine.LayerWorktree:
			if len(keys.RegisteredAccounts) > 0 {
				return configengine.MarkInvalid(fmt.Errorf(
					"claude config file %s sets %s, which is machine-local and never tracked; remove the key from that file with `lym config claude --layer %s`, and %s",
					doc.Path, keyName(registeredAccountsKey), doc.Layer, accountMachineWayForward))
			}
		case configengine.LayerMachine:
			warnRetiredAccountKeys(doc.Path, retiredKeysHeld(keys.Accounts, keys.AccountPins))
		}
	}
	return nil
}

// retiredKeysHeld returns the retired account keys whose values accounts and pins hold; a nil value is an absent key.
func retiredKeysHeld(accounts, pins any) []string {
	var held []string
	if accounts != nil {
		held = append(held, retiredAccountsKey)
	}
	if pins != nil {
		held = append(held, retiredAccountPinsKey)
	}
	return held
}

// heldRetiredAccountKeys returns the retired account keys the machine file under dirs holds.
func heldRetiredAccountKeys(dirs configengine.Dirs) ([]string, error) {
	docs, err := configengine.Layers(dirs, ConfigSpec())
	if err != nil {
		return nil, err
	}
	for _, doc := range docs {
		if doc.Layer != configengine.LayerMachine {
			continue
		}
		var keys struct {
			Accounts    any `yaml:"accounts"`
			AccountPins any `yaml:"account_pins"`
		}
		if err := yaml.Unmarshal(doc.Bytes, &keys); err != nil {
			return nil, fmt.Errorf("unmarshal claude config file %s: %w", doc.Path, err)
		}
		return retiredKeysHeld(keys.Accounts, keys.AccountPins), nil
	}
	return nil, nil
}

// retiredAccountConfigDirs returns the config_dir of each entry of the retired `accounts` list in the machine file.
// A leading ~/ is expanded against home.
// A session launched before the list was retired may have recorded its transcripts under one of these directories.
// The list is gone once the operator unsets it, so a session found only through it is found only while the list remains.
func retiredAccountConfigDirs(dirs configengine.Dirs, home string) ([]string, error) {
	docs, err := configengine.Layers(dirs, ConfigSpec())
	if err != nil {
		return nil, err
	}
	var configDirs []string
	for _, doc := range docs {
		if doc.Layer != configengine.LayerMachine {
			continue
		}
		var keys struct {
			Accounts yaml.Node `yaml:"accounts"`
		}
		if err := yaml.Unmarshal(doc.Bytes, &keys); err != nil {
			return nil, fmt.Errorf("unmarshal claude config file %s: %w", doc.Path, err)
		}
		if keys.Accounts.Kind != yaml.SequenceNode {
			continue
		}
		for _, item := range keys.Accounts.Content {
			var account struct {
				ConfigDir string `yaml:"config_dir"`
			}
			if err := item.Decode(&account); err != nil {
				continue
			}
			dir := account.ConfigDir
			if rest, ok := strings.CutPrefix(dir, "~/"); ok {
				dir = filepath.Join(home, rest)
			}
			if dir != "" {
				configDirs = append(configDirs, dir)
			}
		}
	}
	return configDirs, nil
}

// retiredAccountKeyWarnings holds each machine file and retired key set already warned of,
// so a loader in a poll loop warns once per process.
var retiredAccountKeyWarnings sync.Map

// warnRetiredAccountKeys logs, once per path and held, that the machine file at path holds the retired keys held.
// The keys read as absent, and the warning names the command that removes exactly those keys.
// An empty held logs nothing.
func warnRetiredAccountKeys(path string, held []string) {
	if len(held) == 0 {
		return
	}
	if _, warned := retiredAccountKeyWarnings.LoadOrStore(path+"\x00"+strings.Join(held, ","), true); warned {
		return
	}
	logger.Warn("claudeengine: the machine file holds "+retiredAccountKeysText(held), "file", path)
}

// retiredAccountKeysText says that the retired keys held read as absent, and names the command that removes exactly them.
func retiredAccountKeysText(held []string) string {
	names := make([]string, 0, len(held))
	command := "lym config claude --layer machine"
	for _, key := range held {
		names = append(names, keyName(key))
		command += " --unset " + key
	}
	return fmt.Sprintf("the retired keys %s, which read as absent; way forward: %s", strings.Join(names, ", "), command)
}

// validateRegisteredAccounts checks claude's registered accounts.
// Every key must be an account number and every window a known one with a threshold from 1 to 100.
// Every refusal is marked configengine.ErrInvalid and names the key and the way forward.
func validateRegisteredAccounts(claude Config) error {
	refuse := func(format string, args ...any) error {
		return configengine.MarkInvalid(fmt.Errorf(format+"; "+accountMachineWayForward, args...))
	}
	for _, key := range slices.Sorted(maps.Keys(claude.RegisteredAccounts)) {
		if _, ok := parseAccountNumber(key); !ok {
			return refuse("%s key %q must be an account number, a positive integer such as 1 or 2", keyName(registeredAccountsKey), key)
		}
		windows := claude.RegisteredAccounts[key].Windows
		for _, window := range slices.Sorted(maps.Keys(windows)) {
			if !slices.Contains(accountWindows, window) {
				return refuse("%s.%s windows names %q; want one of %s", keyName(registeredAccountsKey), key, window, strings.Join(accountWindows, ", "))
			}
			if threshold := windows[window]; threshold < 1 || threshold > 100 {
				return refuse("%s.%s windows %s threshold %d must be from 1 to 100", keyName(registeredAccountsKey), key, window, threshold)
			}
		}
	}
	return nil
}
