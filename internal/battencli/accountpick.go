// accountpick.go resolves and drops the Claude account row of a worktree that batten or adopt makes or takes over.

package battencli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// dropWorktreeAccountRow removes the Claude account row the slug still holds in the hub of prime.
// It is for a slug a new worktree is about to take.
// It needs no worktree of the slug, and does nothing when no engine keeps accounts.
func dropWorktreeAccountRow(prime *lymcwd.Location, slug string) error {
	worktree := shuttleengine.Worktree{Name: slug, Kind: shuttleengine.WorktreeTask, AccountDir: fabriclayout.ClaudeAccountsDir(prime.HubPath)}
	keeper, ok := shuttleengines.AccountKeeper(fabricengine.ConfigDirs(prime), worktree)
	if !ok {
		return nil
	}
	if err := keeper.DropAccount(); err != nil {
		return fmt.Errorf("drop the Claude account row %q still holds before making its worktree: %w", slug, err)
	}
	return nil
}

// ResolveWorktreeAccount resolves beam.account for the worktree slug, which the hub of prime holds.
// It looks the value up its board entry's project chain.
// It writes the worktree's row in the hub's machine-local account file.
// With keepRow set, a worktree that already holds a usable row keeps it, as a rebuild of an existing pair does.
// Otherwise any row the slug still holds is dropped first, and the row is resolved afresh from the entry's current value.
// It runs whatever the number of registered accounts, and does nothing when no engine keeps accounts.
// A refusal names its way forward.
// The refused cases are a number this machine does not register, a number whose directory holds no login,
// and a chain that reaches a beam whose worktree is not on this machine.
func ResolveWorktreeAccount(prime *lymcwd.Location, slug string, keepRow bool) error {
	pair, err := lymcwd.NamedWorktree(prime.HubPath, slug)
	if err != nil {
		return fmt.Errorf("locate the worktree of %q to resolve its Claude account: %w", slug, err)
	}
	keeper, ok := shuttleengines.AccountKeeper(fabricengine.ConfigDirs(pair), hubgeom.EngineWorktree(pair))
	if !ok {
		return nil
	}
	if !keepRow {
		if err := keeper.DropAccount(); err != nil {
			return fmt.Errorf("drop the Claude account row %q still holds before resolving it afresh: %w", slug, err)
		}
	}
	if err := keeper.PickAccount(keepRow); err != nil {
		return fmt.Errorf("resolve the Claude account of the worktree %q: %w", slug, err)
	}
	return nil
}
