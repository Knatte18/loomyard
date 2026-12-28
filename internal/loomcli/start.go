// start.go implements the `start` loom verb: the session bootstrap.
// It waits for the handshake that confirms the driver took the run lock, and it prints the success envelope.
// The verb never attaches or switches a tmux client.

package loomcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/spf13/cobra"
)

// bootstrapHandshakePollInterval and bootstrapHandshakeAttempts bound the handshake's wait
// for the just-spawned driver to take the run lock.
// The deadline is generous but finite, so a wedged spawn is reported rather than hung on forever.
const (
	bootstrapHandshakePollInterval = 100 * time.Millisecond
	bootstrapHandshakeAttempts     = 300
)

// readRunStatus reads the run's status file, reporting found false when the file is absent or does not decode.
// An undecodable file is logged rather than refused: its diagnosis belongs in the driver log,
// and hand-editing a status file is no way forward.
func (c *loomCLI) readRunStatus() (shedengine.Status, bool, error) {
	st, found, err := state.ReadJSON[shedengine.Status](c.shedPaths.StatusPath, c.shedPaths.StatusLockPath)
	if errors.Is(err, state.ErrDecode) {
		logger.Warn("loom: the status file does not decode; deferring its diagnosis to the driver", "path", c.shedPaths.StatusPath, "error", err)
		return shedengine.Status{}, false, nil
	}
	return st, found, err
}

// statusReadFailedMessage returns the refusal for a status-file read that failed for a reason other than decoding.
func statusReadFailedMessage(err error) string {
	return "loom: could not read the run's status file: " + err.Error() + `; re-run "` + retryStart + `", and if the failure persists, fix the file or directory the message names`
}

// rerunMessage returns the refusal for a transient failure err that mutated nothing, naming retry as the verb to re-run.
func rerunMessage(err error, retry string) string {
	return err.Error() + `; re-run "` + retry + `"`
}

// runHaltedAtHandBack returns the run's persisted state when it is a state a parking driver parks at.
// Those states are awaiting, blocked, paused and failed; any other state yields "".
// An absent or undecodable status file returns "": nothing says the run halted.
func (c *loomCLI) runHaltedAtHandBack() (shedengine.State, error) {
	st, found, err := c.readRunStatus()
	if err != nil {
		return "", err
	}
	if !found {
		return "", nil
	}
	switch st.State {
	case shedengine.StateAwaiting, shedengine.StateBlocked, shedengine.StatePaused, shedengine.StateFailed:
		return st.State, nil
	}
	return "", nil
}

// retryStart and retryResume are the two verbs that put a driver to work on a halted run.
// A refusal message names one of them for the caller's retry.
const (
	retryStart  = "lym loom start"
	retryResume = "lym loom resume"
)

// driverNotParkedMessage returns the refusal for a run halted at a hand-back whose driver has not parked yet;
// retry is the verb the message names for the caller's retry.
func driverNotParkedMessage(handBack shedengine.State, retry string) string {
	return "loom: the driver has not parked yet (the run is " + string(handBack) + " and its driver is still writing its stop report and committing its records); retry `" + retry + "` in a few seconds"
}

// redoesOwnMergeIn reports whether producer is a row that aborts and redoes its own parked merge-in.
func redoesOwnMergeIn(producer string) bool {
	switch producer {
	case loomshed.NameAheadAwait, loomshed.NameDependencyAwait, loomshed.NameFinalize:
		return true
	}
	return false
}

// ownMergeInLeftover reports whether st is a parked merge-in of parentBranch that the producer aborts and redoes itself.
func ownMergeInLeftover(st fabriclayout.MidMergeState, producer, parentBranch string) bool {
	return st.Kind == fabriclayout.MidMergeParked && st.Verb == fabriclayout.MergeVerbMergeIn && st.Source == parentBranch && redoesOwnMergeIn(producer)
}

