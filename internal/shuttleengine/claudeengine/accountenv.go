// accountenv.go renders what a launch does with CLAUDE_CONFIG_DIR for the account it runs under.
// It also records the account a run launched under in the run directory.

package claudeengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/state"
)

// launchedAccountFileName is the record, in a run's or an opened session's directory, of the account it launched under.
const launchedAccountFileName = "account.json"

// claudeTmpDirEnv names the variable that moves Claude Code's temp directory.
const claudeTmpDirEnv = "CLAUDE_CODE_TMPDIR"

// stateHomeEnv names the XDG Base Directory variable Claude Code finds its state directory under.
const stateHomeEnv = "XDG_STATE_HOME"

// stateHomeAreaDirName names the directory a launch in a closed area exports as Claude Code's state home.
// It lies in the area's own directory.
// Claude Code cannot create its default one in the home directory there.
const stateHomeAreaDirName = "claude-state"

// accountEnv is what a launch line does with CLAUDE_CONFIG_DIR.
// The zero value does nothing.
type accountEnv struct {
	// dir is the config directory the line exports; empty exports nothing.
	dir string
	// tmpDir is the temp directory the line exports beside dir; empty exports none.
	// It is set only together with dir.
	tmpDir string
	// stateHome is the state home the line sets on the Claude command alone; empty sets none.
	// It is set only together with tmpDir.
	stateHome string
	// unset makes the line remove the variable, for an account on Claude Code's default directory.
	// Setting it there would move Claude Code's `.claude.json`.
	unset bool
}

// statement returns the standalone statement that applies the config and temp directories, empty when it does nothing.
// It leaves the state home out, so the shell it runs in keeps its own.
func (e accountEnv) statement(sh shell.Shell) string {
	switch {
	case e.tmpDir != "":
		return sh.Chain(sh.ExportEnv(claudeConfigDirEnv, e.dir), sh.ExportEnv(claudeTmpDirEnv, e.tmpDir))
	case e.dir != "":
		return sh.ExportEnv(claudeConfigDirEnv, e.dir)
	case e.unset:
		return sh.UnsetEnv(claudeConfigDirEnv)
	}
	return ""
}

// withStateHome returns cmd with the state home set for that command, and cmd itself when there is none.
func (e accountEnv) withStateHome(sh shell.Shell, cmd string) string {
	if e.stateHome == "" {
		return cmd
	}
	return sh.WithEnv(stateHomeEnv, e.stateHome, cmd)
}

// wrap returns cmd with the environment applied to it.
// An exported directory wraps the line outermost, and the unset runs as a statement ahead of it.
func (e accountEnv) wrap(sh shell.Shell, cmd string) string {
	cmd = e.withStateHome(sh, cmd)
	if e.tmpDir != "" {
		cmd = sh.WithEnv(claudeTmpDirEnv, e.tmpDir, cmd)
	}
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
}

// known reports whether the record names an account number, or the `default` an older build recorded.
// Any other account, such as a name an older record holds, counts as no recorded account.
func (l launchedAccount) known() bool {
	_, numbered := parseAccountNumber(l.Account)
	return numbered || l.Account == beamsetting.AccountLegacyDefault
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
// A resume among them picks as for a session of no known kind,
// so its kind and model never set it apart from a pick made for its transcript before they were told.
// A record on `default` or on a number the registry no longer holds counts as none.
// A fresh launch of a told worktree settles and writes the row, and a refused resolution refuses the launch.
// One that may take a reservation takes its worktree's first.
// An auto setting then runs on the reserved account while it is usable, and the launch id is the reservation's id.
// A launch that settles on another account releases the reservation instead.
// An engine told no worktree runs on auto over every registered account, and refuses when none holds a login.
// Every launch sets or unsets the variable, so no CLAUDE_CONFIG_DIR of the env module reaches a session.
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
		account, picked, err := c.unboundAccount(launch.session, true)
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
	return env, launched, err == nil, err
}

