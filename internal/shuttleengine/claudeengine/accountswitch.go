// accountswitch.go implements the account switch of the Claude engine:
// the record of a usage limit against an account, and the move of an auto run to another account.

package claudeengine

import (
	"fmt"
	"runtime"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// Compile-time proof that Claude can switch a worktree's account at a usage limit.
var _ shuttleengine.AccountSwitcher = (*Claude)(nil)

// SwitchAccount blocks the account the run in runDir launched under, and moves an `auto` run to another account.
// The block stands in that account's machine-wide usage record until the reset the turn end's usage limit states,
// so a pick in every hub of the machine passes it over.
// A limit that states no reset blocks for the usage-limit fallback duration from now.
// A block already stored for a later time stays.
// A run that recorded no account, or one an older build named otherwise, blocks nothing.
// A run an older build launched on `default` records no block either, since no usage record is read for `default`.
// Only a run whose worktree's account setting resolves to auto switches, whatever its row says;
// a letter, a setting that does not resolve and an unnamed worktree report false and wait.
// The setting is read under the pin of the worktree's row.
// The run then takes the first unblocked logged-in account of the pick's candidate order for a session of no known kind.
// The candidates are the accounts the hub's letters map to, except the launched one.
// The launched one is the recorded number, or the row's own account when no number is recorded.
// A task's run passes over an account kept for the hub's orchs, past their reserve, while another account admits it.
// A switch rewrites the run directory's record to that account, so a resume of the run stays on it.
// It also writes the row's pick record, its letter and account, with `auto` as its value and its pin kept,
// adds the pick's record to the session ledger, and reports true.
// It tells the worktree when the row moved it to another account.
// With none eligible it changes nothing and reports false.
func (c *Claude) SwitchAccount(runDir string, turnEnd shuttleengine.Event) (bool, error) {
	if _, err := loadConfigOrRefuse(c.dirs); err != nil {
		return false, err
	}
	launched, recorded, err := readLaunchedAccount(runDir)
	if err != nil {
		return false, fmt.Errorf("claudeengine: read the account the run in %s launched under: %w", runDir, err)
	}
	recorded = recorded && launched.known()
	if recorded && launched.Account != beamsetting.AccountLegacyDefault {
		until := c.TurnEndActivity(turnEnd).UsageLimit.ResetsAt
		if until.IsZero() {
			until = c.now().Add(shuttleengine.UsageLimitFallback)
		}
		dir, err := c.machineDir()
		if err != nil {
			return false, err
		}
		if err := recordBlocked(dir, launched.Account, until); err != nil {
			return false, fmt.Errorf("claudeengine: record the usage limit of account %s: %w", launched.Account, err)
		}
	}
	worktree := c.worktree
	if worktree.Name == "" || worktree.AccountDir == "" {
		return false, nil
	}
	accounts, letters, err := c.accountContext()
	if err != nil {
		return false, err
	}
	file, err := readAccountFile(worktree.AccountDir)
	if err != nil {
		return false, fmt.Errorf("claudeengine: read the Claude account file: %w", err)
	}
	row := file.Rows[worktree.Name]
	value, err := c.accountSetting(row.pinOf(worktree.Kind))
	if err != nil {
		return false, nil
	}
	if choice, err := letters.readChoice(value); err != nil || !choice.auto {
		return false, nil
	}

	excluded := 0
	if number, numbered := parseAccountNumber(launched.Account); recorded && numbered {
		excluded = number
	} else if row.usable() {
		excluded = row.number()
	}
	candidates, letterOf := letters.hubCandidates(accounts)
	forecasts, pacing, err := c.judgeAccounts(candidates)
	if err != nil {
		return false, err
	}
	now := c.now()
	holdsLogin := func(account numberedAccount) bool { return loggedIn(runtime.GOOS, account) }
	order := holdOrchReserve(orderCandidates(forecasts, activeLaunch{}, pacing, now), c.orchReserveAccounts(file), excluded, pacing, holdsLogin)
	chosen, ok := pickAccount(pickRequest{
		candidates: order,
		loggedIn:   holdsLogin,
		exclude:    excluded,
		now:        now,
	})
	if !ok {
		return false, nil
	}
	_, moved, err := c.accountLaunch(chosen.account.number)
	if err != nil {
		return false, err
	}
	var before, after accountRow
	err = updateAccountFile(worktree.AccountDir, func(file accountFile) (accountFile, error) {
		held := file.Rows[worktree.Name]
		before = held
		held.Value, held.Letter, held.Account = beamsetting.AccountAuto, letterOf[chosen.account.number], chosen.account.id()
		if file.Rows == nil {
			file.Rows = map[string]accountRow{}
		}
		file.Rows[worktree.Name] = held
		after = held
		return file, nil
	})
	if err != nil {
		return false, fmt.Errorf("claudeengine: switch the account of worktree %q: %w", worktree.Name, err)
	}
	c.tellAccountMoved(before, after)
	if err := writeLaunchedAccount(runDir, moved); err != nil {
		return false, fmt.Errorf("claudeengine: record the account the run in %s moved to: %w", runDir, err)
	}
	c.recordPick(newPickRecord(order, chosen.account.number, activeLaunch{}, now))
	return true, nil
}