// rowStillMergesParent reports whether the row producer still has the parent merge ahead of it.
// producer is a row that redoes its own parked merge-in.
func (c *loomCLI) rowStillMergesParent(producer string) (bool, error) {
	if producer != loomshed.NameAheadAwait && producer != loomshed.NameDependencyAwait {
		return true, nil
	}
	path := loomengine.PlanAheadRecordPath(c.location)
	record, found, err := loomshed.ReadPlanAhead(path, loomengine.PlanAheadRecordLockPath(c.location))
	if err != nil {
		return false, fmt.Errorf("loom: read the plan-ahead record %s: %w", path, err)
	}
	return loomshed.AwaitStillMergesParent(record, found, producer == loomshed.NameDependencyAwait), nil
}

// readRecordedParentBranch returns the parent branch the pair's fabric origin record names.
func readRecordedParentBranch(l *lymcwd.Location) (string, error) {
	origin, found, err := fabricengine.ReadOrigin(l)
	if err != nil {
		return "", err
	}
	if !found {
		return "", fmt.Errorf("the pair has no fabric origin record")
	}
	return origin.ParentBranch, nil
}

// currentProducer returns the producer the run's status file names as current.
// It returns "" when the run has no status file or the file does not decode.
func (c *loomCLI) currentProducer() (string, error) {
	st, found, err := c.readRunStatus()
	if err != nil {
		return "", err
	}
	if !found {
		return "", nil
	}
	return st.CurrentProducer, nil
}

// parentBranchUnreadableMessage returns the refusal for a parked merge-in at a row that redoes its own.
// It applies when the pair's recorded parent branch could not be read.
// The merge then cannot be told apart from the row's own leftover.
// The message names retry, the verb the caller re-runs.
func parentBranchUnreadableMessage(err error, retry string) string {
	return "loom: could not read the pair's recorded parent branch to tell this parked merge-in from the row's own leftover: " + err.Error() + `; with no fabric origin record, run "lym loom start --parent <branch>" in the task worktree, which writes it, otherwise fix the file the message names and re-run "` + retry + `"`
}

// refuseOverUnfinishedMerge reports whether the verb named retry may proceed, given the pair's merge state.
// producer is the run's current producer.
// The verb proceeds over a parked merge-in of the recorded parent branch at a row that aborts and redoes its own.
// It does so only while that row still has the parent to merge.
// When it returns false, it has released bootstrapLock and recorded the envelope,
// and it leaves the park marker on disk.
func (c *loomCLI) refuseOverUnfinishedMerge(ctx context.Context, out io.Writer, bootstrapLock *lock.FileLock, retry, producer string) bool {
	st, err := c.midMerge(c.location)
	if err != nil {
		_ = bootstrapLock.Release()
		clihelp.SetExit(ctx, output.Err(out, rerunMessage(err, retry)))
		return false
	}
	var msg string
	switch st.Kind {
	case fabriclayout.MidMergeNone:
		return true
	case fabriclayout.MidMergeParked:
		if st.Verb == fabriclayout.MergeVerbMergeIn && redoesOwnMergeIn(producer) {
			parentBranch, err := c.recordedParentBranch(c.location)
			if err != nil {
				_ = bootstrapLock.Release()
				clihelp.SetExit(ctx, output.Err(out, parentBranchUnreadableMessage(err, retry)))
				return false
			}
			if ownMergeInLeftover(st, producer, parentBranch) {
				stillMerges, err := c.rowStillMergesParent(producer)
				if err != nil {
					_ = bootstrapLock.Release()
					clihelp.SetExit(ctx, output.Err(out, err.Error()+`; fix the file the message names and re-run "`+retry+`"`))
					return false
				}
				if stillMerges {
					return true
				}
			}
		}
		msg = `loom: a fabric merge is in progress in this worktree; resolve each listed path, mark it resolved with "lym fabric merge-stage <path>...", then run "lym fabric merge --continue" (or "lym fabric merge --abort" to discard the merge), then re-run "` + retry + `"; a session lym refuses the verb from reports status: FAILED and the orch runs it`
	default:
		msg = `loom: a git merge, cherry-pick or squash that fabric did not start is in progress in this worktree; conclude or abort it with git, then re-run "` + retry + `"`
	}
	conflicts := st.Conflicts
	if conflicts == nil {
		conflicts = []string{}
	}
	_ = bootstrapLock.Release()
	clihelp.SetExit(ctx, output.ErrFields(out, msg, map[string]any{"kind": shedrun.StartMergeInProgressKind, "conflicts": conflicts}))
	return false
}

