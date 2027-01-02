// accountregistry.go keeps the machine-wide registry of Claude account numbers under the per-user lym state directory:
// its one-time seed from the account directories present, register and unregister,
// and the operator's own launch on a registered account.

package claudeengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/state"
)

// accountRegistry is the machine-wide record of the Claude account numbers registered on this machine.
type accountRegistry struct {
	Numbers []int `json:"numbers"`
}

// accountSettingsFileName is the settings file of a Claude account's config directory.
const accountSettingsFileName = "settings.json"

// sharedAccountEntries are the entries of the default config directory that a newly made account directory links,
// so every account runs with the operator's own settings, plugins and global instructions.
var sharedAccountEntries = []string{accountSettingsFileName, pluginsDirName, instructionFileName}

// accountRegisterCommand is the verb that registers an account number, with `%d` standing for the number.
const accountRegisterCommand = "lym claude account register %d"

// accountRegisterAnyCommand is the verb that registers an account number, for a refusal that names no number.
const accountRegisterAnyCommand = "lym claude account register <n>"

// userStateDir returns the per-user lym state directory.
func (c *Claude) userStateDir() (string, error) {
	if c.stateDir != "" {
		return c.stateDir, nil
	}
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return "", fmt.Errorf("claudeengine: resolve the per-user lym state directory: %w", err)
	}
	return stateDir, nil
}

// machineDir returns the machine-wide Claude account directory under the per-user lym state directory.
// It holds the account registry, the usage records, the session ledger, the sample logs and the cached status lines.
func (c *Claude) machineDir() (string, error) {
	stateDir, err := c.userStateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(stateDir, lymdirs.ClaudeRegistryDirName), nil
}

// registryPath returns the path of the machine-wide account registry.
func (c *Claude) registryPath() (string, error) {
	dir, err := c.machineDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, lymdirs.ClaudeRegistryFileName), nil
}

// registeredNumbers returns the account numbers registered on this machine, in ascending order.
// A machine with no registry record seeds it once from the account directories present.
// A record that holds no number is present and seeds nothing.
func (c *Claude) registeredNumbers() ([]int, error) {
	path, err := c.registryPath()
	if err != nil {
		return nil, err
	}
	record, found, err := state.ReadJSON[accountRegistry](path, lockPathOf(path))
	if err != nil {
		return nil, fmt.Errorf("claudeengine: read the Claude account registry %s: %w; way forward: fix that file, or remove it so the next read seeds it again from the account directories", path, err)
	}
	if found {
		return sortedNumbers(record.Numbers), nil
	}
	var seeded []int
	err = c.updateRegistry(func(numbers []int) []int {
		seeded = numbers
		return numbers
	})
	return seeded, err
}

// updateRegistry atomically replaces the registered numbers by what mutate returns for them.
// An absent record is seeded first, so mutate always sees the numbers a reader would.
func (c *Claude) updateRegistry(mutate func(numbers []int) []int) error {
	path, err := c.registryPath()
	if err != nil {
		return err
	}
	err = state.UpdateJSON(path, lockPathOf(path), func(record accountRegistry, found bool) (accountRegistry, error) {
		numbers := sortedNumbers(record.Numbers)
		if !found {
			seeded, err := c.seedNumbers()
			if err != nil {
				return accountRegistry{}, err
			}
			numbers = sortedNumbers(seeded)
		}
		record.Numbers = sortedNumbers(mutate(numbers))
		return record, nil
	})
	if err != nil {
		return fmt.Errorf("claudeengine: write the Claude account registry %s: %w", path, err)
	}
	return nil
}

// sortedNumbers returns the positive numbers of numbers in ascending order, each once.
func sortedNumbers(numbers []int) []int {
	kept := slices.DeleteFunc(slices.Clone(numbers), func(number int) bool { return number < 1 })
	slices.Sort(kept)
	return slices.Compact(kept)
}

