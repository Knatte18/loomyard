// accountswitch.go implements shuttleengine.AccountSwitcher for the Claude engine:
// the record of a usage limit against an account, and the move of the worktree to another account.

package claudeengine

import (
	"fmt"
	"runtime"
	"time"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// Compile-time proof that Claude can switch a worktree's account at a usage limit.
var _ shuttleengine.AccountSwitcher = (*Claude)(nil)

// usageLimitFallback is how long a usage limit whose message states no reset blocks its account.
const usageLimitFallback = 30 * time.Minute

// SwitchAccount implements shuttleengine.AccountSwitcher.
// It reads the account the run in runDir launched under.
// A session that launched under no known account records nothing and reports false.
// It blocks that account until the reset the turn end's usage limit states.
// When the limit states none, the block lasts usageLimitFallback from now.
// A block already stored for a later time stays.
// It reports false for a session that did not launch under a registered number, and for an unnamed worktree.
// Otherwise it decides under one hold of the account file's lock.
// The worktree may already resolve to another account with headroom, as after a sibling session's switch.
// Then it writes nothing and reports true.
// Otherwise it picks the registered account with the most quota left but the launched one, with the pick's fallback off.
// It writes that account as the worktree's entry and reports true.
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
	worktree := c.worktree
	if !recorded || launched.Account == "" || worktree.AccountDir == "" {
		return false, nil
	}

	until := c.TurnEndActivity(turnEnd).UsageLimit.ResetsAt
	if until.IsZero() {
		until = c.now().Add(usageLimitFallback)
	}
	if err := recordBlocked(worktree.AccountDir, launched.Account, until); err != nil {
		return false, fmt.Errorf("claudeengine: record the usage limit of account %s: %w", launched.Account, err)
	}
	launchedNumber, numbered := parseAccountNumber(launched.Account)
	if worktree.Name == "" || !numbered {
		return false, nil
	}
	home, err := c.homeDir()
	if err != nil {
		return false, fmt.Errorf("claudeengine: resolve the home directory of the account directories: %w", err)
	}
	accounts := registeredAccounts(claude, home)

	switched := false
	err = updateAccountFile(worktree.AccountDir, func(file accountFile) (accountFile, error) {
		usage, err := readUsage(worktree.AccountDir, accounts)
		if err != nil {
			return accountFile{}, err
		}
		now := c.now()
		if resolved, ok := resolveAccount(accounts, worktree, file); ok && resolved.number != launchedNumber && hasHeadroom(resolved, usage[resolved.id()], now) {
			switched = true
			return file, nil
		}
		account, ok := pickAccount(pickRequest{
			accounts: accounts,
			usage:    usage,
			loggedIn: func(account numberedAccount) bool { return loggedIn(runtime.GOOS, account) },
			exclude:  launchedNumber,
			now:      now,
		})
		if !ok {
			return file, nil
		}
		switched = true
		return withEntry(file, worktree.Name, account, now), nil
	})
	if err != nil {
		return false, fmt.Errorf("claudeengine: switch the account of worktree %q: %w", worktree.Name, err)
	}
	return switched, nil
}