// vouchForSpawnedResume records the handoff voucher for the status file as it stands, replacing any earlier voucher.
// It writes only when Tier 2 is on, since the voucher is consumed only then;
// a missing or unreadable status file, or a failed write, is only logged.
func (c *loomCLI) vouchForSpawnedResume() {
	if c.frictionDir == "" {
		return
	}
	st, found, err := state.ReadJSON[shedengine.Status](c.shedPaths.StatusPath, c.shedPaths.StatusLockPath)
	if err != nil {
		logger.Warn("loom: could not read the status file to vouch for the spawned resume", "path", c.shedPaths.StatusPath, "cause", err)
		return
	}
	if !found {
		logger.Warn("loom: no status file to vouch for the spawned resume", "path", c.shedPaths.StatusPath)
		return
	}
	recordHandoffVoucher(loomengine.LoomHandoffVoucher(c.location), loomengine.LoomHandoffVoucherLock(c.location), len(st.History), st.State)
}

// leaveDriverAtWork answers a start over a run whose run lock or driver lock is held, and spawns no driver.
// Over a running run it proceeds, since the driver is working.
// Over a run halted at a hand-back, the driver finishes its post-run work or still settles the stop:
// that is refused with the shedrun.StartNotParkedKind kind.
// When waiter lets the call wait, it writes no refusal and reports the park pending instead.
// A driver holding its driver lock with a standing wait record waits out a network failure:
// that is answered at once with a success envelope naming the wait, and the driver is left waiting.
//
// Unless it proceeds, it has released bootstrapLock, and has written out's envelope unless the park is pending.
func (c *loomCLI) leaveDriverAtWork(ctx context.Context, out io.Writer, bootstrapLock *lock.FileLock, driverLockHeld bool, waiter *parkWaiter) (proceeded, parkPending bool) {
	handBack, err := c.runHaltedAtHandBack()
	if err != nil {
		_ = bootstrapLock.Release()
		clihelp.SetExit(ctx, output.Err(out, statusReadFailedMessage(err)))
		return false, false
	}
	if handBack == "" {
		return true, false
	}
	_ = bootstrapLock.Release()
	if wait, driving := c.drivingDriverWait(driverLockHeld); driving {
		fields := c.startSuccessFields(seedSlug(c.location.WorktreeName), false)
		fields["message"] = drivingMessage(wait, "start put no driver to work and left it waiting")
		fields["waiting"] = wait
		output.Ok(out, fields)
		return false, false
	}
	if waiter.mayWait() {
		return false, true
	}
	message := "loom: a driver still holds the run lock and is finishing its post-run work; retry `" + retryStart + "` in a few seconds"
	if driverLockHeld {
		message = driverNotParkedMessage(handBack, retryStart)
	}
	clihelp.SetExit(ctx, output.ErrFields(out, message, map[string]any{"kind": shedrun.StartNotParkedKind}))
	return false, false
}

