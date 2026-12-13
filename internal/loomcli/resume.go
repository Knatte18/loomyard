// resume.go implements the `resume` loom verb.
// It wakes a halted run's live, parked driver with the resume line.
// It spawns a Go driver for a halted go-seeded run that has none, and refuses everything else with a way forward.
// A run awaiting at a review segment's Bouncer row with a pending circling decision takes the halted path.
// Its driver's step re-calls the Bouncer, which acts on the decision.
// Before it spawns or wakes a driver it brings reed up and restores the status strand, as start does.
// It spawns no LLM driver and adds no other strand.
// It moves a viewer only when the restore replaces the status strand whose window they are viewing.

package loomcli

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// resumeRefusal is one refusal the verb reports.
// It carries the message and, when a caller tells refusals apart, the envelope kind.
type resumeRefusal struct {
	message string
	kind    string
}

// resumeFromRunState answers `lym loom resume` for the run's persisted state.
// It must be called holding bootstrapLock, and releases it exactly once on every path out.
// Once it has read a found status that is not done, it starts the run's pusher, before any driver wake.
// A run whose driver has not parked, or whose lock a driver's post-run work holds, is refused with `driver_not_parked`.
// When waiter lets it wait, it instead writes nothing and reports parkPending, and the caller tries again.
// A halted run whose Go driver holds its driver lock and waits out a network failure is answered at once.
// That answer names the wait and changes nothing.
func (c *loomCLI) resumeFromRunState(ctx context.Context, out io.Writer, bootstrapLock *lock.FileLock, waiter *parkWaiter, why string) (parkPending bool) {
	refuse := func(r resumeRefusal) {
		_ = bootstrapLock.Release()
		if r.kind == shedrun.StartNotParkedKind && waiter.mayWait() {
			parkPending = true
			return
		}
		if r.kind == "" {
			clihelp.SetExit(ctx, output.Err(out, r.message))
			return
		}
		clihelp.SetExit(ctx, output.ErrFields(out, r.message, map[string]any{"kind": r.kind}))
	}
	succeed := func(fields map[string]any) {
		_ = bootstrapLock.Release()
		output.Ok(out, fields)
	}
	// paneWarning is the status-pane restore's failure, empty when the pane was restored or no restore ran.
	paneWarning := ""
	// succeedAfterWake reports a run whose driver this call put to work.
	// It releases the bootstrap lock before the stencil check, so the notice's post never runs under the lock.
	succeedAfterWake := func(fields map[string]any) {
		_ = bootstrapLock.Release()
		c.recordSettle("resume", why)
		if paneWarning != "" {
			fields["status_pane"] = paneWarning
		}
		output.Ok(out, withChangedStencils(fields, c.warnChangedStencils()))
	}

	// The status lock lives in the ephemeral scratch directory.
	// A pair re-created from its branch lacks that directory while the status file is there.
	if err := os.MkdirAll(filepath.Dir(c.shedPaths.StatusLockPath), 0o755); err != nil {
		refuse(resumeRefusal{message: err.Error()})
		return
	}
	status, found, err := state.ReadJSON[shedengine.Status](c.shedPaths.StatusPath, c.shedPaths.StatusLockPath)
	if err != nil {
		refuse(resumeRefusal{message: err.Error()})
		return
	}
	if !found {
		refuse(resumeRefusal{message: "loom resume: no status file at " + c.shedPaths.StatusPath + `; run "` + retryStart + `" in the task worktree to begin the run`})
		return
	}

	runID := shedrun.ResolveRunID(c.location, c.runID)
	switch status.State {
	case shedengine.StateDone:
		succeed(map[string]any{"run_id": runID, "state": string(status.State), "message": "the run is done; there is nothing to resume"})
		return
	case shedengine.StateAwaiting:
		if refusal, resumable := c.awaitingResumability(status.CurrentProducer); !resumable {
			refuse(refusal)
			return
		}
	}

	if c.startPusher != nil {
		c.startPusher()
	}

	runLockHeld, err := c.runLockHeld()
	if err != nil {
		refuse(resumeRefusal{message: err.Error()})
		return
	}
	driver, driverFound, err := c.driverDirectory.DriverRow()
	if err != nil {
		refuse(resumeRefusal{message: err.Error()})
		return
	}
	driverLive := driverFound && driver.Live && !driver.Retiring
	driverLockHeld, err := c.driverLockHeld()
	if err != nil {
		refuse(resumeRefusal{message: err.Error()})
		return
	}

	if status.State == shedengine.StateRunning {
		if driverLive || runLockHeld || driverLockHeld {
			succeed(map[string]any{"run_id": runID, "state": string(status.State), "message": "the run is already running"})
			return
		}
	} else if wait, driving := c.drivingDriverWait(driverLockHeld); driving {
		succeed(map[string]any{"run_id": runID, "state": string(status.State), "message": drivingMessage(wait, "nothing was changed"), "waiting": wait})
		return
	} else if runLockHeld {
		refuse(resumeRefusal{
			message: `loom resume: a driver still holds the run lock and is finishing its post-run work; run "` + retryResume + `" again in a few seconds`,
			kind:    shedrun.StartNotParkedKind,
		})
		return
	} else if driverLockHeld {
		refuse(resumeRefusal{
			message: `loom resume: the run's Go driver still holds its driver lock and is settling the stop; run "` + retryResume + `" again in a few seconds`,
			kind:    shedrun.StartNotParkedKind,
		})
		return
	}

	if !driverLive {
		if !c.refuseOverUnfinishedMerge(ctx, out, bootstrapLock, retryResume, status.CurrentProducer) {
			return
		}
		if status.State != shedengine.StateRunning {
			seed, seedFound, err := shedrun.ReadSeed(c.location, c.runID)
			if err != nil {
				refuse(resumeRefusal{message: err.Error()})
				return
			}
			if seedFound && seed.Driver == shedrun.DriverGo {
				paneWarning = c.restoreStatusPaneBeforeWake()
				c.vouchForSpawnedResume()
				pid, err := c.spawnGoDriver()
				if err != nil {
					refuse(resumeRefusal{message: err.Error()})
					return
				}
				succeedAfterWake(map[string]any{"run_id": runID, "state": string(status.State), "message": "a Go driver was spawned", "pid": pid})
				return
			}
		}
		refuse(resumeRefusal{message: noLiveDriverMessage(driver, driverFound)})
		return
	}

	markerPath := shedrun.ParkMarker(c.location, runID)
	if _, err := os.Stat(markerPath); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			refuse(resumeRefusal{message: err.Error()})
			return
		}
		refuse(resumeRefusal{message: driverNotParkedMessage(status.State, retryResume), kind: shedrun.StartNotParkedKind})
		return
	}
	if !c.refuseOverUnfinishedMerge(ctx, out, bootstrapLock, retryResume, status.CurrentProducer) {
		return
	}
	paneWarning = c.restoreStatusPaneBeforeWake()
	reportPath, err := c.resumeParkedDriver(driver.GUID, retryResume)
	if err != nil {
		if errors.Is(err, shuttleengine.ErrSessionBusy) {
			refuse(resumeRefusal{message: driverBusyMessage(err, retryResume), kind: shedrun.StartDriverBusyKind})
			return
		}
		if errors.Is(err, shuttleengine.ErrPaused) {
			refuse(resumeRefusal{message: err.Error(), kind: shedrun.StartPausedKind})
			return
		}
		refuse(resumeRefusal{message: err.Error()})
		return
	}
	succeedAfterWake(map[string]any{"run_id": runID, "state": string(status.State), "message": "the parked driver was woken", "stop_report": reportPath})
	return
}

