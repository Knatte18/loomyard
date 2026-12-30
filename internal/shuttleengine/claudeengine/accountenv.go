// accountenv.go renders what a launch does with CLAUDE_CONFIG_DIR for the account it runs under.
// It gives a process beside a worktree's sessions the same variable.
// It also records the account a run launched under in the run directory.

package claudeengine

import (
	"cmp"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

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

// statement returns the standalone statement that applies the config directory, empty when it does nothing.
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
	// Account names the account whose directory ConfigDir is: a registered number in decimal.
	// A record written by an older build may name `default`, another account or none.
	Account string `json:"account"`
	// MovedFrom is the record that a move onto Account replaced, until a session launches on Account.
	// The zero record stands for a run that had none, and nil means no such move is pending.
	MovedFrom *launchedAccount `json:"moved_from,omitempty"`
	// MoveOwed is true once such a move is undone, until a launch follows a new one or none is needed.
	MoveOwed bool `json:"move_owed,omitempty"`
}

// statusLineAccount returns the account the session's status line records its usage reading under:
// the launched account, and `default` for a session an older build recorded with none.
func (l launchedAccount) statusLineAccount() string {
	if l.Account == "" {
		return beamsetting.AccountLegacyDefault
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

// launchRequest is what a launch tells the account it runs under.
type launchRequest struct {
	// session is the kind and model of the launch's session, which the auto pick of a fresh launch weighs and records.
	// The pick of a resume takes neither.
	session activeLaunch
	// resumeRunDir is the run directory whose record names the account the resumed session ran under.
	// It is empty for a fresh launch and for a resume that names no run directory.
	resumeRunDir string
	// resume reports that the launch resumes a session.
	resume bool
	// mayTakeReservation lets the launch take the reservation its worktree holds.
	// Only a fresh launch of a run may.
	mayTakeReservation bool
}

// resolveLaunchAccount resolves the account a launch in the told worktree runs under.
// It returns what the launch does with CLAUDE_CONFIG_DIR and the account to record.
// It also returns the launch id its status line carries, empty for the launch's session id.
// A launch that resumes a run whose record names a registered number runs on it and settles no row.
// Any other launch resolves as a fresh one.
// A resume among them picks as for a session of no known kind.
// A record on `default` or on a number the registry no longer holds counts as none.
// A fresh launch of a told worktree settles and writes the row.
// One that may take a reservation takes its worktree's first.
// An auto setting then runs on the reserved account while it is usable, and the launch id is the reservation's id.
// A launch that settles on another account releases the reservation instead.
// An engine told no worktree runs on auto over every registered account.
// Every launch sets or unsets the variable,
// so a CLAUDE_CONFIG_DIR the launch's environment already holds never reaches a session.
func (c *Claude) resolveLaunchAccount(launch launchRequest) (accountEnv, launchedAccount, string, error) {
	if launch.resumeRunDir != "" {
		env, launched, recorded, err := c.recordedAccountLaunch(launch.resumeRunDir)
		if err != nil || recorded {
			return env, launched, "", err
		}
	}
	if launch.resume {
		// The transcript is carried before the resumed launch's kind and model are told, so the pick weighs neither.
		launch.session = activeLaunch{}
	}
	if c.worktree.Name == "" || c.worktree.AccountDir == "" {
		account, picked, err := c.unboundAccount(launch.session)
		if err != nil {
			return accountEnv{}, launchedAccount{}, "", err
		}
		c.recordPick(picked)
		env, launched, err := c.accountLaunch(account.number)
		return env, launched, "", err
	}
	reserved, reservationID := 0, ""
	if launch.mayTakeReservation {
		taken, id, found, err := c.takeReservation(launch.session)
		if err != nil {
			return accountEnv{}, launchedAccount{}, "", err
		}
		if found {
			reserved, _ = parseAccountNumber(taken.Account)
			reservationID = id
		}
	}
	row, err := c.settleRow(rowAtLaunch, c.accountSetting, launch.session, reserved)
	if err != nil {
		if reservationID != "" {
			err = errors.Join(err, c.releaseReservation(reservationID))
		}
		return accountEnv{}, launchedAccount{}, "", err
	}
	if reservationID != "" && row.number() != reserved {
		if err := c.releaseReservation(reservationID); err != nil {
			return accountEnv{}, launchedAccount{}, "", err
		}
		reservationID = ""
	}
	env, launched, err := c.accountLaunch(row.number())
	if err != nil {
		if reservationID != "" {
			err = errors.Join(err, c.releaseReservation(reservationID))
		}
		return accountEnv{}, launchedAccount{}, "", err
	}
	return env, launched, reservationID, nil
}

// recordedAccountLaunch returns what a launch on the account the run directory dir records does with CLAUDE_CONFIG_DIR.
// It reports false when dir holds no record, or its record names an account that is no registered number.
func (c *Claude) recordedAccountLaunch(dir string) (accountEnv, launchedAccount, bool, error) {
	recorded, found, err := readLaunchedAccount(dir)
	if err != nil {
		return accountEnv{}, launchedAccount{}, false, fmt.Errorf("claudeengine: read the account the run in %s launched under: %w", dir, err)
	}
	number, numbered := parseAccountNumber(recorded.Account)
	if !found || !numbered {
		return accountEnv{}, launchedAccount{}, false, nil
	}
	accounts, err := c.registeredAccounts()
	if err != nil {
		return accountEnv{}, launchedAccount{}, false, err
	}
	if _, registered := findAccount(accounts, number); !registered {
		return accountEnv{}, launchedAccount{}, false, nil
	}
	env, launched, err := c.accountLaunch(number)
	// A resume on the account the run already runs on leaves a move off it still owed.
	launched.MoveOwed = recorded.MoveOwed
	return env, launched, err == nil, err
}

// unboundAccount returns the account a launch with no worktree row runs under, auto over every registered account.
// It also returns the record of that pick for session, without writing it.
// The pick judges the machine-wide usage records, sample logs and session ledger.
// Stale usage readings of the accounts are taken anew first.
func (c *Claude) unboundAccount(session activeLaunch) (numberedAccount, pickRecord, error) {
	accounts, err := c.registeredAccounts()
	if err != nil {
		return numberedAccount{}, pickRecord{}, err
	}
	forecasts, pacing, err := c.judgeAccounts(accounts)
	if err != nil {
		return numberedAccount{}, pickRecord{}, err
	}
	now := c.now()
	order := orderCandidates(forecasts, session, pacing, now)
	chosen, ok := pickAccount(pickRequest{
		candidates: order,
		loggedIn:   func(account numberedAccount) bool { return loggedIn(runtime.GOOS, account) },
		fallback:   true,
		now:        now,
	})
	if !ok {
		return numberedAccount{}, pickRecord{}, fmt.Errorf("claudeengine: a launch with no worktree account runs on %s over every registered account, but no account registered on this machine holds a login; %s; way forward: register one with `"+accountRegisterAnyCommand+"` and log in to it with %s",
			beamsetting.AccountAuto, registeredNumbersText(accounts), c.loginStep("<n>"))
	}
	return chosen.account, newPickRecord(order, chosen.account.number, session, now), nil
}

// accountLaunch returns what a launch on account number does with CLAUDE_CONFIG_DIR, and the account to record.
// The launch exports the number's `~/.claude-account<n>`, expanded.
// A number whose directory resolves to the default one unsets the variable instead.
func (c *Claude) accountLaunch(number int) (accountEnv, launchedAccount, error) {
	home, err := c.homeDir()
	if err != nil {
		return accountEnv{}, launchedAccount{}, fmt.Errorf("resolve the home directory for the Claude config directory: %w", err)
	}
	dir := numberedConfigDir(home, number)
	launched := launchedAccount{ConfigDir: dir, Account: strconv.Itoa(number)}
	defaultDir := filepath.Join(home, claudeConfigDirName)
	if canonicalConfigDir(dir) == canonicalConfigDir(defaultDir) {
		launched.ConfigDir = defaultDir
		return accountEnv{unset: true}, launched, nil
	}
	return accountEnv{dir: dir}, launched, nil
}

// SetupWayForward implements shuttleengine.SetupScreenGuide.
// It names `lym claude login` for the account the run directory's record names, and for `<account>` with no record.
func (c *Claude) SetupWayForward(runDir string) string {
	account := "<account>"
	if launched, found, err := readLaunchedAccount(runDir); err == nil && found && launched.Account != "" {
		account = launched.Account
	}
	return "finish Claude's first-run setup and `/login` on the run's account with " + c.loginStep(account)
}

// rowConfigDir returns the config directory of the account the told worktree's row names, without writing.
// A worktree with no usable row reads as the default directory.
// A session an older build launched with no account keeps its transcript there.
func (c *Claude) rowConfigDir() (string, error) {
	account, err := c.rowAccount()
	if err != nil {
		return "", err
	}
	number, numbered := parseAccountNumber(account)
	if !numbered {
		home, err := c.homeDir()
		if err != nil {
			return "", fmt.Errorf("resolve the home directory for the Claude config directory: %w", err)
		}
		return filepath.Join(home, claudeConfigDirName), nil
	}
	_, launched, err := c.accountLaunch(number)
	if err != nil {
		return "", err
	}
	return launched.ConfigDir, nil
}

// launchConfigDir returns the config directory the told worktree's next launch runs under.
// It writes no account file.
// Stale usage readings of the hub's accounts are taken anew first, which sends requests and writes records.
// An engine told no worktree returns the directory of the account a launch with no row would take.
// A launch that would refuse reads as the row as it stands, since the launch refuses itself.
// So does a registry or a config that does not read.
// An auto pick may differ at the launch when the usage records change in between, or the launch takes a reading anew.
func (c *Claude) launchConfigDir() (string, error) {
	if c.worktree.Name == "" || c.worktree.AccountDir == "" {
		account, _, err := c.unboundAccount(activeLaunch{})
		if err != nil {
			return c.rowConfigDir()
		}
		_, launched, err := c.accountLaunch(account.number)
		if err != nil {
			return "", err
		}
		return launched.ConfigDir, nil
	}
	row, err := c.nextLaunchRow()
	if err != nil {
		return c.rowConfigDir()
	}
	_, launched, err := c.accountLaunch(row.number())
	if err != nil {
		return "", err
	}
	return launched.ConfigDir, nil
}

// nextLaunchRow returns the row the told worktree's next launch would settle, without writing it.
// Stale usage readings of the hub's accounts are taken anew first, which sends requests and writes records.
// The worktree is told and has an account directory.
func (c *Claude) nextLaunchRow() (accountRow, error) {
	accounts, letters, err := c.accountContext()
	if err != nil {
		return accountRow{}, err
	}
	candidates, _ := letters.hubCandidates(accounts)
	c.refreshStaleReadings(candidates)
	file, err := readAccountFile(c.worktree.AccountDir)
	if err != nil {
		return accountRow{}, fmt.Errorf("claudeengine: read the Claude account file: %w", err)
	}
	row, _, err := c.decideRow(file, accounts, letters, rowAtLaunch, c.accountSetting, activeLaunch{}, 0)
	return row, err
}

// AccountEnvNames returns the names of the environment variables that decide which account Claude Code runs on.
func AccountEnvNames() []string {
	return []string{claudeConfigDirEnv}
}

// AccountEnv implements shuttleengine.AccountKeeper.
// A number whose directory resolves to the default one unsets the variable.
func (c *Claude) AccountEnv() (map[string]string, bool, error) {
	if c.worktree.Name == "" || c.worktree.AccountDir == "" {
		return nil, false, nil
	}
	accounts, err := c.registeredAccounts()
	if err != nil || len(accounts) == 0 {
		return nil, false, err
	}
	number, err := c.sessionAccount(accounts)
	if err != nil {
		return nil, false, err
	}
	env, _, err := c.accountLaunch(number)
	if err != nil {
		return nil, false, err
	}
	return map[string]string{claudeConfigDirEnv: env.dir}, true, nil
}

// sessionAccount returns the number of the account the told worktree's sessions run on.
// It is the number of the worktree's row while accounts, the registered ones, hold it with a login.
// Otherwise it is the one the next launch would take.
func (c *Claude) sessionAccount(accounts []numberedAccount) (int, error) {
	held, err := c.rowAccount()
	if err != nil {
		return 0, err
	}
	number, _ := parseAccountNumber(held)
	if account, registered := findAccount(accounts, number); registered && loggedIn(runtime.GOOS, account) {
		return number, nil
	}
	row, err := c.nextLaunchRow()
	return row.number(), err
}

// AccountLetterOf implements shuttleengine.AccountKeeper.
// An env that leaves the variable unset or empty leads to the default config directory.
func (c *Claude) AccountLetterOf(env []string) (string, error) {
	home, err := c.homeDir()
	if err != nil {
		return "", fmt.Errorf("claudeengine: resolve the home directory for the Claude config directory: %w", err)
	}
	value := ""
	for _, entry := range env {
		if set, found := strings.CutPrefix(entry, claudeConfigDirEnv+"="); found {
			value = set
		}
	}
	dir := canonicalConfigDir(cmp.Or(value, filepath.Join(home, claudeConfigDirName)))
	accounts, letters, err := c.accountContext()
	if err != nil {
		return "", err
	}
	candidates, letterOf := letters.hubCandidates(accounts)
	for _, account := range candidates {
		if canonicalConfigDir(account.configDir) == dir {
			return letterOf[account.number], nil
		}
	}
	return "", nil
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
