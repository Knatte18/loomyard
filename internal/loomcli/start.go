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
	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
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

// mustUseLLMDriverArm reports whether the run takes the llm arm, a strand launch,
// rather than the go arm, a detached spawn, from the run's recorded driver.
// Any value other than shedrun.DriverLLM, empty included, selects the go arm.
func mustUseLLMDriverArm(driver string) bool {
	return driver == shedrun.DriverLLM
}

// startLLMDriverArm launches the run's driver on the llm arm and returns once that driver is ready.
// driverAction and driverGUID describe the driver strand found before the launch, and runID names the run.
// It removes a dead driver strand before it launches the new one.
// It returns the started run's handle for the caller to log.
func (c *loomCLI) startLLMDriverArm(driverAction driverStrandAction, driverGUID string, runID string) (driverHandle, error) {
	choice, err := loomengine.ResolveDriver(c.cfg, c.registry)
	if err != nil {
		return nil, err
	}

	// The dead strand is removed before the relaunch:
	// starting first and removing second would leave two strands under one name,
	// and reed's add has no upsert semantics to reconcile them.
	if driverAction == driverStrandDead {
		if err := c.driverPaneProbe.RemoveDriverStrand(driverGUID); err != nil {
			return nil, err
		}
	}

	// The session addresses its run by slug, never the literal "self": the prompt and the report path
	// both carry the resolved run-id.
	resolvedRunID := shedrun.ResolveRunID(c.location, runID)
	reportPath := driverReportPath(c.location, resolvedRunID, time.Now, newDriverReportRand())
	if err := os.MkdirAll(filepath.Dir(reportPath), 0o755); err != nil {
		return nil, err
	}

	watched := driverWatched(shedrun.BattenWatchedMarker(c.location, resolvedRunID))
	engine := c.driverStarter.EngineName(choice)
	prompt, err := RenderDriverPrompt(c.runDeps.Geom.StencilsDir, c.parentName, resolvedRunID, reportPath, watched, engine)
	if err != nil {
		return nil, err
	}
	spec := driverSpec(prompt, engine, reportPath, choice)

	// Never tear down a strand only because reed could not answer the readiness check:
	// that says nothing about the agent, and it could kill a working driver.
	run, err := c.driverStarter.StartDriver(spec)
	if err != nil {
		return nil, shuttleengine.ModelKey{Module: "loom", Key: "driver"}.Wrap(err)
	}
	// The spawn is logged the way the Live-Substrate Spawn Observability invariant requires.
	// The driver is ready by now, so this one line records both the spawn and the ready observation.
	logger.Info("loom: driver strand is ready", "guid", run.StrandGUID(), "runDir", run.RunDir())
	return run, nil
}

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

// retryStart and retryResume are the two verbs that put a parked or dead driver back to work.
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

// isLandingProducer reports whether producer is the row that aborts and redoes its own parked merge-in.
func isLandingProducer(producer string) bool {
	return producer == loomshed.NameFinalize
}