// seedNumbers returns the number of each `.claude-account<n>` directory in the home directory.
// A directory that resolves to the default config directory is skipped, as it is no account of its own.
// A home directory that does not exist holds none.
func (c *Claude) seedNumbers() ([]int, error) {
	home, err := c.homeDir()
	if err != nil {
		return nil, fmt.Errorf("resolve the home directory of the account directories: %w", err)
	}
	entries, err := os.ReadDir(home)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list the account directories in %s: %w", home, err)
	}
	defaultDir := canonicalConfigDir(filepath.Join(home, claudeConfigDirName))
	var numbers []int
	for _, entry := range entries {
		suffix, numbered := strings.CutPrefix(entry.Name(), numberedConfigDirPrefix)
		number, ok := parseAccountNumber(suffix)
		if !numbered || !ok {
			continue
		}
		dir := filepath.Join(home, entry.Name())
		if info, err := os.Stat(dir); err != nil || !info.IsDir() || canonicalConfigDir(dir) == defaultDir {
			continue
		}
		numbers = append(numbers, number)
	}
	logger.Info("claudeengine: seeded the Claude account registry from the account directories present", "home", home, "numbers", numbers)
	return numbers, nil
}

// registeredAccounts returns the accounts registered on this machine in ascending number, each with its directory.
func (c *Claude) registeredAccounts() ([]numberedAccount, error) {
	numbers, err := c.registeredNumbers()
	if err != nil {
		return nil, err
	}
	home, err := c.homeDir()
	if err != nil {
		return nil, fmt.Errorf("claudeengine: resolve the home directory of the account directories: %w", err)
	}
	accounts := make([]numberedAccount, 0, len(numbers))
	for _, number := range numbers {
		accounts = append(accounts, numberedAccount{number: number, configDir: numberedConfigDir(home, number)})
	}
	return accounts, nil
}

// RegisterAccount implements shuttleengine.AccountKeeper.
// When `~/.claude-account<n>` is absent it creates it.
// In a new directory and an existing one alike it links each shared entry of `~/.claude` that the directory lacks.
// An entry the directory already holds is never replaced, and an entry `~/.claude` lacks is skipped.
// On Windows a file cannot be linked, so a shared file `~/.claude` holds is copied into the directory by hand.
// A number already registered stays registered.
func (c *Claude) RegisterAccount(number int) error {
	if number < 1 {
		return fmt.Errorf("claudeengine: %d is no account number; way forward: give a positive integer such as 2", number)
	}
	home, err := c.homeDir()
	if err != nil {
		return fmt.Errorf("claudeengine: resolve the home directory of the account directories: %w", err)
	}
	dir := numberedConfigDir(home, number)
	defaultDir := filepath.Join(home, claudeConfigDirName)
	if canonicalConfigDir(dir) == canonicalConfigDir(defaultDir) {
		return fmt.Errorf("claudeengine: account %d's directory %s resolves to the default config directory %s, so it is no account of its own; way forward: remove the link %s, or register another number",
			number, dir, defaultDir, dir)
	}
	_, err = os.Lstat(dir)
	created := errors.Is(err, fs.ErrNotExist)
	switch {
	case created:
		if err := os.Mkdir(dir, 0o700); err != nil {
			return fmt.Errorf("claudeengine: create the account directory %s: %w", dir, err)
		}
	case err != nil:
		return fmt.Errorf("claudeengine: read the account directory %s: %w", dir, err)
	default:
		info, err := os.Stat(dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("claudeengine: read the account directory %s: %w", dir, err)
		}
		if err != nil || !info.IsDir() {
			return fmt.Errorf("claudeengine: account %d's path %s is no directory; way forward: remove or rename it, or register another number", number, dir)
		}
	}
	if err := linkSharedEntries(dir, defaultDir); err != nil {
		if created {
			_ = os.RemoveAll(dir)
		}
		return fmt.Errorf("%w; way forward: fix the cause and run `"+accountRegisterCommand+"` again", err, number)
	}
	return c.updateRegistry(func(numbers []int) []int { return append(numbers, number) })
}

// linkSharedEntries links into dir each shared entry that defaultDir holds and dir lacks.
// An entry dir already holds, of any kind, stays as it is.
func linkSharedEntries(dir, defaultDir string) error {
	for _, name := range sharedAccountEntries {
		target := filepath.Join(defaultDir, name)
		info, err := os.Stat(target)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("claudeengine: read the shared entry %s: %w", target, err)
		}
		link := filepath.Join(dir, name)
		if _, err := os.Lstat(link); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("claudeengine: read the account directory's entry %s: %w", link, err)
		}
		if info.IsDir() {
			err = fslink.CreateDirLink(link, target)
		} else {
			err = fslink.CreateFileLink(link, target)
		}
		if err != nil {
			return fmt.Errorf("claudeengine: share %s with the account directory %s: %w", target, dir, err)
		}
	}
	return nil
}

