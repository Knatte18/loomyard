// accountpick.go resolves and drops the Claude account row of a worktree that batten or adopt makes or takes over.

package battencli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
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

// CheckWorktreeAccount checks, when the worktree slug is created, that its account setting resolves.
// It refuses early and picks nothing, since each fresh session picks its account at launch.
// With keepRow unset, any row the slug still holds is dropped first.
// It does nothing when no engine keeps accounts.
// A refusal names its way forward.
// The refused cases are a letter this machine maps to no account, an account whose directory holds no login,
// and a chain that reaches a beam whose worktree is not on this machine.
func CheckWorktreeAccount(prime *lymcwd.Location, slug string, keepRow bool) error {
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
	if err := keeper.CheckAccount(); err != nil {
		return fmt.Errorf("resolve the Claude account of the worktree %q: %w", slug, err)
	}
	return nil
}

// AdmitTaskStart asks whether the account of the task slug admits a session now, and reserves the room when it does.
// The run's first launch takes the reservation by the worktree's name within its lapse.
// An engine without the account capability admits every start.
// A refusal carries the account's forecast and the reason it does not admit.
func AdmitTaskStart(prime *lymcwd.Location, slug string) (dobbyengine.StartAdmission, error) {
	worktree := shuttleengine.Worktree{
		Name:       slug,
		Kind:       shuttleengine.WorktreeTask,
		AccountDir: fabriclayout.ClaudeAccountsDir(prime.HubPath),
		Account: func(pin string) (shuttleengine.WorktreeAccount, error) {
			chain, err := hubgeom.TaskSettingChain(prime, slug)
			if err != nil {
				return shuttleengine.WorktreeAccount{}, err
			}
			chain.Pin = pin
			value, place, err := dobbyengine.LookupTaskAccount(chain)
			if err != nil {
				return shuttleengine.WorktreeAccount{}, err
			}
			return shuttleengine.WorktreeAccount{Value: value, Place: place}, nil
		},
	}
	keeper, ok := shuttleengines.AccountKeeper(fabricengine.ConfigDirs(prime), worktree)
	if !ok {
		return dobbyengine.StartAdmission{Admitted: true}, nil
	}
	reservation, err := keeper.ReserveAccount("", "")
	if err != nil {
		return dobbyengine.StartAdmission{}, fmt.Errorf("reserve the Claude account of the task %q: %w", slug, err)
	}
	return dobbyengine.StartAdmission{
		Admitted: reservation.Admitted,
		Account:  renderAccountPick(reservation.Account),
		Forecast: reservation.Forecast,
		Reason:   reservation.Reason,
	}, nil
}

// renderAccountPick renders a pick as `<letter> [<number>]`, leaving out the letter when it is empty.
func renderAccountPick(pick shuttleengine.AccountPick) string {
	if pick.Letter == "" {
		return fmt.Sprintf("[%d]", pick.Number)
	}
	return fmt.Sprintf("%s [%d]", pick.Letter, pick.Number)
}
