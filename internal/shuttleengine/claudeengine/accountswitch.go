// accountswitch.go implements shuttleengine.AccountSwitcher for the Claude engine:
// the record of a usage limit against an account, and the move of an auto worktree to another account.

package claudeengine

import (
	"fmt"
	"runtime"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// Compile-time proof that Claude can switch a worktree's account at a usage limit.
var _ shuttleengine.AccountSwitcher = (*Claude)(nil)

// usageLimitFallback is how long a usage limit whose message states no reset blocks its account.
const usageLimitFallback = 30 * time.Minute

// SwitchAccount implements shuttleengine.AccountSwitcher.
// It reads the account the run in runDir launched under: `default` or a number.
// It blocks that account until the reset the turn end's usage limit states.
// A limit that states no reset blocks for usageLimitFallback from now.
// A block already stored for a later time stays.
// A run that recorded no account, or one an older build named otherwise, blocks nothing.
// Only a worktree whose row says auto switches; a fixed row, a missing one and an unnamed worktree report false and wait.
// An auto row's launched account is the recorded one, or the row's own account when none is recorded.
// It decides under one hold of the account file's lock.
// The row may already name another account with headroom, as after a sibling session's switch;
// then it writes nothing and reports true.
// Otherwise it picks the registered account with the most quota left but the launched one, with the pick's fallback off.
// It writes that account into the row, which keeps auto, and reports true.
// With none eligible it changes nothing and reports false.
func (c *Claude) SwitchAccount(runDir string, turnEnd shuttleengine.Event) (bool, error) {
	claude, err := loadConfigOrRefuse(c.dirs)
	if err != nil {
		return false, err
	}
	launched, recorded, err := readLaunchedAccount(runDir)
	if err != nil {
		return false, fmt.Errorf("claudeengine: read the account the run in %s launched under: %w", runDir, err)
	}
	recorded = recorded && launched.known()
	worktree := c.worktree
	if worktree.AccountDir == "" {
		return false, nil
	}
	if recorded {
		until := c.TurnEndActivity(turnEnd).UsageLimit.ResetsAt
		if until.IsZero() {
			until = c.now().Add(usageLimitFallback)
		}
		if err := recordBlocked(worktree.AccountDir, launched.Account, until); err != nil {
			return false, fmt.Errorf("claudeengine: record the usage limit of account %s: %w", launched.Account, err)
		}
	}
	if worktree.Name == "" {
		return false, nil
	}
	home, err := c.homeDir()
	if err != nil {
		return false, fmt.Errorf("claudeengine: resolve the home directory of the account directories: %w", err)
	}
	accounts := registeredAccounts(claude, home)

	switched := false
	err = updateAccountFile(worktree.AccountDir, func(file accountFile) (accountFile, error) {
		row, held := file.Rows[worktree.Name]
		if !held || !row.usable() || row.Value != beamsetting.AccountAuto {
			return file, nil
		}
		launchedAccount := row.Account
		if recorded {
			launchedAccount = launched.Account
		}
		usage, err := readUsage(worktree.AccountDir, accounts)
		if err != nil {
			return accountFile{}, err
		}
		now := c.now()
		if row.Account != launchedAccount {
			number, _ := parseAccountNumber(row.Account)
			if current, registered := findAccount(accounts, number); registered && hasHeadroom(current, usage[current.id()], now) {
				switched = true
				return file, nil
			}
		}
		excluded, _ := parseAccountNumber(launchedAccount)
		account, ok := pickAccount(pickRequest{
			accounts: accounts,
			usage:    usage,
			loggedIn: func(account numberedAccount) bool { return loggedIn(runtime.GOOS, account) },
			exclude:  excluded,
			now:      now,
		})
		if !ok {
			return file, nil
		}
		switched = true
		row.Account = account.id()
		file.Rows[worktree.Name] = row
		return file, nil
	})
	if err != nil {
		return false, fmt.Errorf("claudeengine: switch the account of worktree %q: %w", worktree.Name, err)
	}
	return switched, nil
}
