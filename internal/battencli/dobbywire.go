// dobbywire.go exports the battencli wirings the beam daemon and the intake and triage verbs reuse.
// One releases a run's parent lock record.
// One builds a shuttle runner over a worktree's reed geometry.
// The others build the intake agent's shuttle over the prime's and the triage agent's over a worktree's.

package battencli

import (
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/intakeagent"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/triageagent"
)

// ReleaseRunParentLock releases the parent lock record that names the run of slug's task pair.
// It releases nothing when the pair is absent on this machine or the run has no record.
// It also releases nothing when a Finalize past its parent-side merge keeps the record.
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
	return primeShuttleRunner(location)
}

// IntakeShuttle builds the shuttle the intake agent runs through over the prime, with reed over the prime's session.
func IntakeShuttle(prime *lymcwd.Location) (*intakeagent.Shuttle, error) {
	access, err := primeAccess(prime, fabricengine.ConfigDirs(prime))
	if err != nil {
		return nil, err
	}
	pauseGeometry, err := hubgeom.PauseGeometry(prime)
	if err != nil {
		return nil, err
	}
	access.Runner.SetPause(pauseGeometry)
	return intakeagent.NewShuttle(access.Runner, access.Reed), nil
}

// TriageShuttle builds the shuttle the triage agent runs through over worktree, with reed over the worktree's session.
func TriageShuttle(worktree *lymcwd.Location) (*triageagent.RunnerShuttle, error) {
	access, err := primeAccess(worktree, fabricengine.ConfigDirs(worktree))
	if err != nil {
		return nil, err
	}
	pauseGeometry, err := hubgeom.PauseGeometry(worktree)
	if err != nil {
		return nil, err
	}
	access.Runner.SetPause(pauseGeometry)
	return triageagent.NewShuttle(access.Runner, access.Reed), nil
}
