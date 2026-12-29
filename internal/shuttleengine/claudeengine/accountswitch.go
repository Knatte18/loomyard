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
// The block stands until the reset the turn end's usage limit states, and every hub of the machine passes it over.
// Only a run whose worktree's account setting resolves to auto switches, whatever its row says;
// a letter, a setting that does not resolve and an unnamed worktree report false and wait.
// A row that changes during the call, such as by a pin, is never overwritten: the call decides anew from it.
// A switch moves the worktree's row and the run directory's record to the new account and reports true,
// so a resume of the run stays on it.
// It also adds the pick's record to the session ledger.
// With no eligible account it moves nothing and reports false.
func (c *Claude) SwitchAccount(runDir string, turnEnd shuttleengine.Event) (bool, error) {
	if _, err := loadConfigOrRefuse(c.dirs); err != nil {
		return false, err
	}
	launched, _, err := readLaunchedAccount(runDir)
	if err != nil {
		return false, fmt.Errorf("claudeengine: read the account the run in %s launched under: %w", runDir, err)
	}
	if err := c.blockLaunchedAccount(launched, turnEnd); err != nil {
		return false, err
	}
	worktree := c.worktree
	if worktree.Name == "" || worktree.AccountDir == "" {
		return false, nil
	}
	accounts, letters, err := c.accountContext()
	if err != nil {
		return false, err
	}
	for {
		file, err := readAccountFile(worktree.AccountDir)
		if err != nil {
			return false, fmt.Errorf("claudeengine: read the Claude account file: %w", err)
		}
		next, ok, err := c.pickSwitch(file, accounts, letters, launched)
		if err != nil || !ok {
			return false, err
		}
		_, moved, err := c.accountLaunch(next.row.number())
		if err != nil {
			return false, err
		}
		replaced, err := c.replaceRow(file.Rows[worktree.Name], next.row)
		if err != nil {
			return false, fmt.Errorf("claudeengine: switch the account of worktree %q: %w", worktree.Name, err)
		}
		if !replaced {
			continue
		}
		if err := writeLaunchedAccount(runDir, moved); err != nil {
			return false, fmt.Errorf("claudeengine: record the account the run in %s moved to: %w", runDir, err)
		}
		c.recordPick(next.picked)
		return true, nil
	}
}

// blockLaunchedAccount blocks the account launched names until the reset the turn end's usage limit states.
// The block stands in that account's machine-wide usage record.
// A limit that states no reset blocks for the usage-limit fallback duration from now.
// A block already stored for a later time stays.
// A record that names no account number blocks nothing.
func (c *Claude) blockLaunchedAccount(launched launchedAccount, turnEnd shuttleengine.Event) error {
	if _, numbered := parseAccountNumber(launched.Account); !numbered {
		return nil
	}
	until := c.TurnEndActivity(turnEnd).UsageLimit.ResetsAt
	if until.IsZero() {
		until = c.now().Add(shuttleengine.UsageLimitFallback)
	}
	dir, err := c.machineDir()
	if err != nil {
		return err
	}
	if err := recordBlocked(dir, launched.Account, until); err != nil {
		return fmt.Errorf("claudeengine: record the usage limit of account %s: %w", launched.Account, err)
	}
	return nil
}

// switchPick is the account a switch takes: the row the worktree is to hold, and the pick's record.
type switchPick struct {
	row    accountRow
	picked pickRecord
}

// pickSwitch returns the account an `auto` run launched under launched moves to.
// It reads the worktree's row and the orchs' accounts from file, the account file's content.
// It reports false when the setting is not auto or does not resolve, and when no account is eligible.
// The setting is read under the pin of the worktree's row.
// It takes the first unblocked logged-in account of the pick's candidate order for a session of no known kind.
// The candidates are the accounts the hub's letters map to, except the launched one:
// the number launched names, or the row's own account when it names none.
// A task's run passes over an account kept for the hub's orchs, past their reserve, while another account admits it.
// The row's value is `auto`, and its other marks are those of the row file holds.
func (c *Claude) pickSwitch(file accountFile, accounts []numberedAccount, letters letterMap, launched launchedAccount) (switchPick, bool, error) {
	row := file.Rows[c.worktree.Name]
	value, err := c.accountSetting(row.pinOf(c.worktree.Kind))
	if err != nil {
		return switchPick{}, false, nil
	}
	if choice, err := letters.readChoice(value); err != nil || !choice.auto {
		return switchPick{}, false, nil
	}

	excluded, numbered := parseAccountNumber(launched.Account)
	if !numbered {
		excluded = row.usableNumber()
	}
	candidates, letterOf := letters.hubCandidates(accounts)
	forecasts, pacing, err := c.judgeAccounts(candidates)
	if err != nil {
		return switchPick{}, false, err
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
		return switchPick{}, false, nil
	}
	row.Value, row.Letter, row.Account = beamsetting.AccountAuto, letterOf[chosen.account.number], chosen.account.id()
	return switchPick{row: row, picked: newPickRecord(order, chosen.account.number, activeLaunch{}, now)}, true, nil
}

// replaceRow writes next as the told worktree's row and reports whether it did.
// It leaves a row that is no longer judged, the zero row for none, as it is and reports false.
// It tells the worktree when the row moved it to another account.
func (c *Claude) replaceRow(judged, next accountRow) (bool, error) {
	name := c.worktree.Name
	replaced := false
	err := updateAccountFile(c.worktree.AccountDir, func(file accountFile) (accountFile, error) {
		if file.Rows[name] != judged {
			return file, nil
		}
		replaced = true
		if file.Rows == nil {
			file.Rows = map[string]accountRow{}
		}
		file.Rows[name] = next
		return file, nil
	})
	if err != nil || !replaced {
		return false, err
	}
	c.tellAccountMoved(judged, next)
	return true, nil
}
