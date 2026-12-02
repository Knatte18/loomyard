// accountmigrate.go moves the retired `claude.accounts` list of the machine file into `claude.registered_accounts`.
// It also seeds each account it registers with the usage the retired list recorded under the account's name.

package claudeengine

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// retiredAccount is one entry of the retired `claude.accounts` list.
type retiredAccount struct {
	// Name named the account; its usage record was kept under it.
	Name string `yaml:"name"`
	// ConfigDir was the account's config directory, absolute or starting with `~/`.
	ConfigDir string `yaml:"config_dir"`
	// Weight was the account's share of the picks; 0 retired the account.
	Weight int `yaml:"weight"`
	// Windows maps a usage window name to the used percentage at or above which a pick passed the account over.
	Windows map[string]int `yaml:"windows"`
}

// machineAccountKeys is the part of the machine layer the migration decides on.
type machineAccountKeys struct {
	RegisteredAccounts map[string]yaml.Node `yaml:"registered_accounts"`
	Accounts           yaml.Node            `yaml:"accounts"`
	AccountPins        yaml.Node            `yaml:"account_pins"`
}

// migratable reports whether the keys hold a retired account list and register no account.
func (k machineAccountKeys) migratable() bool {
	return len(k.RegisteredAccounts) == 0 && k.Accounts.Kind == yaml.SequenceNode
}

// loadAccountConfig migrates the machine file's retired account list, then loads claude.yaml as loadConfigOrRefuse does.
// A migration that fails is logged, and the load goes on with the retired keys read as absent.
func (c *Claude) loadAccountConfig() (Config, error) {
	if err := c.migrateRetiredAccounts(); err != nil {
		logger.Warn("claudeengine: the retired "+keyName(retiredAccountsKey)+" list did not migrate fully; the step the error names did not land", "error", err)
	}
	return loadConfigOrRefuse(c.dirs)
}

// readMachineAccountKeys returns the account keys of the machine layer under the engine's directories.
// A machine layer that is absent yields no keys.
func (c *Claude) readMachineAccountKeys() (machineAccountKeys, error) {
	docs, err := configengine.Layers(c.dirs, ConfigSpec())
	if err != nil {
		return machineAccountKeys{}, fmt.Errorf("read the machine file: %w", err)
	}
	for _, doc := range docs {
		if doc.Layer != configengine.LayerMachine {
			continue
		}
		var keys machineAccountKeys
		if err := yaml.Unmarshal(doc.Bytes, &keys); err != nil {
			return machineAccountKeys{}, fmt.Errorf("unmarshal the machine file %s: %w", doc.Path, err)
		}
		return keys, nil
	}
	return machineAccountKeys{}, nil
}

// migrateRetiredAccounts registers the accounts of the machine file's retired `claude.accounts` list.
// It acts only while the file holds that list and registers no account.
// It acts only when the engine is told an account directory.
// Each entry of positive weight whose directory is the home directory's `.claude-account<n>` registers number n.
// It keeps the windows of that entry that name a known window with a threshold from 1 to 100.
// A list with no such entry is left as it is.
// It first merges the usage the list kept under an entry's name into the registered account's own record.
// It then registers the accounts, removes the retired `claude.accounts` and `claude.account_pins`, and logs what it did.
// A failed seed or registration leaves the machine file untouched, and the next run retries the migration.
// It decides and writes under one hold of a lock beside the machine file, so concurrent launches migrate once.
func (c *Claude) migrateRetiredAccounts() error {
	if c.worktree.AccountDir == "" {
		return nil
	}
	keys, err := c.readMachineAccountKeys()
	if err != nil || !keys.migratable() {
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

	if keys, err = c.readMachineAccountKeys(); err != nil || !keys.migratable() {
		return err
	}
	home, err := c.homeDir()
	if err != nil {
		return fmt.Errorf("resolve the home directory of the account directories: %w", err)
	}
	migrated := numberedRetiredAccounts(keys.Accounts, home)
	if len(migrated) == 0 {
		return nil
	}

	numbers := slices.Sorted(maps.Keys(migrated))
	for _, number := range numbers {
		if err := c.seedMigratedUsage(number, migrated[number].Name); err != nil {
			return err
		}
	}
	pairs := make([]yamlengine.KV, 0, len(numbers))
	for _, number := range numbers {
		pairs = append(pairs, yamlengine.KV{Key: registeredAccountsKey + "." + strconv.Itoa(number), Value: registrationValue(migrated[number].Windows)})
	}
	if _, err := configengine.Set(c.dirs, ConfigSpec(), configengine.LayerMachine, pairs); err != nil {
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
	message := fmt.Sprintf("claudeengine: migrated the retired %s into %s, registering %s; removed %s",
		keyName(retiredAccountsKey), keyName(registeredAccountsKey), strings.Join(registered, ", "), strings.Join(removed, ", "))
	if slices.Contains(retired, retiredAccountPinsKey) {
		message += fmt.Sprintf("; the prime and each beam set %s instead", accountSettingKeyName)
	}
	logger.Info(message, "file", path)
	return nil
}

// numberedRetiredAccounts returns the entries of the retired list that register a number, by that number.
// An entry registers n when its weight is positive and its directory is home's `.claude-account<n>`.
// A leading `~/` in the directory is expanded against home first.
// An entry that does not decode is logged and registers nothing, and of two entries naming one number the first is kept.
func numberedRetiredAccounts(list yaml.Node, home string) map[int]retiredAccount {
	migrated := map[int]retiredAccount{}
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
		if filepath.Dir(filepath.Clean(dir)) != filepath.Clean(home) {
			continue
		}
		suffix, numbered := strings.CutPrefix(filepath.Base(dir), numberedConfigDirPrefix)
		number, ok := parseAccountNumber(suffix)
		if !numbered || !ok {
			continue
		}
		if _, taken := migrated[number]; !taken {
			migrated[number] = account
		}
	}
	return migrated
}

// registrationValue returns the flow mapping a registered account takes for the retired entry's windows.
// It keeps each window a registration accepts, a known name with a threshold from 1 to 100.
func registrationValue(windows map[string]int) string {
	var kept []string
	for _, window := range accountWindows {
		if threshold, ok := windows[window]; ok && threshold >= 1 && threshold <= 100 {
			kept = append(kept, fmt.Sprintf("%s: %d", window, threshold))
		}
	}
	if len(kept) == 0 {
		return "{}"
	}
	return "{windows: {" + strings.Join(kept, ", ") + "}}"
}

// seedMigratedUsage merges the usage record kept under name into the record of the account number.
// It writes nothing when name is the number itself or when no record is kept under name.
func (c *Claude) seedMigratedUsage(number int, name string) error {
	dir := c.worktree.AccountDir
	id := strconv.Itoa(number)
	if name == "" || name == id || name == beamsetting.AccountDefault {
		return nil
	}
	kept, err := readCacheRecord[usageRecord](usageFilePath(dir, name))
	if err != nil {
		return fmt.Errorf("read the usage record of the retired account %s: %w", name, err)
	}
	if len(kept.Windows) > 0 {
		if err := writeUsage(dir, id, kept); err != nil {
			return fmt.Errorf("seed the usage of account %s: %w", id, err)
		}
	}
	if !kept.BlockedUntil.IsZero() {
		if err := recordBlocked(dir, id, kept.BlockedUntil); err != nil {
			return fmt.Errorf("seed the usage limit of account %s: %w", id, err)
		}
	}
	return nil
}