// runDriverSpawnAndWait spawns a driver when neither the run lock nor the driver lock is held.
// Otherwise it leaves the driver that holds one at work.
//
// Before a spawn it ends any driver session an earlier lym left in reed and removes a stale park marker.
// It also writes the handoff voucher for the status file as it stands, when Tier 2 is on.
// An unfinished merge is refused with the shedrun.StartMergeInProgressKind kind before any of that,
// and a working driver is left alone without a merge-state read.
//
// lockHeld must report whether the driver lock is held; the wait for the spawned driver reads it.
//
// Every return whose first result is false has released bootstrapLock, which must not be released again;
// unless its third result reports the park pending, it has also written out's envelope.
// On success it returns true and leaves bootstrapLock held for the caller to release.
// Its second result reports whether this invocation spawned a driver.
func (c *loomCLI) runDriverSpawnAndWait(ctx context.Context, out io.Writer, bootstrapLock *lock.FileLock, lockHeld func() (bool, error), waiter *parkWaiter) (bool, bool, bool) {
	runLockHeld, err := c.runLockHeld()
	if err != nil {
		_ = bootstrapLock.Release()
		clihelp.SetExit(ctx, output.Err(out, rerunMessage(err, retryStart)))
		return false, false, false
	}
	driverLockHeld, err := c.driverLockHeld()
	if err != nil {
		_ = bootstrapLock.Release()
		clihelp.SetExit(ctx, output.Err(out, rerunMessage(err, retryStart)))
		return false, false, false
	}

	// A driver holds the driver lock for its whole life but the run lock only inside a step,
	// and a step typed by hand holds the run lock alone, so a free pair of locks is needed for a spawn.
	if runLockHeld || driverLockHeld {
		proceeded, parkPending := c.leaveDriverAtWork(ctx, out, bootstrapLock, driverLockHeld, waiter)
		return proceeded, false, parkPending
	}

	producer, err := c.currentProducer()
	if err != nil {
		_ = bootstrapLock.Release()
		clihelp.SetExit(ctx, output.Err(out, statusReadFailedMessage(err)))
		return false, false, false
	}
	if !c.refuseOverUnfinishedMerge(ctx, out, bootstrapLock, retryStart, producer) {
		return false, false, false
	}
	if err := c.clearFormerDriver(); err != nil {
		_ = bootstrapLock.Release()
		clihelp.SetExit(ctx, output.Err(out, rerunMessage(err, retryStart)))
		return false, false, false
	}
	c.vouchForSpawnedResume()

	// The seam reaps the child in the background.
	// That matters for a driver that exits within milliseconds, such as a precondition failure on a fresh task.
	// proc.IsAlive would read a zombie as alive, and the handshake would spin its whole deadline.
	childPID, err := c.spawnGoDriver()
	if err != nil {
		_ = bootstrapLock.Release()
		clihelp.SetExit(ctx, output.Err(out, err.Error()))
		return false, false, false
	}
	if !c.awaitSpawnedDriver(ctx, out, bootstrapLock, childPID, lockHeld) {
		return false, false, false
	}
	return true, true, false
}

