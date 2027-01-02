// dobbywatch.go wires an orch watcher's check of the dobby of its own worktree, the prime or a beam.
// It also holds the body of the bring-up of a named worktree.

package orchcli

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchengine"
)

// dobbyCheckInterval is the time between two reads of whether the worktree's dobby runs.
const dobbyCheckInterval = time.Minute

// startDobbyWatch starts the check of the dobby of the receiver's worktree in the background.
// It returns the stop, which ends the check and waits for a start in flight to finish.
// A failure to build the check is only logged.
func (c *orchCLI) startDobbyWatch(ctx context.Context) (stop func()) {
	watch, err := c.ownDobbyWatch()
	if err != nil {
		logger.Warn("orch: the watcher checks no dobby, since its check could not be built", "worktree", c.location.WorktreeName, "error", err)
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

// ownDobbyWatch returns the check of the dobby of the receiver's worktree.
// The check brings the worktree up again, so the dobby comes up with its orch.
// It posts its lines to the worktree's orch, signed as the program a notice about a dobby start signs with.
// A dobby that is down on purpose reads as live, so it is neither started nor told of:
// any dobby while a stop is under way, and a beam's where the beam's own state keeps it down.
func (c *orchCLI) ownDobbyWatch() (orchengine.DobbyWatch, error) {
	prime, err := resolvePrime(c.location)
	if err != nil {
		return orchengine.DobbyWatch{}, err
	}
	worktree := c.location.WorktreeName
	geom, err := hubgeom.DobbyGeometry(prime, worktree)
	if err != nil {
		return orchengine.DobbyWatch{}, err
	}
	return orchengine.DobbyWatch{
		Worktree: worktree,
		LogPath:  geom.LogPath,
		Every:    dobbyCheckInterval,
		Live: func() (bool, error) {
			live, err := dobbyengine.Live(geom)
			if live || err != nil {
				return live, err
			}
			if err := c.refuseUnderStop(); err != nil {
				if errors.Is(err, orchengine.ErrStopUnderWay) {
					return true, nil
				}
				return false, err
			}
			if worktree == prime.WorktreeName {
				return false, nil
			}
			return c.beamDobbyStaysDown()
		},
		Start: func() (bool, error) {
			report, err := beamUpWorktree(prime, worktree)
			// A stop that began since the read keeps the dobby down on purpose, as the read takes it.
			if errors.Is(err, orchengine.ErrStopUnderWay) {
				return true, nil
			}
			return report.Dobby == dobbyengine.OutcomeLive, err
		},
		Post: func(line string) error {
			_, err := NotifyOrchAt(c.location, dobbyStartProgram, line)
			return err
		},
		Hold: &c.dobbyStep,
	}, nil
}

// beamDobbyStaysDown reports whether the receiver's beam is one whose dobby is down on purpose:
// a run holds the beam's entry, as its landing does, another machine owns the beam, or it is root-driven.
func (c *orchCLI) beamDobbyStaysDown() (bool, error) {
	facts, err := c.readBeamFacts()
	if err != nil {
		return false, err
	}
	return facts.held || facts.elsewhere || facts.rootDriven, nil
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
