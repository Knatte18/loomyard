// stop.go implements the orch bring-down, `BeamDown`, and the `stop` verb.

package orchcli

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/spf13/cobra"
)

// stopStartLockWait bounds how long a stop waits for start.lock, and for another stop of the same worktree.
// A bring-up and an orch relaunch hold start.lock while they launch.
const stopStartLockWait = time.Minute

// BeamDownReport records what one BeamDown stopped.
type BeamDownReport struct {
	// Worktree is the name of the worktree brought down.
	Worktree string `json:"worktree"`
	// OrchRemoved reports whether a tracked orch strand was removed;
	// Strand is the strand the orch state records.
	OrchRemoved bool   `json:"orch_removed"`
	Strand      string `json:"strand,omitempty"`
	// DobbyEnded reports whether a live dobby was ended.
	DobbyEnded bool `json:"dobby_ended"`
	// OrchProcessEnded reports whether the orch session's registered provider process was ended.
	OrchProcessEnded bool `json:"orch_process_ended"`
}

// BeamDown takes the worktree at location down.
// It removes the orch strand, after which the watcher exits on its own,
// and it ends the worktree's dobby when one is live.
// The dobby's end marks the run loops below it for resumption by the worktree's next dobby, should one start.
// It also ends the orch session's registered provider process, which outlives the strand's removal;
// the caller and its ancestors are spared.
// The strand's removal ends the orch's pane and every process below it, so a caller inside that pane ends there;
// the dobby and the provider process are ended only for a caller outside it.
// Each part stops only when live, so a second call stops nothing.
// Until it returns or its process dies, no orch or dobby of the worktree is started.
func BeamDown(location *lymcwd.Location) (BeamDownReport, error) {
	c := &orchCLI{}
	if err := wireCLI(c, location); err != nil {
		return BeamDownReport{}, err
	}
	return c.beamDown()
}

// CallerInOrchPane reports whether this process runs below the pane of the orch strand of the worktree at location.
// BeamDown ends such a caller with the strand's removal, so a caller that must outlive the bring-down reads this first.
// A worktree with no reed session, or whose recorded strand is not tracked, has no such pane.
func CallerInOrchPane(location *lymcwd.Location) (bool, error) {
	c := &orchCLI{}
	if err := wireCLI(c, location); err != nil {
		return false, err
	}
	return c.callerBelowOrchPane()
}

// callerBelowOrchPane reports whether this process runs below the pane of the tracked orch strand.
func (c *orchCLI) callerBelowOrchPane() (bool, error) {
	st, err := orchengine.LoadState(c.paths)
	if err != nil {
		return false, err
	}
	strands, err := c.strands.Strands()
	if errors.Is(err, reedengine.ErrNoSession) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	strand, tracked := trackedStrand(strands, st.Strand)
	return tracked && c.callerInPane != nil && c.callerInPane(strand.PanePID), nil
}

// beamDown takes the receiver's worktree down and returns what it stopped.
// The receiver must already be wired.
// Ending the dobby and the orch process signals no other process of the beam.
func (c *orchCLI) beamDown() (BeamDownReport, error) {
	report := BeamDownReport{Worktree: c.location.WorktreeName}
	if err := os.MkdirAll(c.paths.Dir, 0o755); err != nil {
		return report, fmt.Errorf("orch: create %s: %w", c.paths.Dir, err)
	}
	stopLock, acquired, err := lock.AcquireWriteLockWithin(c.paths.StopLockPath, c.startLockWait)
	if err != nil {
		return report, err
	}
	if !acquired {
		return report, fmt.Errorf("orch: another stop of %s is still under way (%s); way forward: run `lym beam stop` again once it ends", c.location.WorktreeName, lock.HolderNote(c.paths.StopLockPath))
	}
	defer func() { _ = stopLock.Release() }()

	removed, strand, err := c.stopOrch()
	if err != nil {
		return report, err
	}
	report.OrchRemoved, report.Strand = removed, strand
	dobbyErr := c.endLiveDobby(&report)
	ended, err := c.endOrch()
	if err != nil {
		err = fmt.Errorf("orch: end the orch process of %s: %w", c.location.WorktreeName, err)
	}
	report.OrchProcessEnded = len(ended) > 0
	return report, errors.Join(dobbyErr, err)
}

