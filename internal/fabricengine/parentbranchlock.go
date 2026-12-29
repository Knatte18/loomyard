// parentbranchlock.go holds a branch's parent lock over a reset that drops commits from it,
// so no run lands on the branch between the check of its tip and the reset.

package fabricengine

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/parentlock"
)

// underParentLock runs act under the parent lock of the branch checked out at worktree in the hub at hubPath.
// It does not wait for the lock: one another run holds or is queued for returns an error, and act does not run.
// callerHolds reports whether an owner of the lock is the caller itself, whose hold then covers act.
// A hub with no Bolt checkout keeps no parent locks, so act runs at once there.
// repo is the handle on worktree.
func underParentLock(repo *gitrepo.Repo, hubPath, worktree string, callerHolds func(parentlock.Owner) bool, act func() error) error {
	boltDir := fabriclayout.BoltDir(hubPath)
	if _, err := os.Stat(boltDir); os.IsNotExist(err) {
		return act()
	}
	branch, err := repo.CurrentBranch()
	if err != nil {
		return fmt.Errorf("read the branch checked out at %s: %w", worktree, err)
	}
	locks := &parentlock.Store{Dir: parentlock.Dir(boltDir)}
	return locks.HoldOnce(branch, filepath.Base(worktree), callerHolds, act)
}

// runParentReset resets the parent branch checked out at the action's Path to SHA, its upstream.
// The reset goes through the gate under the archive tag Ref, and under the branch's parent lock.
// A hold of that lock by the run Slug counts as the caller's own.
func runParentReset(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	req := pathRequest{
		what:      "reset the parent branch to its upstream under an archive tag",
		container: filepath.Dir(action.Path),
		target:    action.Path,
		ownership: ownedWarpCheckout(action.Path),
		dirtiness: dirtinessNA("git reset --keep carries uncommitted changes across and refuses by itself where one touches a file the reset moves"),
	}
	heldByRun := func(owner parentlock.Owner) bool { return owner.Slug == action.Slug }
	err := underParentLock(env.reader.repo(action.Path), filepath.Dir(action.Path), action.Path, heldByRun, func() error {
		return resetKeepUnderArchive(env.rec, req, env.reader, action.SHA, action.Ref)
	})
	if err != nil {
		return fabriccore.Produced{}, fmt.Errorf("reset the parent branch at %s to its upstream: %w", action.Path, err)
	}
	return fabriccore.Produced{}, nil
}