// clearFormerDriver ends any driver session an earlier lym left in reed and removes the run's stale park marker.
func (c *loomCLI) clearFormerDriver() error {
	if c.endLeftoverDrivers != nil {
		if err := c.endLeftoverDrivers(); err != nil {
			return err
		}
	}
	err := os.Remove(shedrun.ParkMarker(c.location, shedrun.ResolveRunID(c.location, c.runID)))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// awaitSpawnedDriver waits for the driver spawned as childPID to take the lock lockHeld reads.
// It reports whether the bootstrap proceeds.
// When it does not, it has released bootstrapLock and written out's envelope.
func (c *loomCLI) awaitSpawnedDriver(ctx context.Context, out io.Writer, bootstrapLock *lock.FileLock, childPID int, lockHeld func() (bool, error)) bool {
	alive := func() bool { return proc.IsAlive(childPID) }
	// Only the machine's own persisted state separates these two cases:
	// a wedged spawn, and a finished pass whose driver still does post-run bookkeeping once the run lock is released.
	// A read failure, and a status file that is not there at all, both report false:
	// neither is evidence the machine halted, so neither may shortcut the handshake.
	// The deadline stays the arbiter in that case.
	halted := func() bool {
		st, found, readErr := state.ReadJSON[shedengine.Status](c.shedPaths.StatusPath, c.shedPaths.StatusLockPath)
		if readErr != nil || !found {
			return false
		}
		return st.State != shedengine.StateRunning
	}
	wait := func() { time.Sleep(bootstrapHandshakePollInterval) }

	result, err := awaitRunLock(lockHeld, alive, halted, wait, bootstrapHandshakeAttempts)
	if err != nil {
		_ = bootstrapLock.Release()
		clihelp.SetExit(ctx, output.Err(out, err.Error()))
		return false
	}
	driverLogPath := loomengine.LoomDriverLog(c.location)
	if dispositionForHandshake(result) == handshakeRefuse {
		_ = bootstrapLock.Release()
		message, fields := driverStartingRefusal(driverLogPath)
		clihelp.SetExit(ctx, output.ErrFields(out, message, fields))
		return false
	}
	if result == awaitRunLockChildDied {
		// Not a failure: the driver ran to completion and exited before the handshake's first poll.
		// Every fast-halting run does this.
		// The bootstrap still reports success, because the run's status file and the driver log hold the outcome.
		logger.Info("loom: driver exited before the handshake observed the run lock; its outcome is recorded in the driver log", "pid", childPID, "log", driverLogPath)
	}
	if result == awaitRunLockHalted {
		// This line records which handshake path the bootstrap took when the machine is already halted.
		// On every resume of an already-halted run this arm fires on the handshake's first poll.
		// The driver has not done anything by then, so without this line the log holds no evidence of that path.
		// That also covers a child wedged before its first persist, not only one doing post-run bookkeeping.
		logger.Info("loom: driver is alive with the machine already halted; proceeding to the success envelope while it finishes post-run bookkeeping", "pid", childPID, "log", driverLogPath)
	}
	return true
}

// spawnOrAwaitPark puts a driver to work as the bootstrap needs,
// and waits while waiter lets it for a driver over a halted run to park.
// The caller must hold bootstrapLock, the lock at bootstrapLockPath.
// The lock is not held during the wait, so a Go driver's own step, which takes that lock, is never held off by it.
// A pause, a change of owner or a cancel can land while the call waits,
// so the checks that refuse a restart apply again after the wait.
// The session may be closed during the wait, so it and its status pane are restored after it;
// a failed restore is only logged.
// It releases the lock on every path out and reports whether the start proceeded and whether it put a driver to work.
// A start that did not proceed has written its envelope.
func (c *loomCLI) spawnOrAwaitPark(ctx context.Context, out io.Writer, bootstrapLockPath string, bootstrapLock *lock.FileLock, waiter *parkWaiter) (bool, bool) {
	for {
		proceeded, putDriverToWork, parkPending := c.runDriverSpawnAndWait(ctx, out, bootstrapLock, c.driverLockHeld, waiter)
		if !parkPending {
			if proceeded {
				_ = bootstrapLock.Release()
			}
			return proceeded, putDriverToWork
		}
		waiter.pauseBeforeRetry(ctx)
		if c.refuseRestart(ctx, out, retryStart) {
			return false, false
		}
		var err error
		if bootstrapLock, err = lock.AcquireWriteLock(bootstrapLockPath); err != nil {
			clihelp.SetExit(ctx, output.Err(out, rerunMessage(err, retryStart)))
			return false, false
		}
		c.restoreStatusPaneBeforeWake()
	}
}

// startSuccessFields returns the fields of `start`'s success envelope.
// Only when this start put a driver to work do they list the stencils changed since the run started.
// Only then may it warn the parent orch of them, so the parent gets no duplicate notice.
func (c *loomCLI) startSuccessFields(slug string, putDriverToWork bool) map[string]any {
	fields := startEnvelopeFields(slug, shedrun.ResolveRunID(c.location, c.runID), c.shedPaths.StatusPath)
	if !putDriverToWork {
		return fields
	}
	return withChangedStencils(fields, c.warnChangedStencils())
}

// startParkWaiter returns the park wait of one `start` call, as cmd's no-wait flag sets it.
func (c *loomCLI) startParkWaiter(cmd *cobra.Command) *parkWaiter {
	noWait, err := cmd.Flags().GetBool(shedrun.NoWaitFlag)
	if err != nil {
		panic(err)
	}
	return newParkWaiter(c.parkWait, noWait)
}

// startCmd builds the `start` subcommand: the session bootstrap.
func (c *loomCLI) startCmd() *cobra.Command {
	var parentFlag string
	var resumeParked bool

	cmd := &cobra.Command{
		Use:         "start",
		Short:       "bootstrap this worktree's task and launch its driver",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to begin a task in its worktree, and to carry the run on after a hand-back that waits on start.

start seeds the status file and commits it into the fabric when absent, brings up the
worktree's tmux session, and spawns the driver, a detached Go process. With a
driver already alive it ensures the substrate instead of spawning a second one.

It returns once the driver is up and never attaches to the session; watch it
with "lym reed attach". A run's first start pins the installed stencils; a
later start that spawns a driver lists under "stencils_changed" each one that
changed since.

It refuses with the kind "merge_in_progress" while the worktree holds an
unfinished merge, naming the conflicted paths and the remedy.
While the driver of a halted run finishes its post-run work or still settles
the stop, start waits for it and then acts. The wait lasts at most the keep-warm cap of the caller's role;
past it, or at once with --no-wait, start refuses with the kind
"driver_not_parked"; retry that one a few seconds later. A Go driver waiting
out a network failure drives the run: start answers at once, naming the wait,
and leaves it waiting.
It refuses with the kind "driver_starting" when its Go driver is alive but has
not taken its driver lock yet; the driver is left running.
It refuses with the kind "owned_elsewhere" over a run another machine owns,
naming the owner and "lym adopt".
While a pause covers this task it refuses with the kind "paused" and names
"lym tender resume".
A run the act rule waits on is refused with its way forward, such as a run
parked at a dependency wait row (kind "parked").

Example:
  lym loom start
  lym loom start --parent main
  lym loom start --no-wait`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			out := cmd.OutOrStdout()

			if resumeParked {
				if c.refuseUndrivenResume(ctx, out) {
					return nil
				}
				c.resumeParked = true
			}
			if c.refuseRestart(ctx, out, retryStart) {
				return nil
			}

			slug := seedSlug(c.location.WorktreeName)

			// The stage this helper returns is discarded here:
			// any failure gets the same envelope, whichever sub-step produced it.
			_, _, err := c.seedAndCommitBootstrap(slug, parentFlag)
			if err != nil {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}

			// Step 4: the lock's parent directory is the ephemeral-tree directory that also holds the run lock and driver log,
			// so creating it here also covers those.
			bootstrapLockPath := loomengine.LoomBootstrapLock(c.location)
			if err := os.MkdirAll(filepath.Dir(bootstrapLockPath), 0o755); err != nil {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}
			bootstrapLock, err := lock.AcquireWriteLock(bootstrapLockPath)
			if err != nil {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}
			// Released explicitly, not deferred: it must stay held across the spawn and the handshake below,
			// and it is released only once the run lock is observed held.
			// A plain defer would release it at RunE return, far too early.
			// The steps below release it themselves, at the points where it is no longer needed.

			if _, err := c.reed.Up(); err != nil {
				_ = bootstrapLock.Release()
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}
			if err := c.ensureStatusStrand(); errors.Is(err, errStatusStrandNotReplaced) {
				logger.Warn("loom: the status pane will be missing this run", "cause", err)
			} else if err != nil {
				_ = bootstrapLock.Release()
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}

			// A failure never fails the start: the follow state belongs to the viewer, not to the run.
			if err := c.reed.FollowRun(); err != nil {
				logger.Warn("loom: could not turn the viewer's follow state on", "err", err)
			}

			// The watchdog spawn is best-effort: a failure is only logged, and nothing is reported on the envelope.
			// It runs on every invocation:
			// the daemon is per-hub and reconciles a session that exists,
			// and the detached driver still spawns agent strands that need reconciling.
			// The bootstrap lock is still held here, so this call must never wait: a wait would extend the hold.
			// Never release the lock ahead of this call: it serialises the driver-spawn and handshake steps that follow.
			c.spawnWatchdog(c.location.HubPath, c.reed.TmuxPath(), c.reed.ShellPath(), c.suppressWatchdogSpawn)

			// The handshake seam is the real driver lock, which `lym loom drive` takes first and holds for life.
			proceeded, putDriverToWork := c.spawnOrAwaitPark(ctx, out, bootstrapLockPath, bootstrapLock, c.startParkWaiter(cmd))
			if !proceeded {
				return nil
			}

			// Step 7: the bootstrap lock is released by now.
			// The verb never attaches or switches a tmux client;
			// attaching is `lym reed attach`.
			output.Ok(out, c.startSuccessFields(slug, putDriverToWork))
			return nil
		},
	}

	cmd.Flags().StringVar(&parentFlag, "parent", "", "write the pair's provenance record once for a worktree created before that record existed; refused when it disagrees with an already-recorded value")
	cmd.Flags().Bool(shedrun.NoWaitFlag, false, `refuse at once with the kind "driver_not_parked" instead of waiting for the driver to park`)
	cmd.Flags().BoolVar(&resumeParked, shedrun.ResumeParkedFlag, false, "start the dobby's resume pass of a parked run, setting the park aside; refused for a run the parent's dobby does not drive")
	_ = cmd.Flags().MarkHidden(shedrun.ResumeParkedFlag)

	return cmd
}
