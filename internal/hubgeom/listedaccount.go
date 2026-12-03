// listedaccount.go reads the account each running task runs on, as its account cell shows it.

package hubgeom

import (
	"errors"
	"fmt"
	"os"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// ListedAccounts returns the account each task of slugs runs on, by slug.
// It reads the row each task's worktree holds on this machine.
// The account is the row's account number, with the first hub letter that maps to that number now.
// A task whose worktree holds no row here runs on none and is left out.
// A task whose row does not read is marked unread, and failures joins the error of each.
func ListedAccounts(prime *lymcwd.Location, slugs []string) (accounts map[string]boardengine.ListedAccount, failures error) {
	accounts = make(map[string]boardengine.ListedAccount, len(slugs))
	for _, slug := range slugs {
		held, present, err := heldAccountOf(prime, slug)
		switch {
		case err != nil:
			failures = errors.Join(failures, fmt.Errorf("hubgeom: read the account of %q: %w", slug, err))
			accounts[slug] = boardengine.ListedAccount{Unread: true}
		case present:
			account := boardengine.ListedAccount{Number: held.Pick.Number}
			if len(held.Letters) > 0 {
				account.Letter = held.Letters[0]
			}
			accounts[slug] = account
		}
	}
	return accounts, failures
}

// heldAccountOf returns the account the worktree of slug holds on this machine.
// present is false when the worktree is not on this machine or holds no account.
func heldAccountOf(prime *lymcwd.Location, slug string) (held shuttleengine.HeldAccount, present bool, err error) {
	if _, err := os.Stat(fabricengine.WorktreePath(prime, slug)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return shuttleengine.HeldAccount{}, false, nil
		}
		return shuttleengine.HeldAccount{}, false, err
	}
	pair, err := lymcwd.NamedWorktree(prime.HubPath, slug)
	if err != nil {
		return shuttleengine.HeldAccount{}, false, err
	}
	keeper, ok := shuttleengines.AccountKeeper(fabricengine.ConfigDirs(pair), EngineWorktree(pair))
	if !ok {
		return shuttleengine.HeldAccount{}, false, nil
	}
	return keeper.HeldAccount()
}