// endLiveDobby ends the worktree's dobby when it is live and records the end in report.
func (c *orchCLI) endLiveDobby(report *BeamDownReport) error {
	if c.dobbyLive == nil {
		return nil
	}
	live, err := c.dobbyLive()
	if err != nil {
		return fmt.Errorf("orch: read whether the dobby of %s is live: %w", c.location.WorktreeName, err)
	}
	if !live {
		return nil
	}
	if err := c.endDobby(); err != nil {
		return fmt.Errorf("orch: end the dobby of %s: %w", c.location.WorktreeName, err)
	}
	report.DobbyEnded = true
	return nil
}

// stopOrch removes the recorded orchestrator strand when reed tracks it.
// It records the strand's run as stopped and interrupted before the removal, so no orphan sweep removes the run's directory.
// The record in that directory names the account the next start resumes the session under.
// A failure to record is only logged, since it costs only that account.
// It holds start.lock for the removal, so a status restart never binds a watcher to a strand being removed.
// An untracked or unrecorded strand reports removed false, as does a worktree with no reed session;
// strand is the one the orch state records.
// It waits for a running bring-up or orch relaunch up to startLockWait.
func (c *orchCLI) stopOrch() (removed bool, strand string, err error) {
	if err := os.MkdirAll(c.paths.Dir, 0o755); err != nil {
		return false, "", fmt.Errorf("orch: create %s: %w", c.paths.Dir, err)
	}
	startLock, acquired, err := lock.AcquireWriteLockWithin(c.paths.StartLockPath, c.startLockWait)
	if err != nil {
		return false, "", err
	}
	if !acquired {
		return false, "", fmt.Errorf("orch: start.lock (%s) is still held by a running `lym beam start` or orch relaunch (%s); way forward: rerun `lym orch stop` once it ends", c.paths.StartLockPath, lock.HolderNote(c.paths.StartLockPath))
	}
	defer func() { _ = startLock.Release() }()

	st, err := orchengine.LoadState(c.paths)
	if err != nil {
		return false, "", err
	}
	if st.Strand != "" && c.recordStop != nil {
		if err := c.recordStop(st.Strand); err != nil {
			logger.Warn("orch: recording the orch run as interrupted failed, so an orphan sweep may remove its directory and the resume pick an account afresh", "strandGUID", st.Strand, "error", err)
		}
	}
	strands, err := c.strands.Strands()
	if err != nil && !errors.Is(err, reedengine.ErrNoSession) {
		return false, "", err
	}
	_, tracked := trackedStrand(strands, st.Strand)
	if tracked {
		if err := c.strands.RemoveStrand(st.Strand, "a stop or restart of the orch was asked for"); err != nil {
			return false, "", err
		}
	}
	return tracked, st.Strand, nil
}

// stopCmd builds the `stop` subcommand.
func (c *orchCLI) stopCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "stop",
		Short:       "remove the orchestrator strand",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to take the orch down while keeping its session for a later start.

It removes the recorded strand when reed tracks it. An untracked
or unrecorded strand reports removed: false rather than an error. So does a
worktree with no reed session. The watcher
exits on its own once the strand is gone, and the next start resumes the
recorded session under the account it ran on.
stop waits for a running start or orch relaunch up to a minute, then refuses and
names the lock.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()

			removed, strand, err := c.stopOrch()
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			clihelp.SetExit(cmd.Context(), output.Ok(out, map[string]any{
				"removed": removed,
				"strand":  strand,
			}))
			return nil
		},
	}
}