// ownMergeInLeftover reports whether st is a parked merge-in of parentBranch that the producer aborts and redoes itself:
// a parked `merge-in` sourced from the parent branch, at Finalize.
func ownMergeInLeftover(st fabriclayout.MidMergeState, producer, parentBranch string) bool {
	return st.Kind == fabriclayout.MidMergeParked && st.Verb == fabriclayout.MergeVerbMergeIn && st.Source == parentBranch && isLandingProducer(producer)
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

// parentBranchUnreadableMessage returns the refusal for a parked merge-in at Finalize.
// It applies when the pair's recorded parent branch could not be read.
// The merge then cannot be told apart from the row's own leftover.
// The message names retry, the verb the caller re-runs.
func parentBranchUnreadableMessage(err error, retry string) string {
	return "loom: could not read the pair's recorded parent branch to tell this parked merge-in from the row's own leftover: " + err.Error() + `; with no fabric origin record, run "lym loom start --parent <branch>" in the task worktree, which writes it, otherwise fix the file the message names and re-run "` + retry + `"`
}

// refuseOverUnfinishedMerge reports whether the verb named retry may proceed, given the pair's merge state.
// producer is the run's current producer.
// A parked merge-in of the recorded parent branch at Finalize is that row's own leftover;
// the row aborts and redoes it, so it proceeds.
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
		if st.Verb == fabriclayout.MergeVerbMergeIn && isLandingProducer(producer) {
			parentBranch, err := c.recordedParentBranch(c.location)
			if err != nil {
				_ = bootstrapLock.Release()
				clihelp.SetExit(ctx, output.Err(out, parentBranchUnreadableMessage(err, retry)))
				return false
			}
			if ownMergeInLeftover(st, producer, parentBranch) {
				return true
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

// runDriverSpawnAndWait spawns a driver when the bootstrap needs one, on the arm driver names,
// or resumes a parked one.
//
// Before any spawn it removes a stale park marker (shedrun.ParkMarker).
// When no spawn is needed and the driver strand is live with the marker present, the driver is parked,
// so it spawns nothing and resumes that driver instead.
// Over a run halted at a hand-back, some cases are refused with the shedrun.StartNotParkedKind kind.
// One is a live strand with no marker.
// Another is a parked driver whose run lock is held.
// The others are a held run lock or driver lock with no live strand.
// That driver has not parked yet, is finishing its post-run work, or its Go driver is still settling.
// When waiter lets the call wait, it writes no refusal and its third result reports the park pending instead.
// A Go driver holding its driver lock with a standing wait record waits out a network failure:
// that is answered at once with a success envelope naming the wait, and the driver is left waiting.
// Over a running run it is a no-op, since the driver is working.
//
// On the spawn path only, when Tier 2 is on, it writes the handoff voucher for the status file as it stands.
// The parked-driver resume, the live-strand no-op and every refusal write no voucher.
//
// When this invocation would put a driver to work, by a spawn or by resuming a parked driver,
// an unfinished merge is refused with the shedrun.StartMergeInProgressKind kind before either happens.
// A live strand with no marker is never checked for a merge,
// so a working driver is attached to without a merge-state read.
//
// lockHeld must report whether the driver lock is held; it is consulted only on the go arm.
//
// Every return whose first result is false has released bootstrapLock, which must not be released again;
// unless its third result reports the park pending, it has also written out's envelope.
// On success it returns true and leaves bootstrapLock held for the caller to release.
// Its second result reports whether this invocation put a driver to work, by a spawn or by waking a parked driver.
// It is false for a working driver left alone.
func (c *loomCLI) runDriverSpawnAndWait(ctx context.Context, out io.Writer, driver string, bootstrapLock *lock.FileLock, lockHeld func() (bool, error), waiter *parkWaiter) (bool, bool, bool) {
	runLockPath := c.shedPaths.LockPath
	probe, runLockFree, err := lock.TryAcquireWriteLock(runLockPath)
	if err != nil {
		_ = bootstrapLock.Release()
		clihelp.SetExit(ctx, output.Err(out, rerunMessage(err, retryStart)))
		return false, false, false
	}
	if runLockFree {
		_ = probe.Release()
	}
	runLockHeld := !runLockFree
	driverLockHeld, err := c.driverLockHeld()
	if err != nil {
		_ = bootstrapLock.Release()
		clihelp.SetExit(ctx, output.Err(out, rerunMessage(err, retryStart)))
		return false, false, false
	}

	// One read of the strand table serves both the spawn predicate below and, on the llm arm, the corpse check.
	strands, err := c.driverPaneProbe.Strands()
	if err != nil {
		_ = bootstrapLock.Release()
		clihelp.SetExit(ctx, output.Err(out, rerunMessage(err, retryStart)))
		return false, false, false
	}
	driverAction, driverGUID := resolveDriverStrandAction(strands)
	if driverAction == driverStrandRetiring {
		// The detached remover of the old strand no-ops against the fresh strand's new guid.
		if err := c.driverPaneProbe.RemoveDriverStrand(driverGUID); err != nil {
			_ = bootstrapLock.Release()
			clihelp.SetExit(ctx, output.Err(out, rerunMessage(err, retryStart)))
			return false, false, false
		}
		driverAction, driverGUID = driverStrandNone, ""
	}
	strandLive := driverAction == driverStrandLive
	facts := loomcore.StartStrandFacts{
		MustSpawn:      mustSpawnDriver(runLockHeld, driverLockHeld, strandLive),
		RunLockHeld:    runLockHeld,
		DriverLockHeld: driverLockHeld,
		StrandLive:     strandLive,
	}

	// The resume branch reads only strand liveness and the park marker;
	// it never reads the seed's driver value a second time (Driver Choice Single-Site Invariant).
	markerPath := shedrun.ParkMarker(c.location, shedrun.ResolveRunID(c.location, c.runID))
	_, markerStatErr := os.Stat(markerPath)
	facts.MarkerPresent = markerStatErr == nil
	mustSpawn, parkedLive := facts.MustSpawn, facts.ParkedLive()

	// A live strand with no marker, and a held driver lock, are judged further down.
	if facts.PostRunWorkHolds() {
		handBack, err := c.runHaltedAtHandBack()
		if err != nil {
			_ = bootstrapLock.Release()
			clihelp.SetExit(ctx, output.Err(out, statusReadFailedMessage(err)))
			return false, false, false
		}
		if handBack != "" {
			_ = bootstrapLock.Release()
			if waiter.mayWait() {
				return false, false, true
			}
			clihelp.SetExit(ctx, output.ErrFields(out, "loom: a driver still holds the run lock and is finishing its post-run work; retry `"+retryStart+"` in a few seconds", map[string]any{"kind": shedrun.StartNotParkedKind}))
			return false, false, false
		}
	}

	if facts.PutsDriverToWork() {
		producer, err := c.currentProducer()
		if err != nil {
			_ = bootstrapLock.Release()
			clihelp.SetExit(ctx, output.Err(out, statusReadFailedMessage(err)))
			return false, false, false
		}
		if !c.refuseOverUnfinishedMerge(ctx, out, bootstrapLock, retryStart, producer) {
			return false, false, false
		}
	}
	if mustSpawn {
		for _, stale := range []string{markerPath, shedrun.ResumeReport(c.location, shedrun.ResolveRunID(c.location, c.runID))} {
			if err := os.Remove(stale); err != nil && !errors.Is(err, os.ErrNotExist) {
				_ = bootstrapLock.Release()
				clihelp.SetExit(ctx, output.Err(out, rerunMessage(err, retryStart)))
				return false, false, false
			}
		}
		c.vouchForSpawnedResume()
	} else if parkedLive {
		if _, err := c.resumeParkedDriver(driverGUID, retryStart); err != nil {
			_ = bootstrapLock.Release()
			if errors.Is(err, shuttleengine.ErrSessionBusy) {
				clihelp.SetExit(ctx, output.ErrFields(out, driverBusyMessage(err, retryStart), map[string]any{"kind": shedrun.StartDriverBusyKind}))
				return false, false, false
			}
			if errors.Is(err, shuttleengine.ErrPaused) {
				clihelp.SetExit(ctx, output.ErrFields(out, err.Error(), map[string]any{"kind": shedrun.StartPausedKind}))
				return false, false, false
			}
			clihelp.SetExit(ctx, output.Err(out, err.Error()))
			return false, false, false
		}
	} else if facts.DriverAtWork() {
		// A running run's driver is working, so there is nothing to do;
		// a silent success over a run halted at a hand-back would resume nothing.
		handBack, err := c.runHaltedAtHandBack()
		if err != nil {
			_ = bootstrapLock.Release()
			clihelp.SetExit(ctx, output.Err(out, statusReadFailedMessage(err)))
			return false, false, false
		}
		if handBack != "" {
			_ = bootstrapLock.Release()
			if wait, driving := c.drivingDriverWait(driverLockHeld); driving {
				fields := c.startSuccessFields(driver, seedSlug(c.location.WorktreeName), false)
				fields["message"] = drivingMessage(wait, "start put no driver to work and left it waiting")
				fields["waiting"] = wait
				output.Ok(out, fields)
				return false, false, false
			}
			if waiter.mayWait() {
				return false, false, true
			}
			clihelp.SetExit(ctx, output.ErrFields(out, driverNotParkedMessage(handBack, retryStart), map[string]any{"kind": shedrun.StartNotParkedKind}))
			return false, false, false
		}
	}

	var childPID int
	if mustSpawn && mustUseLLMDriverArm(driver) {
		_, err = c.startLLMDriverArm(driverAction, driverGUID, c.runID)
		if err != nil {
			_ = bootstrapLock.Release()
			clihelp.SetExit(ctx, output.Err(out, err.Error()))
			return false, false, false
		}
	} else if mustSpawn {
		// The seam reaps the child in the background.
		// That matters for a driver that exits within milliseconds, such as a precondition failure on a fresh task.
		// proc.IsAlive would read a zombie as alive, and the handshake below would spin its whole deadline.
		pid, err := c.spawnGoDriver()
		if err != nil {
			_ = bootstrapLock.Release()
			clihelp.SetExit(ctx, output.Err(out, err.Error()))
			return false, false, false
		}
		childPID = pid
	}

	// Step 6, go arm, with the bootstrap lock still held.
	// The handshake stays the go path's alone.
	// This block never runs on the llm arm, is never widened to cover it,
	// and is never moved into a shared helper that reaches it.
	if mustSpawn && !mustUseLLMDriverArm(driver) {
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
			return false, false, false
		}
		driverLogPath := loomengine.LoomDriverLog(c.location)
		if dispositionForHandshake(result) == handshakeRefuse {
			_ = bootstrapLock.Release()
			message, fields := driverStartingRefusal(driverLogPath)
			clihelp.SetExit(ctx, output.ErrFields(out, message, fields))
			return false, false, false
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
	}

	return true, mustSpawn || parkedLive, false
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
func (c *loomCLI) spawnOrAwaitPark(ctx context.Context, out io.Writer, driver, bootstrapLockPath string, bootstrapLock *lock.FileLock, waiter *parkWaiter) (bool, bool) {
	for {
		proceeded, putDriverToWork, parkPending := c.runDriverSpawnAndWait(ctx, out, driver, bootstrapLock, c.driverLockHeld, waiter)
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
func (c *loomCLI) startSuccessFields(driver, slug string, putDriverToWork bool) map[string]any {
	fields := startEnvelopeFields(driver, slug, shedrun.ResolveRunID(c.location, c.runID), c.shedPaths.StatusPath)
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
		Short:       "bootstrap this worktree's task and launch its driver session",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `start bootstraps this worktree's task and launches its driver: it seeds
the status file and commits it into the fabric when absent, brings up the
worktree's tmux session, and spawns the driver the run's seed records, the
detached Go runner or a Claude strand running the loom driver. With a driver
already alive it ensures the substrate instead of spawning a second one, and
a live loom driver parked at a hand-back is resumed in its own pane.

Reach for it in a task worktree to begin the task, and again after any
hand-back that waits on start to carry the run on.

It returns once the driver is up and never attaches to the session; watch it
with "lym reed attach". A run's first start pins the installed stencils; a
later start that spawns or wakes a driver lists under "stencils_changed" each
one that changed since.

It refuses with the kind "merge_in_progress" while the worktree holds an
unfinished merge, naming the conflicted paths and the remedy.
While the driver of a halted run finishes its post-run work, a Go driver still
settles the stop, or a live loom driver has not parked yet, start waits for it
and then acts. The wait lasts at most the keep-warm cap of the caller's role;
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
			// This call is the only read of the driver: seedAndCommitBootstrap has just written or found this run's seed,
			// so a second shedrun.ReadSeed here would re-read a value already in hand.
			_, driver, _, err := c.seedAndCommitBootstrap(slug, parentFlag)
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
			// It runs on every invocation, on both arms:
			// the daemon is per-hub and reconciles a session that exists,
			// and the detached driver still spawns agent strands that need reconciling.
			// The bootstrap lock is still held here, so this call must never wait: a wait would extend the hold.
			// Never release the lock ahead of this call: it serialises the driver-spawn and handshake steps that follow.
			c.spawnWatchdog(c.location.HubPath, c.reed.TmuxPath(), c.reed.ShellPath(), c.suppressWatchdogSpawn)

			// The go arm's handshake seam is the real driver lock, which `lym loom drive` takes first and holds for life.
			proceeded, putDriverToWork := c.spawnOrAwaitPark(ctx, out, driver, bootstrapLockPath, bootstrapLock, c.startParkWaiter(cmd))
			if !proceeded {
				return nil
			}

			// Step 7: the bootstrap lock is released by now.
			// The verb never attaches or switches a tmux client;
			// attaching is `lym reed attach`.
			output.Ok(out, c.startSuccessFields(driver, slug, putDriverToWork))
			return nil
		},
	}

	cmd.Flags().StringVar(&parentFlag, "parent", "", "write the pair's provenance record once for a worktree created before that record existed; refused when it disagrees with an already-recorded value")
	cmd.Flags().Bool(shedrun.NoWaitFlag, false, `refuse at once with the kind "driver_not_parked" instead of waiting for the driver to park`)
	cmd.Flags().BoolVar(&resumeParked, shedrun.ResumeParkedFlag, false, "start the dobby's resume pass of a parked run, setting the park aside; refused for a run the parent's dobby does not drive")
	_ = cmd.Flags().MarkHidden(shedrun.ResumeParkedFlag)

	return cmd
}
