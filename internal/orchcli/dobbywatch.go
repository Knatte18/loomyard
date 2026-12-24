// dobbywatch.go wires the prime's orch watcher's check of the prime's dobby.
// It also holds the body of the bring-up of a named worktree.

package orchcli

import (
	"context"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchengine"
)

// dobbyCheckInterval is the time between two reads of whether the prime's dobby runs.
const dobbyCheckInterval = time.Minute

// startDobbyWatch starts the check of the prime's dobby in the background when the receiver serves the prime.
// It returns the stop, which ends the check and waits for a start in flight to finish.
// A beam's watcher checks nothing.
// A failure to build the check is only logged.
func (c *orchCLI) startDobbyWatch(ctx context.Context) (stop func()) {
	watch, ok, err := c.primeDobbyWatch()
	if err != nil {
		logger.Warn("orch: the watcher checks no dobby, since its check could not be built", "worktree", c.location.WorktreeName, "error", err)
	}
	if !ok {
		return func() {}
	}
	checkCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		orchengine.WatchDobby(checkCtx, watch)
	}()
	return func() {
		cancel()
		<-done
	}
}

// primeDobbyWatch returns the check of the dobby of the receiver's worktree, and false when that worktree is a beam.
// The check brings the prime up again, so the dobby comes up with its orch.
// It posts its lines to the prime's orch, signed as the program a notice about a dobby start signs with.
func (c *orchCLI) primeDobbyWatch() (orchengine.DobbyWatch, bool, error) {
	slug, err := c.beamSlug()
	if err != nil || slug != "" {
		return orchengine.DobbyWatch{}, false, err
	}
	prime := c.location
	geom, err := hubgeom.DobbyGeometry(prime, prime.WorktreeName)
	if err != nil {
		return orchengine.DobbyWatch{}, false, err
	}
	return orchengine.DobbyWatch{
		Worktree: prime.WorktreeName,
		LogPath:  geom.LogPath,
		Every:    dobbyCheckInterval,
		Live:     func() (bool, error) { return dobbyengine.Live(geom) },
		Start: func() (bool, error) {
			report, err := beamUpWorktree(prime, prime.WorktreeName)
			return report.Dobby == dobbyengine.OutcomeLive, err
		},
		Post: func(line string) error {
			_, err := NotifyOrchAt(prime, dobbyStartProgram, line)
			return err
		},
		Hold: &c.dobbyStep,
	}, true, nil
}

// beamUpWorktree brings up the worktree named worktree in the hub of prime.
// It returns what the bring-up did, also beside an error from the bring-up or its dobby start.
func beamUpWorktree(prime *lymcwd.Location, worktree string) (BeamUpReport, error) {
	if testing.Testing() {
		return BeamUpReport{}, ErrBeamUpUnderTest
	}
	location, err := bringUpLocation(prime, worktree, lymcwd.ResolveWorktree)
	if err != nil {
		return BeamUpReport{}, err
	}
	report, err := BeamUp(location, BeamUpOptions{})
	if err != nil {
		return report, err
	}
	return report, dobbyStartError(worktree, report)
}
