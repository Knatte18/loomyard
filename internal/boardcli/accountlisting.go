// accountlisting.go resolves the account each entry of the `list --text` listing runs under.
// The result fills the listing's account column.

package boardcli

import (
	"errors"
	"os"
	"strconv"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// listedAccountCells returns the account cell of each entry of listed by slug, from one read of the board at boardDir.
// An entry's account is what its chain of project links and the prime resolve it to,
// and a task whose worktree is on this machine also shows the account that worktree runs under.
// The root row, whose slug is boardengine.RootSubject, resolves the prime alone.
// An entry that does not resolve shows as not read, and one warning per listing names every failure.
func listedAccountCells(location *lymcwd.Location, boardDir string, listed []boardengine.BriefTask) map[string]string {
	cells := make(map[string]string, len(listed))
	prime, tasks, err := readAccountContext(location, boardDir)
	if err != nil {
		logger.Warn("boardcli: the accounts did not read, listing them as not read", "error", err)
		for _, entry := range listed {
			cells[entry.Slug] = boardengine.ListedAccount{Unread: true}.Text()
		}
		return cells
	}
	var failures error
	for _, entry := range listed {
		account, err := resolveListedAccount(prime, tasks, entry)
		if err != nil {
			failures = errors.Join(failures, err)
			account = boardengine.ListedAccount{Unread: true}
		}
		cells[entry.Slug] = account.Text()
	}
	if failures != nil {
		logger.Warn("boardcli: some accounts did not read, listing them as not read", "error", failures)
	}
	return cells
}

// readAccountContext returns the prime of the hub location is a worktree of, and the board's entries at boardDir.
func readAccountContext(location *lymcwd.Location, boardDir string) (*lymcwd.Location, []boardengine.Task, error) {
	prime, err := hubgeom.PrimeWithoutGit(location)
	if err != nil {
		return nil, nil, err
	}
	tasks, err := boardengine.ReadTasks(boardDir)
	if err != nil {
		return nil, nil, err
	}
	return prime, tasks, nil
}

// resolveListedAccount resolves the account of one listed entry.
// A beam whose worktree is not on this machine stops the resolution and is named in the result, not returned as an error.
func resolveListedAccount(prime *lymcwd.Location, tasks []boardengine.Task, entry boardengine.BriefTask) (boardengine.ListedAccount, error) {
	slug := entry.Slug
	if slug == boardengine.RootSubject {
		slug = ""
	}
	chain, err := hubgeom.TaskSettingChainFromBoard(prime, tasks, slug)
	if err != nil {
		return boardengine.ListedAccount{}, err
	}
	value, source, err := dobbyengine.LookupWithSource(chain, dobbyengine.AccountKey)
	if beam, absent := dobbyengine.IsAccountBeamAbsent(err); absent {
		return boardengine.ListedAccount{UnresolvedBeam: beam}, nil
	}
	if err != nil {
		return boardengine.ListedAccount{}, err
	}
	account := boardengine.ListedAccount{Value: value, Inherited: source != 0}
	if entry.Kind != boardengine.KindTask {
		return account, nil
	}
	held, present, err := heldAccountOf(prime, slug)
	if err != nil {
		return boardengine.ListedAccount{}, err
	}
	valueLetter, _ := beamsetting.ReadAccount(value)
	if present && (held.Pick.Letter != valueLetter || held.Value == beamsetting.AccountAuto) {
		account.RowAccount = strconv.Itoa(held.Pick.Number)
	}
	return account, nil
}

// heldAccountOf returns the account the worktree of slug runs under on this machine.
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
	keeper, ok := shuttleengines.AccountKeeper(fabricengine.ConfigDirs(pair), hubgeom.EngineWorktree(pair))
	if !ok {
		return shuttleengine.HeldAccount{}, false, nil
	}
	return keeper.HeldAccount()
}
