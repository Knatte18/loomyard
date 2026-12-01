// accountenv.go renders what a launch does with CLAUDE_CONFIG_DIR for the account it runs under.
// It also records the account a run launched under in the run directory.

package claudeengine

import (
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/beamsetting"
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
	// Account names the account whose directory ConfigDir is: a registered number in decimal or `default`.
	// A record written by an older build may name another account or none.
	Account string `json:"account"`
}

// known reports whether the record names `default` or an account number.
// Any other account, such as a name an older record holds, counts as no recorded account.
func (l launchedAccount) known() bool {
	_, numbered := parseAccountNumber(l.Account)
	return numbered || l.Account == beamsetting.AccountDefault
}

// statusLineAccount returns the account the session's status line records its usage reading under:
// the launched account, and `default` for a session that names none.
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
// A told worktree's row is resolved and written first, and a refused resolution refuses the launch.
// An engine told no worktree launches on `default`.
// Every launch sets or unsets the variable, so no CLAUDE_CONFIG_DIR of the env module reaches a session.
func (c *Claude) resolveLaunchAccount(claude Config) (accountEnv, launchedAccount, error) {
	account := beamsetting.AccountDefault
	if c.worktree.Name != "" && c.worktree.AccountDir != "" {
		row, err := c.settleRow(claude, rowAtLaunch, c.accountSetting)
		if err != nil {
			return accountEnv{}, launchedAccount{}, err
		}
		account = row.Account
	}
	return c.accountLaunch(account)
}

// accountLaunch returns what a launch on account does with CLAUDE_CONFIG_DIR, and the account to record.
// `default` unsets the variable and records `~/.claude`.
// A number exports its `~/.claude-account<n>`, expanded.
// A number whose directory resolves to the default one unsets the variable instead.
func (c *Claude) accountLaunch(account string) (accountEnv, launchedAccount, error) {
	home, err := c.homeDir()
	if err != nil {
		return accountEnv{}, launchedAccount{}, fmt.Errorf("resolve the home directory for the Claude config directory: %w", err)
	}
	defaultDir := filepath.Join(home, claudeConfigDirName)
	number, numbered := parseAccountNumber(account)
	if !numbered {
		return accountEnv{unset: true}, launchedAccount{ConfigDir: defaultDir, Account: beamsetting.AccountDefault}, nil
	}
	dir := numberedConfigDir(home, number)
	if canonicalConfigDir(dir) == canonicalConfigDir(defaultDir) {
		return accountEnv{unset: true}, launchedAccount{ConfigDir: defaultDir, Account: account}, nil
	}
	return accountEnv{dir: dir}, launchedAccount{ConfigDir: dir, Account: account}, nil
}

// rowConfigDir returns the config directory of the account the told worktree's row names, without writing.
// A worktree with no usable row reads as the default directory.
func (c *Claude) rowConfigDir() (string, error) {
	account, err := c.rowAccount()
	if err != nil {
		return "", err
	}
	_, launched, err := c.accountLaunch(account)
	if err != nil {
		return "", err
	}
	return launched.ConfigDir, nil
}

// launchConfigDir returns the config directory the told worktree's next launch runs under, without writing.
// It decides the row the launch would settle from the account file and the account setting.
// A launch that would refuse reads as the row as it stands, since the launch refuses itself.
// So does a claude.yaml that does not load.
// An engine told no worktree reads as the default directory.
// An auto pick may differ at the launch when the usage records change in between.
func (c *Claude) launchConfigDir() (string, error) {
	if c.worktree.Name == "" || c.worktree.AccountDir == "" {
		return c.rowConfigDir()
	}
	claude, err := LoadConfig(c.dirs)
	if err != nil {
		return c.rowConfigDir()
	}
	home, err := c.homeDir()
	if err != nil {
		return "", fmt.Errorf("resolve the home directory of the account directories: %w", err)
	}
	file, err := readAccountFile(c.worktree.AccountDir)
	if err != nil {
		return "", fmt.Errorf("read the Claude account file: %w", err)
	}
	row, err := c.decideRow(file, registeredAccounts(claude, home), rowAtLaunch, c.accountSetting)
	if err != nil {
		return c.rowConfigDir()
	}
	_, launched, err := c.accountLaunch(row.Account)
	if err != nil {
		return "", err
	}
	return launched.ConfigDir, nil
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
