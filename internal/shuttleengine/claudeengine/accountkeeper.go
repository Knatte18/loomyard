// accountkeeper.go implements shuttleengine.AccountKeeper's worktree lifecycle for the Claude engine:
// the row a worktree takes when it is made and the removal of the row when it goes.

package claudeengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// Compile-time proof that Claude keeps each worktree's account.
var _ shuttleengine.AccountKeeper = (*Claude)(nil)

// PickAccount implements shuttleengine.AccountKeeper.
// It resolves the told worktree's account setting into the worktree's row in the account file.
// The resolution runs under one hold of the file's lock.
// It loads claude.yaml and returns its error, and does nothing for an engine told no worktree.
// The resolution replaces any row the worktree holds; with keepEntry set a usable row is kept unchecked.
// It runs whatever the number of registered accounts.
// It refuses a letter whose number is unregistered or holds no login, and a letter the hub's list lacks.
// It also refuses a number above 26, and auto with no logged-in account the hub's letters map to.
// A refusal writes nothing.
func (c *Claude) PickAccount(keepEntry bool) error {
	if _, err := c.loadAccountConfig(); err != nil {
		return err
	}
	if c.worktree.Name == "" || c.worktree.AccountDir == "" {
		return nil
	}
	mode := rowFresh
	if keepEntry {
		mode = rowKeep
	}
	_, err := c.settleRow(mode, c.accountSetting, activeLaunch{})
	return err
}

// HeldAccount implements shuttleengine.AccountKeeper.
// It reads the told worktree's row from the account file; a row that is not usable counts as none.
// The pick is the row's letter and account number, and a task worktree's pinned row reads as pinned.
// The letters are the hub's that map to the row's account number now.
// An account file or claude.yaml that does not read is an error.
// It writes no row.
// While the hub sets no list of letters it reads the machine's registry, seeding it on a machine that holds none.
func (c *Claude) HeldAccount() (shuttleengine.HeldAccount, bool, error) {
	if c.worktree.Name == "" || c.worktree.AccountDir == "" {
		return shuttleengine.HeldAccount{}, false, nil
	}
	file, err := readAccountFile(c.worktree.AccountDir)
	if err != nil {
		return shuttleengine.HeldAccount{}, false, fmt.Errorf("claudeengine: read the Claude account file: %w", err)
	}
	row, held := file.Rows[c.worktree.Name]
	if !held || !row.usable() {
		return shuttleengine.HeldAccount{}, false, nil
	}
	letters, err := c.lettersNow(row.number())
	if err != nil {
		return shuttleengine.HeldAccount{}, false, err
	}
	return shuttleengine.HeldAccount{
		Value:   row.Value,
		Pick:    shuttleengine.AccountPick{Letter: row.Letter, Number: row.number()},
		Pinned:  row.pinOf(c.worktree.Kind) != "",
		Letters: letters,
	}, true, nil
}

// DropAccount implements shuttleengine.AccountKeeper.
// It removes the told worktree's row from the account file under one hold of its lock.
// It does nothing for an engine told no worktree.
func (c *Claude) DropAccount() error {
	worktree := c.worktree
	if worktree.Name == "" || worktree.AccountDir == "" {
		return nil
	}
	return updateAccountFile(worktree.AccountDir, func(file accountFile) (accountFile, error) {
		delete(file.Rows, worktree.Name)
		return file, nil
	})
}