// UnregisterAccount implements shuttleengine.AccountKeeper.
func (c *Claude) UnregisterAccount(number int) error {
	return c.updateRegistry(func(numbers []int) []int {
		return slices.DeleteFunc(numbers, func(registered int) bool { return registered == number })
	})
}

// RegisteredAccounts implements shuttleengine.AccountKeeper.
// An account holds a login as a launch's login check judges it.
// Its letters are the hub's letters this machine maps to its number;
// an engine told no config directories reads no hub, so each letter maps to its position.
func (c *Claude) RegisteredAccounts() ([]shuttleengine.RegisteredAccount, error) {
	accounts, letters, err := c.accountContext()
	if err != nil {
		return nil, err
	}
	hub := letters.hubLetters(accounts)
	registered := make([]shuttleengine.RegisteredAccount, 0, len(accounts))
	for _, account := range accounts {
		registered = append(registered, shuttleengine.RegisteredAccount{
			Number: account.number, Dir: account.configDir, LoggedIn: loggedIn(runtime.GOOS, account),
			Letters: letters.lettersOf(account.number, hub),
		})
	}
	return registered, nil
}

// InstalledPlugins implements shuttleengine.AccountKeeper.
func (c *Claude) InstalledPlugins() (shuttleengine.InstalledPlugins, error) {
	accounts, err := c.registeredAccounts()
	if err != nil {
		return shuttleengine.InstalledPlugins{}, err
	}
	home, err := c.homeDir()
	if err != nil {
		return shuttleengine.InstalledPlugins{}, fmt.Errorf("claudeengine: resolve the home directory of the plugins: %w", err)
	}
	installed := shuttleengine.InstalledPlugins{ByAccount: make(map[int][]string, len(accounts))}
	if installed.Default, err = userScopePlugins(filepath.Join(home, claudeConfigDirName)); err != nil {
		return shuttleengine.InstalledPlugins{}, err
	}
	for _, account := range accounts {
		if installed.ByAccount[account.number], err = userScopePlugins(account.configDir); err != nil {
			return shuttleengine.InstalledPlugins{}, err
		}
	}
	return installed, nil
}

// userScopePlugins returns the sorted ids of the plugins configDir names as installed for every project.
func userScopePlugins(configDir string) ([]string, error) {
	ids, err := readInstalledPlugins(configDir)
	if err != nil {
		return nil, err
	}
	roots, warnings := installedPluginRoots(configDir, "")
	if roots == nil && len(warnings) > 0 {
		return nil, errors.New(warnings[0])
	}
	return slices.DeleteFunc(ids, func(id string) bool { return roots[id] == "" }), nil
}

// OperatorLaunch implements shuttleengine.AccountKeeper.
// The session exports the account's directory as CLAUDE_CONFIG_DIR.
// Its arguments open with the settings that run lym's status line as an `operator` session, ahead of args.
// The executable is claude.binary when the engine is told a hub's directories, and `claude` on PATH otherwise.
func (c *Claude) OperatorLaunch(number int, requireLogin bool, args []string) (shuttleengine.OperatorLaunch, error) {
	accounts, err := c.registeredAccounts()
	if err != nil {
		return shuttleengine.OperatorLaunch{}, err
	}
	account, registered := findAccount(accounts, number)
	if !registered {
		return shuttleengine.OperatorLaunch{}, fmt.Errorf("claudeengine: account %d is not registered on this machine; %s; way forward: register it with `"+accountRegisterCommand+"`",
			number, registeredNumbersText(accounts), number)
	}
	if requireLogin {
		if err := c.checkLogin(account, ""); err != nil {
			return shuttleengine.OperatorLaunch{}, err
		}
	}
	binary, err := c.configuredBinary()
	if err != nil {
		return shuttleengine.OperatorLaunch{}, err
	}
	env, _, err := c.accountLaunch(number)
	if err != nil {
		return shuttleengine.OperatorLaunch{}, err
	}
	machineDir, err := c.machineDir()
	if err != nil {
		return shuttleengine.OperatorLaunch{}, err
	}
	launchArgs, err := operatorStatusLineArgs(number, args, machineDir)
	if err != nil {
		return shuttleengine.OperatorLaunch{}, err
	}
	return shuttleengine.OperatorLaunch{
		Binary: binary, Args: append(launchArgs, args...), Env: map[string]string{claudeConfigDirEnv: env.dir},
	}, nil
}