// restoreStatusPaneBeforeWake brings reed up and restores the status strand for a driver about to be put to work.
// A failure costs the operator the pane, not the run, so it never refuses the resume:
// it is logged at Warn and returned as the envelope's warning, which names the restore's way forward.
// It returns "" when the pane was restored.
func (c *loomCLI) restoreStatusPaneBeforeWake() string {
	if c.restoreStatusPane == nil {
		return ""
	}
	err := c.restoreStatusPane()
	if err == nil {
		return ""
	}
	logger.Warn("loom: could not restore the status pane on resume; the run goes on without it", "cause", err)
	return "the status pane could not be restored: " + err.Error() + `; run "` + retryStart + `" in the task worktree, which brings it back and leaves the live driver working`
}

// awaitingResumability decides whether a run awaiting at row may take the halted path.
// It may only when row is a review segment's Bouncer row whose latest round carries a pending circling decision.
// Otherwise it returns the refusal to report.
func (c *loomCLI) awaitingResumability(row string) (resumeRefusal, bool) {
	subdir, isBouncer, err := c.bouncerSubdir(row)
	if err != nil {
		return resumeRefusal{message: "loom resume: " + err.Error() + `; the embedded tapestry recipe failed to parse, so this lym build is broken; rebuild or reinstall lym, then re-run "` + retryResume + `"`}, false
	}
	if !isBouncer {
		return resumeRefusal{message: `loom resume: the run is awaiting a decision, which resume does not give; answer it through the verb the run's waiting note names, such as "lym loom circling accept <slug>", after which a batten run watching the child resumes it, or run "lym batten run <slug>" from the prime when no batten run watches it`}, false
	}
	pending, err := shedadapters.PendingCirclingDecision(filepath.Join(loomengine.LoomReviewsDir(c.location), subdir))
	if err != nil {
		return resumeRefusal{message: "loom resume: " + err.Error() + `; fix the file or directory the message names, and for a malformed decision file delete it and record the decision again with "lym loom circling accept <slug>" or "lym loom circling continue <slug>", then re-run "` + retryResume + `"`}, false
	}
	if !pending {
		return resumeRefusal{message: "loom resume: the run is awaiting at " + row + ", a review segment's Bouncer row, with no circling decision recorded; " + `run "lym loom circling accept <slug>" or "lym loom circling continue <slug>", then "` + retryResume + `"`}, false
	}
	return resumeRefusal{}, true
}

