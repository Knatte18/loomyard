// accountkeeper.go implements shuttleengine.AccountKeeper's worktree lifecycle for the Claude engine:
// the row a worktree takes when it is made and the removal of the row when it goes.

package claudeengine

import (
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
// It refuses as a launch does.
// The refused cases are an unregistered number, a number with no login, and auto with no logged-in registered account.
// A refusal writes nothing.
func (c *Claude) PickAccount(keepEntry bool) error {
	claude, err := loadConfigOrRefuse(c.dirs)
	if err != nil {
		return err
	}
	if c.worktree.Name == "" || c.worktree.AccountDir == "" {
		return nil
	}
	mode := rowFresh
	if keepEntry {
		mode = rowKeep
	}
	_, err = c.settleRow(claude, mode, c.accountSetting)
	return err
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
