// accountkeeper.go implements shuttleengine.AccountKeeper for the Claude engine: the pick of a new worktree's account.

package claudeengine

import (
	"fmt"
	"runtime"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// Compile-time proof that Claude can pick a worktree's account.
var _ shuttleengine.AccountKeeper = (*Claude)(nil)

// PickAccount picks the account the told worktree runs under, when the worktree is made on this machine.
// It loads claude.yaml and returns its error.
// It does nothing when the hub registers no account number or the worktree has no name.
// Otherwise it picks the registered account with the most quota left, with the pick's fallback on.
// The pick runs under one hold of the account file's lock.
// It drops the entry of every worktree the hub no longer holds.
// It keeps the entry when an earlier pick wrote it after this call began, so two picks at once leave one entry.
// With keepEntry set it also keeps an entry the file already holds.
// With no account to take it removes the worktree's entry, and the worktree runs as it would without accounts.
// A failure to read the hub's worktree names refuses the pick and writes nothing.
func (c *Claude) PickAccount(keepEntry bool) error {
	claude, err := loadConfigOrRefuse(c.dirs)
	if err != nil {
		return err
	}
	worktree := c.worktree
	if len(claude.RegisteredAccounts) == 0 || worktree.Name == "" {
		return nil
	}
	home, err := c.homeDir()
	if err != nil {
		return fmt.Errorf("claudeengine: resolve the home directory of the account directories: %w", err)
	}
	accounts := registeredAccounts(claude, home)
	noted := c.now()
	return updateAccountFile(worktree.AccountDir, func(file accountFile) (accountFile, error) {
		names, err := worktree.Names()
		if err != nil {
			return accountFile{}, fmt.Errorf("read the hub's worktree names: %w", err)
		}
		file = dropAbsentWorktrees(file, names)
		if file.Picked[worktree.Name].After(noted) {
			return file, nil
		}
		if _, held := file.Worktrees[worktree.Name]; keepEntry && held {
			return file, nil
		}
		usage, err := readUsage(worktree.AccountDir, accounts)
		if err != nil {
			return accountFile{}, err
		}
		written := c.now()
		account, ok := pickAccount(pickRequest{
			accounts: accounts,
			usage:    usage,
			loggedIn: func(account numberedAccount) bool { return loggedIn(runtime.GOOS, account) },
			fallback: true,
			now:      written,
		})
		if !ok {
			logger.Info("claudeengine: no registered Claude account holds a login, so the worktree has no entry", "worktree", worktree.Name)
			delete(file.Worktrees, worktree.Name)
			delete(file.Picked, worktree.Name)
			return file, nil
		}
		return withEntry(file, worktree.Name, account, written), nil
	})
}

// withEntry returns file with the worktree name's entry set to account, written at written.
func withEntry(file accountFile, name string, account numberedAccount, written time.Time) accountFile {
	if file.Worktrees == nil {
		file.Worktrees = map[string]string{}
	}
	if file.Picked == nil {
		file.Picked = map[string]time.Time{}
	}
	file.Worktrees[name] = account.id()
	file.Picked[name] = written
	return file
}

// dropAbsentWorktrees returns file without the entry of any worktree names does not list.
func dropAbsentWorktrees(file accountFile, names []string) accountFile {
	present := make(map[string]bool, len(names))
	for _, name := range names {
		present[name] = true
	}
	for name := range file.Worktrees {
		if !present[name] {
			delete(file.Worktrees, name)
		}
	}
	for name := range file.Picked {
		if !present[name] {
			delete(file.Picked, name)
		}
	}
	return file
}
