// accountmigrate.go moves the retired `claude.accounts` list of the machine file into the machine-wide account registry.

package claudeengine

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
)

// retiredAccount is one entry of the retired `claude.accounts` list.
type retiredAccount struct {
	// ConfigDir was the account's config directory, absolute or starting with `~/`.
	ConfigDir string `yaml:"config_dir"`
	// Weight was the account's share of the picks; 0 retired the account.
	Weight int `yaml:"weight"`
}

// loadAccountConfig migrates the machine file's retired account list, then loads claude.yaml as loadConfigOrRefuse does.
// A migration that fails is logged, and the load goes on with the retired keys read as absent.
func (c *Claude) loadAccountConfig() (Config, error) {
	if err := c.migrateRetiredAccounts(); err != nil {
		logger.Warn("claudeengine: the retired "+keyName(retiredAccountsKey)+" list did not migrate fully; the step the error names did not land", "error", err)
	}
	return loadConfigOrRefuse(c.dirs)
}

// migrateRetiredAccounts registers on this machine the accounts of the machine file's retired `claude.accounts` list.
// It acts only while the file holds that list.
// Each entry of positive weight whose directory is the home directory's `.claude-account<n>` registers number n.
// A list with no such entry is left as it is.
// It registers the numbers, then removes the retired `claude.accounts` and `claude.account_pins`, and logs what it did.
// It seeds no usage record.
// A failed registration leaves the machine file untouched, and the next run retries the migration.
// It decides and writes under one hold of a lock beside the machine file, so concurrent launches migrate once.
func (c *Claude) migrateRetiredAccounts() error {
	keys, _, err := readMachineRetiredKeys(c.dirs)
	if err != nil || keys.Accounts.Kind != yaml.SequenceNode {
		return err
	}
	path, applies := configengine.LayerFile(c.dirs, ConfigSpec(), configengine.LayerMachine)
	if !applies {
		return nil
	}
	machineLock, err := lock.AcquireWriteLock(lockPathOf(path))
	if err != nil {
		return fmt.Errorf("lock the machine file %s: %w", path, err)
	}
	defer func() { _ = machineLock.Release() }()

	if keys, _, err = readMachineRetiredKeys(c.dirs); err != nil || keys.Accounts.Kind != yaml.SequenceNode {
		return err
	}
	home, err := c.homeDir()
	if err != nil {
		return fmt.Errorf("resolve the home directory of the account directories: %w", err)
	}
	numbers := numberedRetiredAccounts(keys.Accounts, home)
	if len(numbers) == 0 {
		return nil
	}
	if err := c.updateRegistry(func(registered []int) []int { return append(registered, numbers...) }); err != nil {
		return fmt.Errorf("register the retired accounts: %w", err)
	}
	retired := []string{retiredAccountsKey}
	if keys.AccountPins.Kind != 0 {
		retired = append(retired, retiredAccountPinsKey)
	}
	if err := configengine.Unset(c.dirs, ConfigSpec(), configengine.LayerMachine, retired); err != nil {
		return fmt.Errorf("remove the retired account keys: %w", err)
	}

	registered := make([]string, 0, len(numbers))
	for _, number := range numbers {
		registered = append(registered, strconv.Itoa(number))
	}
	removed := make([]string, 0, len(retired))
	for _, key := range retired {
		removed = append(removed, keyName(key))
	}
	message := fmt.Sprintf("claudeengine: migrated the retired %s into the machine's account registry, registering %s; removed %s",
		keyName(retiredAccountsKey), strings.Join(registered, ", "), strings.Join(removed, ", "))
	if slices.Contains(retired, retiredAccountPinsKey) {
		message += fmt.Sprintf("; the prime and each beam set %s instead", accountSettingKeyName)
	}
	logger.Info(message, "file", path)
	return nil
}

// numberedRetiredAccounts returns, in ascending order, the numbers the entries of the retired list register.
// An entry registers n when its weight is positive and its directory is home's `.claude-account<n>`.
// A leading `~/` in the directory is expanded against home first.
// An entry whose directory resolves to home's default config directory registers nothing.
// An entry that does not decode is logged and registers nothing.
func numberedRetiredAccounts(list yaml.Node, home string) []int {
	defaultDir := canonicalConfigDir(filepath.Join(home, claudeConfigDirName))
	var numbers []int
	for _, item := range list.Content {
		var account retiredAccount
		if err := item.Decode(&account); err != nil {
			logger.Warn("claudeengine: an entry of the retired account list does not decode, so it registers nothing", "line", item.Line, "error", err)
			continue
		}
		if account.Weight <= 0 {
			continue
		}
		dir := account.ConfigDir
		if rest, ok := strings.CutPrefix(dir, "~/"); ok {
			dir = filepath.Join(home, rest)
		}
		if filepath.Dir(filepath.Clean(dir)) != filepath.Clean(home) || canonicalConfigDir(dir) == defaultDir {
			continue
		}
		suffix, numbered := strings.CutPrefix(filepath.Base(dir), numberedConfigDirPrefix)
		if number, ok := parseAccountNumber(suffix); numbered && ok {
			numbers = append(numbers, number)
		}
	}
	return sortedNumbers(numbers)
}
