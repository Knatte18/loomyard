// accountenv.go resolves the Claude account a launch runs under and renders what the launch does with CLAUDE_CONFIG_DIR.
// It also records the account a run launched under in the run directory.

package claudeengine

import (
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/state"
)

// launchedAccountFileName is the record, in a run's or an opened session's directory, of the account it launched under.
const launchedAccountFileName = "account.json"

// accountEnv is what a launch line does with CLAUDE_CONFIG_DIR.
// The zero value does nothing.
type accountEnv struct {
	// dir is the config directory the line exports; empty exports nothing.
	dir string
	// unset makes the line remove the variable, for an account on Claude Code's default directory.
	// Setting it there would move Claude Code's `.claude.json`.
	unset bool
}

// statement returns the standalone statement that applies the environment, empty when it does nothing.
func (e accountEnv) statement(sh shell.Shell) string {
	switch {
	case e.dir != "":
		return sh.ExportEnv(claudeConfigDirEnv, e.dir)
	case e.unset:
		return sh.UnsetEnv(claudeConfigDirEnv)
	}
	return ""
}

// wrap returns cmd with the environment applied to it.
// An exported directory wraps the line outermost, and the unset runs as a statement ahead of it.
func (e accountEnv) wrap(sh shell.Shell, cmd string) string {
	switch {
	case e.dir != "":
		return sh.WithEnv(claudeConfigDirEnv, e.dir, cmd)
	case e.unset:
		return sh.Chain(e.statement(sh), cmd)
	}
	return cmd
}

// launchedAccount is the account a launch ran under, as written to the launch's directory.
type launchedAccount struct {
	// ConfigDir is the config directory the launch's session reads.
	ConfigDir string `json:"config_dir"`
	// Account names the account whose directory ConfigDir is:
	// a registered number in decimal, `default` for Claude Code's default directory, and empty for neither.
	Account string `json:"account"`
}

// statusLineAccount returns the account the session's status line records its usage reading under:
// the launched account, and `default` for a session on a directory no registered account names.
func (l launchedAccount) statusLineAccount() string {
	if l.Account == "" {
		return beamsetting.AccountDefault
	}
	return l.Account
}

// writeLaunchedAccount records launched in dir.
func writeLaunchedAccount(dir string, launched launchedAccount) error {
	path := filepath.Join(dir, launchedAccountFileName)
	return state.WriteJSON(path, lockPathOf(path), launched)
}

// readLaunchedAccount reads the account recorded in dir, reporting false when dir holds no record.
func readLaunchedAccount(dir string) (launchedAccount, bool, error) {
	path := filepath.Join(dir, launchedAccountFileName)
	return state.ReadJSON[launchedAccount](path, lockPathOf(path))
}

// resolveLaunchAccount resolves the account a launch in the told worktree runs under.
// It returns what the launch does with CLAUDE_CONFIG_DIR and the account to record.
// The worktree's entry naming a registered number exports that account's directory.
// It unsets the variable instead when the directory is Claude Code's default one.
// With no such entry the launch touches nothing, and the record names the directory the session reads:
// the env module's CLAUDE_CONFIG_DIR, else the default.
// The record names the registered number whose directory that is, or `default` for the default directory.
// A failure to read the env module refuses the launch.
func (c *Claude) resolveLaunchAccount(claude Config) (accountEnv, launchedAccount, error) {
	home, err := c.homeDir()
	if err != nil {
		return accountEnv{}, launchedAccount{}, fmt.Errorf("resolve the home directory for the Claude config directory: %w", err)
	}
	defaultDir := filepath.Join(home, claudeConfigDirName)
	accounts := registeredAccounts(claude, home)

	var file accountFile
	if accountDir := c.worktree.AccountDir; accountDir != "" {
		if file, err = readAccountFile(accountDir); err != nil {
			return accountEnv{}, launchedAccount{}, fmt.Errorf("read the Claude account file: %w", err)
		}
	}
	if account, ok := resolveAccount(accounts, c.worktree, file); ok {
		if canonicalConfigDir(account.configDir) == canonicalConfigDir(defaultDir) {
			return accountEnv{unset: true}, launchedAccount{ConfigDir: defaultDir, Account: account.id()}, nil
		}
		return accountEnv{dir: account.configDir}, launchedAccount{ConfigDir: account.configDir, Account: account.id()}, nil
	}

	env, err := envconfig.LoadConfig(c.dirs)
	if err != nil {
		return accountEnv{}, launchedAccount{}, fmt.Errorf("read the env module for the Claude config directory: %w", err)
	}
	launched := launchedAccount{ConfigDir: defaultDir}
	if dir := env.Vars[claudeConfigDirEnv]; dir != "" {
		launched.ConfigDir = dir
	}
	if canonicalConfigDir(launched.ConfigDir) == canonicalConfigDir(defaultDir) {
		launched.Account = beamsetting.AccountDefault
	}
	for _, account := range accounts {
		if canonicalConfigDir(account.configDir) == canonicalConfigDir(launched.ConfigDir) {
			launched.Account = account.id()
			break
		}
	}
	return accountEnv{}, launched, nil
}

// canonicalConfigDir returns the form two config directories are compared in:
// the cleaned path with its symlinks resolved, and the cleaned path alone when it does not resolve.
func canonicalConfigDir(dir string) string {
	cleaned := filepath.Clean(dir)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return resolved
	}
	return cleaned
}
