// dobbywire.go exports battencli wirings for reuse.
// One releases a run's parent lock record.
// One builds a shuttle runner over a worktree's reed geometry.
// One builds the shuttle of one agent role over a worktree's reed geometry.

package battencli

import (
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// ReleaseRunParentLock releases the parent lock record that names the run of slug's task pair.
// It releases nothing when the pair is absent on this machine or the run has no record.
// It also releases nothing while the pair's run is at Finalize and running, or a verify of the pair is live.
func ReleaseRunParentLock(prime *lymcwd.Location, slug string) error {
	present, err := taskWorktreePresent(prime, slug)
	if err != nil || !present {
		return err
	}
	taskLocation, err := taskWorktreeLocation(prime, slug)
	if err != nil {
		return err
	}
	keeps, err := landingInFlight(taskLocation)
	if err != nil || keeps {
		return err
	}
	store := &parentlock.Store{Dir: parentlock.Dir(fabriclayout.BoltDir(prime.HubPath))}
	record, found, err := runLockRecord(store, slug, taskLocation.WorktreePath())
	if err != nil || !found {
		return err
	}
	_, err = store.Release(record.Branch, record.Owner)
	return err
}

// ShuttleRunner builds a shuttle runner over the reed geometry of the worktree location names,
// so a strand it starts opens a window in that worktree's session.
func ShuttleRunner(location *lymcwd.Location) (*shuttleengine.Runner, error) {
	access, err := hubgeom.NewPausingReedAccess(location)
	if err != nil {
		return nil, err
	}
	return access.Runner, nil
}

// RoleShuttle builds the shuttle role's agents run through over worktree, with reed over the worktree's session.
func RoleShuttle(worktree *lymcwd.Location, role string) (*shuttleengine.RoleShuttle, error) {
	access, err := hubgeom.NewPausingReedAccess(worktree)
	if err != nil {
		return nil, err
	}
	return shuttleengine.NewRoleShuttle(access.Runner, access.Reed, role), nil
}