// runLockHeld reports whether a driver holds the run's lock, probing it without keeping it.
func (c *loomCLI) runLockHeld() (bool, error) {
	return lockHeldAt(c.shedPaths.LockPath)
}

// driverLockHeld reports whether a Go driver holds the run's driver lock, probing it without keeping it.
func (c *loomCLI) driverLockHeld() (bool, error) {
	return lockHeldAt(shedrun.DriverLock(c.location, c.runID))
}

// lockHeldAt reports whether another holder has the lock at lockPath, probing it without keeping it.
func lockHeldAt(lockPath string) (bool, error) {
	release, err := tryHoldLockAt(lockPath)
	if err != nil || release == nil {
		return err == nil, err
	}
	release()
	return false, nil
}

// tryHoldLockAt takes the lock at lockPath when no other holder has it, and returns the release of the taken lock.
// release is nil when another holder has the lock, and on an error.
// The lock's directory is created first, since the lock opens with O_CREATE but never creates a parent.
func tryHoldLockAt(lockPath string) (release func(), err error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return nil, err
	}
	held, free, err := lock.TryAcquireWriteLock(lockPath)
	if err != nil || !free {
		return nil, err
	}
	return func() { _ = held.Release() }, nil
}

// noLiveDriverMessage is the refusal for a run with no driver to wake.
// Its way forward depends on what reed's directory holds for the driver strand.
func noLiveDriverMessage(driver reedengine.DirectoryRow, driverFound bool) string {
	const head = "loom resume: the run has no live driver to wake, and resume starts none; "
	switch {
	case driverFound && driver.Retiring:
		return head + `its driver strand is retiring, so run "` + retryStart + `" in the task worktree, which removes the retiring strand and spawns a fresh driver`
	case driverFound:
		return head + `its driver strand is dead, so run "lym batten run <slug>" from the prime when no batten run is watching the child, which brings the driver back, then run "` + retryResume + `" again; ` +
			`run "` + retryStart + `" in the task worktree when a batten run is already watching or its revive failed`
	default:
		return head + `reed holds no driver strand for it, so run "` + retryStart + `" in the task worktree`
	}
}

