// finishedsession.go closes the terminal session of a run that stopped for good, as the run's Go driver exits.

package loomcli

import (
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedverbs"
)

// closeFinishedSession ends the worktree's reed session when the run stopped for good and no agent is left in it.
// exit is how the run's driver ended.
// The caller holds the driver lock, so no other driver is put to work meanwhile.
// A failure is only logged: it leaves a session standing, and the run's outcome is unchanged.
func (c *loomCLI) closeFinishedSession(exit sheddriver.Exit) {
	if exit != sheddriver.ExitDone && exit != sheddriver.ExitConditionPause {
		return
	}
	closed, err := c.giveUpSession()
	if err != nil {
		logger.Warn("loom: could not close the finished run's session; way forward: run \"lym reed down\" in the task worktree", "worktree", c.location.WorktreePath(), "cause", err)
		return
	}
	logger.Info("loom: the run stopped for good", "worktree", c.location.WorktreePath(), "session_closed", closed)
}

// giveUpSession ends the worktree's reed session unless someone still needs it, and reports whether it did.
// It holds the bootstrap lock throughout, so a start or a resume opens its session before or after, never during.
func (c *loomCLI) giveUpSession() (bool, error) {
	bootstrapLock, err := lock.AcquireWriteLock(loomengine.LoomBootstrapLock(c.location))
	if err != nil {
		return false, err
	}
	defer func() { _ = bootstrapLock.Release() }()

	status, found, err := c.readRunStatus()
	if err != nil {
		return false, err
	}
	if !found {
		return false, nil
	}
	geometry, err := hubgeom.PauseGeometry(c.location)
	if err != nil {
		return false, fmt.Errorf("read whether a pause covers the run: %w", err)
	}
	coverage, err := pauserecord.ReadCoverage(geometry.RecordPath, geometry.Slug, time.Now())
	if err != nil {
		return false, fmt.Errorf("read whether a pause covers the run: %w", err)
	}
	session, err := c.reed.Status()
	if errors.Is(err, reedengine.ErrNoSession) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	run := loomcore.StoppedRun{
		Done:            status.State == shedengine.StateDone,
		ConditionPaused: status.State == shedengine.StatePaused && shedverbs.IsConditionReason(status.PauseReason),
		Held:            coverage.Covered,
	}
	if !loomcore.GivesUpSession(run, sessionStrands(session.Strands)) {
		return false, nil
	}
	_, err = c.reed.Down()
	return err == nil, err
}

// sessionStrands returns what the choice to close a session reads of each strand.
func sessionStrands(strands []reedengine.StrandStatus) []loomcore.SessionStrand {
	facts := make([]loomcore.SessionStrand, len(strands))
	for i, strand := range strands {
		facts[i] = loomcore.SessionStrand{
			Status:   agentname.Matches(strand.Name, statusStrandDisplayName),
			Live:     strand.Live,
			Held:     strand.Held,
			Unplaced: strand.Down == reedengine.DownPaneElsewhere || strand.Down == reedengine.DownPanePlacementUnread,
		}
	}
	return facts
}