// unboundAccount returns the account a launch with no worktree row runs under, auto over every registered account.
// It also returns the record of that pick for session, without writing it.
// The pick judges the machine-wide usage records, sample logs and session ledger.
// takeReadings first takes the stale usage readings of the accounts; without it the stored ones are judged.
// With no registered account holding a login it refuses, naming the verbs that register and log in one.
func (c *Claude) unboundAccount(session activeLaunch, takeReadings bool) (numberedAccount, pickRecord, error) {
	accounts, err := c.registeredAccounts()
	if err != nil {
		return numberedAccount{}, pickRecord{}, err
	}
	judge := c.judgeStoredAccounts
	if takeReadings {
		judge = c.judgeAccounts
	}
	forecasts, pacing, err := judge(accounts)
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

// defaultAreaAccount is the number areaConfigDir takes for the default account; registered numbers start at 1.
const defaultAreaAccount = 0

// areaConfigDir returns the config directory of account number inside a closed area, and false outside every area.
// The default account's directory is the area's `claude`, and a numbered account's is `claude-<n>`.
func (c *Claude) areaConfigDir(number int) (dir string, inside bool, err error) {
	if c.areaDir == nil {
		return "", false, nil
	}
	name := engineName
	if number != defaultAreaAccount {
		name += "-" + strconv.Itoa(number)
	}
	dir, inside, err = c.areaDir(name)
	if err != nil {
		return "", inside, fmt.Errorf("claudeengine: resolve the area's Claude config directory: %w", err)
	}
	return dir, inside, nil
}

// accountConfigDir returns the config directory a session on account number reads, and whether it lies in a closed area.
// Outside every area it is the number's `~/.claude-account<n>` under home.
// Inside one it is the area's directory of the account, the default account's for a number on the default directory.
func (c *Claude) accountConfigDir(home string, number int) (dir string, inArea bool, err error) {
	dir = numberedConfigDir(home, number)
	areaNumber := number
	if canonicalConfigDir(dir) == canonicalConfigDir(filepath.Join(home, claudeConfigDirName)) {
		areaNumber = defaultAreaAccount
	}
	areaDir, inside, err := c.areaConfigDir(areaNumber)
	if err != nil || !inside {
		return dir, false, err
	}
	return areaDir, true, nil
}

// accountLaunch returns what a launch on account number does with CLAUDE_CONFIG_DIR, and the account to record.
// The launch exports the number's `~/.claude-account<n>`, expanded.
// A number whose directory resolves to the default one unsets the variable instead.
// Inside a closed area every number exports its directory under the area's own, the default account's included,
// and the launch exports Claude Code's temp directory at the area's temp root.
// It also sets Claude Code's state home to the area's `claude-state`.
// It does so only when the area's environment names lym's own state base.
// Without one, every lym call a tool of the session runs would move its state there too.
// There it first marks Claude Code's onboarding done in that directory.
func (c *Claude) accountLaunch(number int) (accountEnv, launchedAccount, error) {
	home, err := c.homeDir()
	if err != nil {
		return accountEnv{}, launchedAccount{}, fmt.Errorf("resolve the home directory for the Claude config directory: %w", err)
	}
	dir, inArea, err := c.accountConfigDir(home, number)
	if err != nil {
		return accountEnv{}, launchedAccount{}, err
	}
	launched := launchedAccount{ConfigDir: dir, Account: strconv.Itoa(number)}
	if inArea {
		if err := markOnboardingDone(dir); err != nil {
			return accountEnv{}, launchedAccount{}, err
		}
		root, err := lymtemp.ProcessRoot()
		if err != nil {
			return accountEnv{}, launchedAccount{}, fmt.Errorf("claudeengine: open the temp root for Claude Code's temp directory: %w", err)
		}
		env := accountEnv{dir: dir, tmpDir: root.Path()}
		if filepath.IsAbs(c.lymStateHome) {
			env.stateHome, _, err = c.areaDir(stateHomeAreaDirName)
			if err != nil {
				return accountEnv{}, launchedAccount{}, fmt.Errorf("claudeengine: resolve the area's Claude state home: %w", err)
			}
		}
		return env, launched, nil
	}
	defaultDir := filepath.Join(home, claudeConfigDirName)
	if canonicalConfigDir(dir) == canonicalConfigDir(defaultDir) {
		launched.ConfigDir = defaultDir
		return accountEnv{unset: true}, launched, nil
	}
	return accountEnv{dir: dir}, launched, nil
}

// claudeStateFileName is Claude Code's own state file in a config directory.
const claudeStateFileName = ".claude.json"

// onboardingDoneKey is the key of Claude Code's state file that marks its first-run setup done.
const onboardingDoneKey = "hasCompletedOnboarding"

// markOnboardingDone sets onboardingDoneKey to true in the state file of the config directory dir.
// It creates dir, at mode 0o700, and the file when absent, and keeps every other key of a file it rewrites.
// It leaves a file that already sets the key to true untouched.
// It refuses a file that is not valid JSON, leaving it as it is and naming the step that repairs it.
// Claude Code opens a directory whose onboarding is not done on its theme picker, which no run answers,
// and an area's config directory starts empty.
func markOnboardingDone(dir string) error {
	path := filepath.Join(dir, claudeStateFileName)
	current, _, err := state.ReadJSON[map[string]json.RawMessage](path, lockPathOf(path))
	if errors.Is(err, state.ErrDecode) {
		return fmt.Errorf("claudeengine: Claude Code's state file %s is not valid JSON: %w; way forward: repair or remove %s, which Claude Code rebuilds, then run the step again", path, err, path)
	}
	if err != nil {
		return fmt.Errorf("claudeengine: read Claude Code's state file %s: %w", path, err)
	}
	if string(current[onboardingDoneKey]) == "true" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("claudeengine: create the Claude config directory %s: %w", dir, err)
	}
	err = state.UpdateJSON(path, lockPathOf(path), func(fields map[string]json.RawMessage, _ bool) (map[string]json.RawMessage, error) {
		if fields == nil {
			fields = map[string]json.RawMessage{}
		}
		fields[onboardingDoneKey] = json.RawMessage("true")
		return fields, nil
	})
	if err != nil {
		return fmt.Errorf("claudeengine: mark Claude Code's onboarding done in %s: %w", path, err)
	}
	return nil
}

