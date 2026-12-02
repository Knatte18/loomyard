// accountswitch.go implements shuttleengine.AccountSwitcher for the Claude engine:
// the record of a usage limit against an account, and the move of an auto worktree to another account.

package claudeengine

import (
	"fmt"
	"runtime"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// Compile-time proof that Claude can switch a worktree's account at a usage limit.
var _ shuttleengine.AccountSwitcher = (*Claude)(nil)

// SwitchAccount implements shuttleengine.AccountSwitcher.
// It reads the account number the run in runDir launched under.
// It blocks that account in its machine-wide usage record until the reset the turn end's usage limit states,
// so a pick in every hub of the machine passes it over.
// A limit that states no reset blocks for shuttleengine.UsageLimitFallback from now.
// A block already stored for a later time stays.
// A run that recorded no account, or one an older build named otherwise, blocks nothing.
// A run an older build launched on `default` records no block either, since no usage record is read for `default`.
// Only a worktree whose row says auto switches; a fixed row, a missing one and an unnamed worktree report false and wait.
// An auto row's launched account is the recorded one, or the row's own account when none is recorded.
// It decides under one hold of the account file's lock.
// The row may already name another account with headroom, as after a sibling session's switch;
// then it writes nothing and reports true.
// Otherwise it takes the first unblocked logged-in account of the pick's candidate order for a session of no known kind.
// The candidates are the accounts the hub's letters map to, except the launched one.
// The pick's fallback is off.
// It writes that account and its letter into the row, which keeps auto, and reports true.
// With none eligible it changes nothing and reports false.
func (c *Claude) SwitchAccount(runDir string, turnEnd shuttleengine.Event) (bool, error) {
	if _, err := c.loadAccountConfig(); err != nil {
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
	candidates, letterOf := letters.hubCandidates(accounts)

	switched := false
	var picked *pickRecord
	err = updateAccountFile(worktree.AccountDir, func(file accountFile) (accountFile, error) {
		row, held := file.Rows[worktree.Name]
		if !held || !row.usable() || row.Value != beamsetting.AccountAuto {
			return file, nil
		}
		launchedAccount := row.Account
		if recorded {
			launchedAccount = launched.Account
		}
		usage, err := c.accountUsage(accounts)
		if err != nil {
			return accountFile{}, err
		}
		now := c.now()
		if row.Account != launchedAccount {
			number, _ := parseAccountNumber(row.Account)
			if current, registered := findAccount(accounts, number); registered && hasHeadroom(usage[current.id()], now) {
				switched = true
				return file, nil
			}
		}
		excluded, _ := parseAccountNumber(launchedAccount)
		forecasts, pacing, err := c.judgeAccounts(candidates)
		if err != nil {
			return accountFile{}, err
		}
		order := orderCandidates(forecasts, activeLaunch{}, pacing, now)
		chosen, ok := pickAccount(pickRequest{
			candidates: order,
			loggedIn:   func(account numberedAccount) bool { return loggedIn(runtime.GOOS, account) },
			exclude:    excluded,
			now:        now,
		})
		if !ok {
			return file, nil
		}
		switched = true
		record := newPickRecord(order, chosen.account.number, activeLaunch{}, now)
		picked = &record
		row.Letter = letterOf[chosen.account.number]
		row.Account = chosen.account.id()
		file.Rows[worktree.Name] = row
		return file, nil
	})
	if err != nil {
		return false, fmt.Errorf("claudeengine: switch the account of worktree %q: %w", worktree.Name, err)
	}
	if picked != nil {
		c.recordPick(*picked)
	}
	return switched, nil
}