// resumeCmd builds the `resume` subcommand.
func (c *loomCLI) resumeCmd() *cobra.Command {
	var noWait bool
	var why string
	cmd := &cobra.Command{
		Use:         "resume",
		Short:       "wake this task's halted loom driver and restore its status pane",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `resume wakes a halted run's live, parked driver by typing the resume line into
its pane. For a halted go-seeded run with no driver at all it spawns a Go
driver, which re-steps the run. It never spawns an LLM driver. Before either it
brings the worktree's tmux session up and restores the run's status pane; a
restore that fails never fails the resume, and the envelope's "status_pane"
names the failure.

Reach for it in the task worktree after "lym loom circling accept" or
"lym loom circling continue", or whenever a run halted at a hand-back should
carry on with the driver it already has. A done run, and a running run whose
driver is live, are a no-op success.

While the driver finishes its post-run work, a Go driver still settles the
stop, or a live driver over a halted run has not parked yet, resume waits for
it and then acts. The wait lasts at most the keep-warm cap of the caller's
role; past it, or at once with --no-wait, resume refuses with the kind
"driver_not_parked", whose way forward is a retry. A Go driver waiting out a
network failure drives the run: resume answers at once, naming the wait, and
changes nothing.

Each refusal names its way forward: "lym loom start" when no run or no usable
driver strand exists, the circling verbs at a review segment awaiting a
decision, the verb the run's waiting note names at any other awaiting row,
and a retry for the kind "driver_not_parked". An unfinished merge in the
worktree is refused with the kind "merge_in_progress", and a run another
machine owns with the kind "owned_elsewhere".
While a pause covers this task it refuses with the kind "paused" and names
"lym tender resume".
A run the act rule waits on is refused with its way forward, such as a run
parked at a dependency wait row (kind "parked").

Example:
  lym loom resume
  lym loom resume --no-wait`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			ctx := cmd.Context()
			out := cmd.OutOrStdout()

			if tenting.Inside() {
				if err := c.tentedResume(ctx, out, why); err != nil {
					clihelp.SetExit(ctx, output.Err(out, err.Error()))
				}
				return nil
			}

			bootstrapLockPath := loomengine.LoomBootstrapLock(c.location)
			if err := os.MkdirAll(filepath.Dir(bootstrapLockPath), 0o755); err != nil {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}
			// Each attempt takes the bootstrap lock afresh and gives it up before a pause,
			// so a Go driver's own step, which takes that lock, is never held off by the wait.
			waiter := newParkWaiter(c.parkWait, noWait)
			for {
				// Checked before every attempt: a pause, a change of owner or a cancel can land during the wait.
				if c.refuseRestart(ctx, out, retryResume) {
					return nil
				}
				bootstrapLock, err := lock.AcquireWriteLock(bootstrapLockPath)
				if err != nil {
					clihelp.SetExit(ctx, output.Err(out, err.Error()))
					return nil
				}
				if !c.resumeFromRunState(ctx, out, bootstrapLock, waiter, why) {
					return nil
				}
				waiter.pauseBeforeRetry(ctx)
			}
		},
	}
	cmd.Flags().BoolVar(&noWait, shedrun.NoWaitFlag, false, `refuse at once with the kind "driver_not_parked" instead of waiting for the driver to park`)
	cmd.Flags().StringVar(&why, whyFlag, "", whyFlagHelp)
	return cmd
}
