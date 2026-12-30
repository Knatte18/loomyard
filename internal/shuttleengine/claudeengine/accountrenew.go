// accountrenew.go renews, for the Claude engine, the account a run launched under.
// It checks that account against the told worktree's setting.
// It moves the run's record onto the account the setting resolves to now.

package claudeengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// RenewLaunchedAccount implements shuttleengine.AccountKeeper.
// The setting is read under the pin of the worktree's row.
// The fresh resolution settles the row as a launch would, but records an auto pick only when the run moves.
// A move that no launch followed is undone first, since the run's session still runs on the account before it.
// That move is then made again whatever always says, also after a renewal or a relaunch that failed.
func (c *Claude) RenewLaunchedAccount(runDir string, always bool) (shuttleengine.AccountRenewal, error) {
	if _, err := loadConfigOrRefuse(c.dirs); err != nil {
		return shuttleengine.AccountRenewal{}, err
	}
	if c.worktree.Name == "" || c.worktree.AccountDir == "" {
		return shuttleengine.AccountRenewal{}, errNoWorktreeTold
	}
	launched, recorded, err := readSessionAccount(runDir)
	if err != nil {
		return shuttleengine.AccountRenewal{}, err
	}
	launchedNumber, numbered := parseAccountNumber(launched.Account)
	numbered = numbered && recorded
	var renewal shuttleengine.AccountRenewal
	if !always && !launched.MoveOwed {
		reason, err := c.launchedAccountRefusal(launchedNumber, numbered)
		if err != nil || reason == "" {
			return renewal, err
		}
		renewal.Reason = reason
	}
	settled, err := c.writeSettledRow(rowAtLaunch, c.accountSetting, activeLaunch{}, 0)
	if err != nil {
		return renewal, err
	}
	row := settled.row
	if numbered && row.number() == launchedNumber {
		if !launched.MoveOwed {
			return renewal, nil
		}
		launched.MoveOwed = false
		return renewal, restoreLaunchedAccount(runDir, launched, recorded)
	}
	_, moved, err := c.accountLaunch(row.number())
	if err != nil {
		return renewal, err
	}
	moved.MovedFrom = &launched
	if err := writeLaunchedAccount(runDir, moved); err != nil {
		return renewal, fmt.Errorf("claudeengine: record the account the run in %s moves to: %w", runDir, err)
	}
	if settled.picked != nil {
		c.recordPick(*settled.picked)
	}
	renewal.Moved = true
	renewal.Account = shuttleengine.AccountPick{Letter: row.Letter, Number: row.number()}
	renewal.Restore = func() error {
		return errors.Join(restoreLaunchedAccount(runDir, launched, recorded), c.restoreRow(settled))
	}
	return renewal, nil
}

// readSessionAccount returns the account record of the session of the run in runDir, and reports whether there is one.
// It first undoes a move onto another account that no launch followed, and marks that move as owed.
func readSessionAccount(runDir string) (launchedAccount, bool, error) {
	launched, recorded, err := readLaunchedAccount(runDir)
	if err != nil {
		return launchedAccount{}, false, fmt.Errorf("claudeengine: read the account the run in %s launched under: %w", runDir, err)
	}
	if launched.MovedFrom == nil {
		return launched, recorded, nil
	}
	launched = *launched.MovedFrom
	recorded = launched != (launchedAccount{})
	// A run with no record holds no mark, and fails the check of its account anyway.
	launched.MoveOwed = recorded
	if err := restoreLaunchedAccount(runDir, launched, recorded); err != nil {
		return launchedAccount{}, false, err
	}
	return launched, recorded, nil
}

// restoreLaunchedAccount puts the account record of dir back to launched.
// With recorded false the directory held no record, so the record is removed.
func restoreLaunchedAccount(dir string, launched launchedAccount, recorded bool) error {
	if recorded {
		if err := writeLaunchedAccount(dir, launched); err != nil {
			return fmt.Errorf("claudeengine: restore the account record of the run in %s: %w", dir, err)
		}
		return nil
	}
	path := filepath.Join(dir, launchedAccountFileName)
	held, err := lock.AcquireWriteLock(lockPathOf(path))
	if err != nil {
		return fmt.Errorf("claudeengine: lock the account record of the run in %s: %w", dir, err)
	}
	defer func() { _ = held.Release() }()
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("claudeengine: remove the account record of the run in %s: %w", dir, err)
	}
	return nil
}

// launchedAccountRefusal returns why the account number a run launched under fails the told worktree's setting.
// The reason is empty when the number passes.
// numbered is false for a run that recorded no numbered account, which always fails.
// Under a letter the number must be the one the letter maps to on this machine.
// Under auto it must be a registered account the hub's letters map to, holding a login and blocked by no usage limit.
// Under auto it need not be the account an auto pick would take now,
// so that a shift in the pick's order alone never fails it.
func (c *Claude) launchedAccountRefusal(number int, numbered bool) (string, error) {
	if !numbered {
		return "the run recorded no numbered account it launched under", nil
	}
	accounts, letters, err := c.accountContext()
	if err != nil {
		return "", err
	}
	file, err := readAccountFile(c.worktree.AccountDir)
	if err != nil {
		return "", fmt.Errorf("claudeengine: read the Claude account file: %w", err)
	}
	value, err := c.accountSetting(file.Rows[c.worktree.Name].pinOf(c.worktree.Kind))
	if err != nil {
		return "", err
	}
	choice, err := letters.readChoice(value)
	if err != nil {
		return "", fmt.Errorf("claudeengine: the account setting of worktree %q: %w", c.worktree.Name, err)
	}
	if !choice.auto {
		if choice.number != number {
			return fmt.Sprintf("the run launched on account %d, but its setting %s maps to number %d on this machine", number, choice.letter, choice.number), nil
		}
		return "", nil
	}
	candidates, _ := letters.hubCandidates(accounts)
	account, candidate := findAccount(candidates, number)
	switch {
	case !candidate:
		return fmt.Sprintf("the run launched on account %d, which is no registered account the hub's letters map to", number), nil
	case !loggedIn(runtime.GOOS, account):
		return fmt.Sprintf("the run launched on account %d, which holds no login in %s", number, account.configDir), nil
	}
	usage, err := c.accountUsage([]numberedAccount{account})
	if err != nil {
		return "", err
	}
	if record := usage[account.id()]; !hasHeadroom(record, c.now()) {
		return fmt.Sprintf("the run launched on account %d, which a usage limit blocks until %s", number, record.BlockedUntil.UTC().Format(time.RFC3339)), nil
	}
	return "", nil
}