// SetupWayForward implements shuttleengine.SetupScreenGuide.
// It names `lym claude login` for the account the run directory's record names, and for `<account>` with no record:
// that verb opens Claude on the account's config directory, where the operator finishes its first-run setup and logs in.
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
		if dir, inside, err := c.areaConfigDir(defaultAreaAccount); err != nil || inside {
			return dir, err
		}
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
// takeReadings first takes the stale usage readings of the hub's accounts, which sends requests and writes records.
// It decides the row the launch would settle from the account file and the account setting.
// An engine told no worktree decides the account a launch with no row would take.
// A launch that would refuse reads as the row as it stands, since the launch refuses itself.
// So does a registry or a config that does not read.
// An auto pick may differ at the launch when the usage records change in between, or the launch takes a reading anew.
func (c *Claude) launchConfigDir(takeReadings bool) (string, error) {
	if c.worktree.Name == "" || c.worktree.AccountDir == "" {
		account, _, err := c.unboundAccount(activeLaunch{}, takeReadings)
		if err != nil {
			return c.rowConfigDir()
		}
		_, launched, err := c.accountLaunch(account.number)
		if err != nil {
			return "", err
		}
		return launched.ConfigDir, nil
	}
	accounts, letters, err := c.accountContext()
	if err != nil {
		return c.rowConfigDir()
	}
	if takeReadings {
		candidates, _ := letters.hubCandidates(accounts)
		c.refreshStaleReadings(candidates)
	}
	file, err := readAccountFile(c.worktree.AccountDir)
	if err != nil {
		return "", fmt.Errorf("read the Claude account file: %w", err)
	}
	row, _, err := c.decideRow(file, accounts, letters, rowAtLaunch, c.accountSetting, activeLaunch{}, 0)
	if err != nil {
		return c.rowConfigDir()
	}
	_, launched, err := c.accountLaunch(row.number())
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
