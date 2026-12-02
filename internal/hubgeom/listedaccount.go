// listedaccount.go resolves the account each board entry uses, as its account cell shows it.

package hubgeom

import (
	"errors"
	"fmt"
	"os"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// ListedEntry names one board entry whose account cell is resolved.
type ListedEntry struct {
	// Slug is the entry's slug; boardengine.RootSubject names the root, which resolves the prime alone.
	Slug string
	// Kind is the entry's kind; only a task's worktree holds an account row.
	Kind string
}

// ListedAccounts returns the account cell of each entry by slug, from the board's entries tasks.
// An entry's account is the one its chain of project links resolves, as its runs read it:
// a task's, read through its worktree's pin on this machine, and the root's orch's.
// A value from above the entry is marked inherited.
// A task whose worktree holds a row on this machine also shows the letter its latest session took.
// A beam whose worktree is not on this machine stops the resolution and is named in the cell.
// An entry that does not resolve is marked unread, and failures joins the error of each.
func ListedAccounts(prime *lymcwd.Location, tasks []boardengine.Task, entries []ListedEntry) (accounts map[string]boardengine.ListedAccount, failures error) {
	accounts = make(map[string]boardengine.ListedAccount, len(entries))
	for _, entry := range entries {
		account, err := listedAccount(prime, tasks, entry)
		if err != nil {
			failures = errors.Join(failures, fmt.Errorf("hubgeom: resolve the account of %q: %w", entry.Slug, err))
			account = boardengine.ListedAccount{Unread: true}
		}
		accounts[entry.Slug] = account
	}
	return accounts, failures
}

// listedAccount resolves the account cell of one entry.
func listedAccount(prime *lymcwd.Location, tasks []boardengine.Task, entry ListedEntry) (boardengine.ListedAccount, error) {
	slug := entry.Slug
	if slug == boardengine.RootSubject {
		slug = ""
	}
	chain, err := TaskSettingChainFromBoard(prime, tasks, slug)
	if err != nil {
		return boardengine.ListedAccount{}, err
	}
	var held shuttleengine.HeldAccount
	present := false
	if entry.Kind == boardengine.KindTask {
		if held, present, err = heldAccountOf(prime, slug); err != nil {
			return boardengine.ListedAccount{}, err
		}
		if present && held.Pinned {
			chain.Pin = held.Value
		}
	}
	value, source, err := dobbyengine.LookupWithSource(chain, dobbyengine.AccountKey)
	if beam, absent := dobbyengine.IsAccountBeamAbsent(err); absent {
		return boardengine.ListedAccount{UnresolvedBeam: beam}, nil
	}
	if err != nil {
		return boardengine.ListedAccount{}, err
	}
	account := boardengine.ListedAccount{Value: value, Inherited: source != 0}
	if present {
		account.RowLetter = held.Pick.Letter
	}
	return account, nil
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
