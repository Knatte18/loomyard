package pairteardown

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// RemoveQuietWait is the quiet-wait bound `lym fabric remove` passes.
// It is a constant rather than config: the wait never kills a working driver on the operator path,
// and an unbounded wait would hang the hub's land step.
const RemoveQuietWait = 2 * time.Minute

// quietPollInterval is the pause between two quiet probes.
// The probe count is capped from the quiet wait and this interval, never read off a clock.
const quietPollInterval = 2 * time.Second

// ErrDriverBusy is the sentinel error for a teardown that refused a still-busy driver when its quiet wait ran out.
var ErrDriverBusy = errors.New("pair driver is busy")

// Request names the pair to end and the caller's policy on a busy driver.
type Request struct {
	// Slug names the pair.
	Slug string
	// Force and Remote are passed to the refusal probe and the removal.
	Force  bool
	Remote bool
	// QuietWait bounds the wait for the driver to go quiet; zero probes once.
	QuietWait time.Duration
	// RefuseWhenBusy makes a spent quiet wait refuse the teardown with a busy error instead of ending the driver.
	RefuseWhenBusy bool
	// Landed says the caller knows the pair's work landed, so its board entry is marked done after the removal.
	Landed bool
	// Local removes the pair with no origin step and no board write.
	// A busy teardown or records write lock surfaces as fabricengine.ErrPairBusy.
	Local bool
	// Snapshot keeps the uncommitted paths of the task and records under a local tag before the removal, in both modes.
	Snapshot bool
	// LeaveClaim, in origin mode, leaves the pair's board claim to the caller; the removal reads no landed answer.
	LeaveClaim bool
	// ClearStray deletes a non-worktree directory at the task worktree's path, such as build output, once the pair is gone.
	// Set it only for the caller's own pair or on operator request; a failed delete wraps fabricengine.ErrStrayPathKept.
	ClearStray bool
	// AfterSnapshot runs after the snapshot and before the removal; an error stops the removal and keeps the snapshot tag.
	AfterSnapshot func() error
	// Verdict is the caller's origin reconcile verdict for the slug, empty when it ran none.
	// An ended or owned_elsewhere verdict skips the driver checks.
	Verdict fabriclayout.EntryState
	// Rerun is the caller's command that retries the removal.
	// A held teardown lock's refusal and the pending-teardown record name it; empty names `lym fabric remove <slug>`.
	Rerun string
}

// rerunCommand returns the command that retries the removal req asks for.
func (r Request) rerunCommand() string {
	if r.Rerun != "" {
		return r.Rerun
	}
	return "lym fabric remove " + r.Slug
}

// SessionResult reports EndSession's outcome.
type SessionResult struct {
	// Ended is true when the session end ran: Engine.Down on a present task worktree, or a reap by name on a gone one.
	Ended bool
	// AbandonedSession names a foreign session reed's Down reported and did not kill; empty in every ordinary teardown.
	AbandonedSession string
	// DriverWasLive is true when the bound was spent with the driver still busy and the caller's policy ended it anyway.
	DriverWasLive bool
	// EndedProcesses lists the pair's registered processes and their descendants that the end signalled and found gone.
	EndedProcesses []runproc.Ended
	// Survivors lists the processes still alive after that end, reported only when the caller does not refuse a busy driver.
	Survivors []runproc.Ended
}

// Result is Run's outcome: both phases, with the removal passed through whole.
type Result struct {
	Session SessionResult
	Removal fabriclayout.RemoveResult
	// Warning names the step owed to settle the batten run record the removal left, unless the caller settles it.
	Warning string
}

// quietState is one quiet probe's answer.
type quietState struct {
	quiet bool
	// driver names the live driver strand blocking quiet; empty when no driver strand blocks.
	driver string
	// loop is true when the pair's loop lock is held, so a detached step loop is live or starting.
	loop bool
	// goDriver is true when the Go driver's lock is held, so a detached Go driver is live between its steps.
	goDriver bool
}

// Teardown runs the pair-teardown sequence.
// Each substrate sits behind an unexported function field so the untagged tests drive the sequence with fakes.
type Teardown struct {
	prime    *lymcwd.Location
	interval time.Duration
	// goos is the operating system the way forward of a held driver lock is worded for.
	goos string
	// lymBinary returns the path of the lym binary the sandbox clear runs.
	lymBinary func() (string, error)

	gone    func(slug string) (bool, error)
	quiet   func(slug string) (quietState, error)
	refusal func(slug string, force, remote bool) error
	// endOwned ends the pair's processes.
	// It spares the caller, its ancestors, roles named in spare, teardown children and the orch.
	endOwned func(slug string, spare ...string) ([]runproc.Ended, error)
	// driverLockHeld reports whether the present task worktree's Go-driver lock is held.
	driverLockHeld func(slug string) (bool, error)
	// battenAlive reports whether the slug's run has a live owner: a registered batten process or a dobby between passes.
	battenAlive func(slug string) (bool, error)
	// parentOf names the slug of the pair's parent, or "" for the prime.
	parentOf func(slug string) (string, error)
	// cancelling reports whether a batten cancel of the slug is under way or was interrupted.
	cancelling func(slug string) bool
	// driverPID returns the pid of the slug's live registered driver; found is false when there is none.
	driverPID func(slug string) (pid int, found bool)
	// paused reports whether a live pause entry covers the slug, and whether a hub entry is among those covering it.
	paused func(slug string) (covered, hubEntry bool, err error)
	// awaitOrPass waits for the pair's run lock before the owned processes are ended.
	// A holder the end reaches passes at the bound; retry names the step the operator runs again, which a refusal names.
	awaitOrPass func(ctx context.Context, slug string, paused, hubEntry bool, retry string) error
	// ownedProcesses lists the slug's live registered processes.
	ownedProcesses func(slug string) ([]runproc.Record, error)
	endSession     func(slug string, gone bool) (ended bool, abandoned string, err error)
	remove         func(req Request) (fabriclayout.RemoveResult, error)
	// removeStray deletes a path at the slug's task worktree location that is no worktree and reports whether it deleted anything.
	removeStray func(slug string) (bool, error)
	// snapshot keeps the uncommitted paths under a local snapshot tag, recorded into rec; the tag is empty if none.
	snapshot func(rec *fabricengine.Mutations, slug string) (tag string, paths []string, err error)
	// archive copies the pair's trace and verify logs into the hub's log archive; it never fails the teardown.
	archive func(slug string)
	// clearSandbox empties the slug's worktree of the throwaway sandbox hubs a hardener run left there, before the removal.
	// It reports whether the worktree held a sandbox root and the clear ran.
	// A worktree with no root answers false and starts nothing.
	clearSandbox func(slug string) (cleared bool, err error)
	// closePR closes the run's open pull request, since an unlanded teardown would leave it pending; it never fails.
	closePR func(slug string)
	// dropRunMail drops the hub's unread creel mail tagged with the removed pair's run; it never fails.
	dropRunMail func(slug string)
	sleep       func(ctx context.Context, d time.Duration) error

	// landingStands reports whether a landing the pair carries or holds is still owed; nil reads none standing.
	landingStands func(slug string) (bool, error)

	// landed reports whether the present task worktree's run finished a Finalize.
	landed func(slug string) (bool, error)
	// parked reports whether the slug's run is judged parked from its committed park mark.
	parked func(slug string) (bool, error)
	// battenRun reports whether batten seeded a run for the slug on the prime, and that run's state.
	battenRun func(slug string) (seeded bool, state string, err error)
	// readClaim reads the status of the slug's board entry; found is false when the board holds no such entry.
	readClaim func(slug string) (status *string, found bool, err error)
	// writeClaim sets the status of the slug's board entry, or clears it with a nil status.
	writeClaim func(slug string, status *string) error

	// battenRecord reads the batten run record of the slug on the prime; found is false when the run has none.
	// Nil reads as no record.
	battenRecord func(slug string) (status shedengine.Status, found bool, err error)
	// removeCancelledRecord deletes the slug's batten run record when its state is cancelled, and reports whether it did.
	// Nil removes nothing.
	removeCancelledRecord func(slug string) (removed bool, err error)

	// killCapture terminates the pair's drift capture job, which ends the capture child and its command on Windows.
	killCapture func(slug string) (bool, error)
	// killLoop kills the pair's loop and its in-flight step tree.
	killLoop func(slug string) (bool, error)
	// seizeLoop runs kill, takes the pair's loop lock and leaves the teardown's mark in the pid file;
	// its release function drops the lock, and with sessionEnded false first restores the pid file.
	seizeLoop func(ctx context.Context, slug string, kill func() (bool, error)) (release func(sessionEnded bool) error, err error)
	// awaitRunLock waits for the pair's run lock to be released and names its holder when the bound passes.
	awaitRunLock func(ctx context.Context, slug string) error

	// holdWriteLocks takes the prime's and the pair's records write locks, each bounded by writeLockWait; its release drops them.
	holdWriteLocks func(slug string) (release func() error, err error)
	// stopStrands stops the present task worktree's live strands through shuttle and returns their names.
	stopStrands func(slug string) ([]string, error)
	// writeLockWait bounds the wait for each records write lock in the cancel phase.
	writeLockWait time.Duration
}

// New wires the production substrates from the hub's prime location.
func New(prime *lymcwd.Location) (*Teardown, error) {
	if prime == nil {
		return nil, errors.New("pairteardown: New needs the hub's prime location")
	}
	t := &Teardown{prime: prime, interval: quietPollInterval, goos: runtime.GOOS, sleep: sleepCtx, writeLockWait: runLockWait, lymBinary: selfexec.LymBinary}
	t.holdWriteLocks = t.holdRecordsWriteLocks
	t.stopStrands = t.stopPairStrands
	t.gone = t.taskWorktreeGone
	t.quiet = t.probeQuiet
	t.endOwned = t.endOwnedProcesses
	t.driverLockHeld = t.driverLockHeldIn
	t.battenAlive = t.registeredBattenAlive
	t.parentOf = func(slug string) (string, error) { return hubgeom.ParentOf(prime, slug) }
	t.cancelling = func(slug string) bool { return cancelUnderWay(prime, slug) }
	t.removeCancelledRecord = t.removeCancelledRunRecord
	t.driverPID = t.driverRecordPID
	t.paused = t.pausedIn
	t.awaitOrPass = t.awaitRunLockOrPass
	t.ownedProcesses = func(slug string) ([]runproc.Record, error) {
		return runproc.List(fabriclayout.RunProcDir(prime.HubPath), slug)
	}
	t.refusal = func(slug string, force, remote bool) error {
		top, err := t.topology()
		if err != nil {
			return err
		}
		return top.RemoveRefusal(prime, slug, force, remote)
	}
	t.endSession = t.endReedSession
	t.archive = t.archivePairLogs
	t.clearSandbox = t.clearWorktreeSandbox
	t.closePR = t.closePairPullRequest
	t.dropRunMail = t.dropPairRunMail
	t.killCapture = t.killPairCapture
	t.killLoop = t.killPairLoop
	t.seizeLoop = t.holdPairLoopLock
	t.awaitRunLock = t.awaitPairRunLock
	t.landingStands = func(slug string) (bool, error) {
		pair, err := lymcwd.NamedWorktree(prime.HubPath, slug)
		if err != nil {
			return false, err
		}
		return LandingStands(prime.HubPath, slug, pair)
	}
	t.landed = t.childLanded
	t.parked = t.judgedParked
	t.battenRun = t.battenRunState
	t.readClaim = t.readBoardClaim
	t.writeClaim = t.writeBoardClaim
	t.battenRecord = func(slug string) (shedengine.Status, bool, error) { return ReadBattenRecord(prime, slug) }
	t.remove = func(req Request) (fabriclayout.RemoveResult, error) {
		top, err := t.topology()
		if err != nil {
			return fabriclayout.RemoveResult{}, err
		}
		return removeThrough(top, prime, req)
	}
	t.removeStray = func(slug string) (bool, error) {
		top, err := t.topology()
		if err != nil {
			return false, err
		}
		return top.RemoveStrayTaskPath(prime, slug)
	}
	t.snapshot = func(rec *fabricengine.Mutations, slug string) (string, []string, error) {
		top, err := t.topology()
		if err != nil {
			return "", nil, err
		}
		return top.SnapshotUncommitted(rec, prime, slug)
	}
	return t, nil
}

// pairRemover removes a pair, with its origin steps or locally.
type pairRemover interface {
	Remove(l *lymcwd.Location, slug string, force, remote bool, rerun string) (fabriclayout.RemoveResult, error)
	RemoveLocal(l *lymcwd.Location, slug string, force bool) (fabriclayout.RemoveResult, error)
}

// removeThrough asks remover for the removal req names.
func removeThrough(remover pairRemover, prime *lymcwd.Location, req Request) (fabriclayout.RemoveResult, error) {
	if req.Local {
		return remover.RemoveLocal(prime, req.Slug, req.Force)
	}
	return remover.Remove(prime, req.Slug, req.Force, req.Remote, req.Rerun)
}

// EndSession ends a pair's work and session ahead of its removal.
// It runs in order: it waits for the driver to go quiet, probes for removal refusals, and ends the registered processes;
// then it ends the loop and step tree, waits for the run lock, and ends the session.
// A pair with nothing left to do skips the quiet wait.
// So does a pair that is paused, ended, owned by another machine, or done locally while batten is not running.
// With the task worktree present, it waits for the run lock first instead,
// and a holder that a pause or a network-gate wait leaves is passed on to the owned-process end.
// A refusal or a busy driver leaves the session and its strands untouched,
// and a refusal ends no registered process.
// The registered processes are ended for a present or a gone task worktree.
// The pair's drift capture job, which only Windows holds, is ended too.
// With Request.RefuseWhenBusy, surviving processes and a driver lock still held refuse the teardown with ErrDriverBusy;
// otherwise survivors land in the result and a held lock sets DriverWasLive.
// The loop lock is held from the kill until the session has ended,
// and the teardown's mark stays in the loop's pid file after it,
// so no step starts once the session end begins.
// A failure before the session end puts the pid file back.
func (t *Teardown) EndSession(ctx context.Context, req Request) (SessionResult, error) {
	var res SessionResult

	gone, err := t.gone(req.Slug)
	if err != nil {
		return res, err
	}
	if !gone {
		skipped, err := t.driverChecksSkipped(req)
		if err != nil {
			return res, err
		}
		if skipped {
			covered, hubEntry, err := t.paused(req.Slug)
			if err != nil {
				return res, err
			}
			if err := t.awaitOrPass(ctx, req.Slug, covered, hubEntry, "the removal"); err != nil {
				return res, err
			}
		} else {
			res.DriverWasLive, err = t.waitQuiet(ctx, req)
			if err != nil {
				return res, err
			}
		}
	}

	if err := t.refusal(req.Slug, req.Force, req.Remote); err != nil {
		return res, err
	}

	if err := t.endOwnedBeforeSession(&res, req, gone); err != nil {
		return res, err
	}

	if _, err := t.killCapture(req.Slug); err != nil {
		return res, fmt.Errorf("end the pair's drift capture: %w", err)
	}

	var releaseLoopLock func(sessionEnded bool) error
	if !gone {
		releaseLoopLock, err = t.seizeLoop(ctx, req.Slug, func() (bool, error) { return t.killLoop(req.Slug) })
		if err != nil {
			return res, err
		}
		if err := t.awaitRunLock(ctx, req.Slug); err != nil {
			return res, errors.Join(err, releaseLoopLock(false))
		}
	}

	ended, abandoned, err := t.endSession(req.Slug, gone)
	res.Ended = ended
	res.AbandonedSession = abandoned
	if releaseLoopLock != nil {
		err = errors.Join(err, releaseLoopLock(err == nil))
	}
	if err != nil {
		return res, err
	}
	logger.Info("pairteardown: session ended", "slug", req.Slug, "ended", ended, "task_worktree_gone", gone, "driver_was_live", res.DriverWasLive)
	return res, nil
}

// endOwnedBeforeSession ends the pair's registered processes and, with the task worktree present, re-checks the driver lock they should have released.
// The lock still held means a process the owner record could not reach, such as one an older binary started.
func (t *Teardown) endOwnedBeforeSession(res *SessionResult, req Request, gone bool) error {
	ended, err := t.endOwned(req.Slug)
	res.EndedProcesses = ended
	var survivors *runproc.SurvivorsError
	switch {
	case errors.As(err, &survivors):
		res.Survivors = survivors.Survivors
		if req.RefuseWhenBusy {
			return survivorsBusyError(req.Slug, survivors.Survivors)
		}
		logger.Warn("pairteardown: processes of the pair survived the end", "slug", req.Slug, "survivors", survivorNames(survivors.Survivors))
	case err != nil:
		return fmt.Errorf("end the pair's registered processes: %w", err)
	}
	if gone {
		return nil
	}

	held, err := t.driverLockHeld(req.Slug)
	if err != nil {
		return err
	}
	if !held {
		return nil
	}
	if req.RefuseWhenBusy {
		return t.driverLockBusyError(req.Slug, "the removal")
	}
	logger.Warn("pairteardown: ending a pair whose driver lock is still held", "slug", req.Slug)
	res.DriverWasLive = true
	return nil
}

// survivorNames renders each survivor as "pid (role)".
func survivorNames(survivors []runproc.Ended) string {
	names := make([]string, len(survivors))
	for i, survivor := range survivors {
		names[i] = fmt.Sprintf("%d (%s)", survivor.PID, survivor.Role)
	}
	return strings.Join(names, ", ")
}

// survivorsBusyError builds the ErrDriverBusy refusal for registered processes that survived the end.
func survivorsBusyError(slug string, survivors []runproc.Ended) error {
	return fmt.Errorf("%w: processes of pair %q survived the end: %s; retry the removal once they are gone", ErrDriverBusy, slug, survivorNames(survivors))
}

// driverLockBusyError builds the ErrDriverBusy refusal for a driver lock held after the owned processes were ended.
// retry names the step the operator retries once the holder is gone.
func (t *Teardown) driverLockBusyError(slug, retry string) error {
	pair, err := lymcwd.NamedWorktree(t.prime.HubPath, slug)
	if err != nil {
		return fmt.Errorf("locate the driver lock of pair %q: %w", slug, err)
	}
	lockPath := shedrun.DriverLock(pair, shedrun.SelfRunID)
	var wayForward string
	switch {
	case t.goos != "windows":
		wayForward = "find the holder in the replaced-binary part of `lym tender status` or with `ps`, end it, then retry " + retry
	default:
		if pid, found := t.driverPID(slug); found {
			wayForward = fmt.Sprintf("end the driver with `taskkill /PID %d /T /F`, then retry %s", pid, retry)
		} else {
			wayForward = fmt.Sprintf("end the `lym loom drive` process of the pair in Task Manager, the one holding %s, then retry %s", lockPath, retry)
		}
	}
	return fmt.Errorf("%w: the driver lock %s of pair %q is held by a process the owner record does not reach; %s", ErrDriverBusy, lockPath, slug, wayForward)
}

// RemovePair closes the run's open pull request, archives the pair's logs, and removes the pair.
// It then settles the pair's board claim.
// It runs only after the session end succeeded for the same request:
// Run and batten's one-row producer are its only sequencers.
// The pull request is closed first, after the snapshot and before the archive and the removal,
// so the record under the run's scratch directory is still there,
// and a failure to close it never stops the teardown.
// The archive copies and never fails the teardown, so the removal follows it whatever it did.
// A worktree that holds a hardener sandbox root has it cleared after the archive and before the removal,
// so no process or server of a sandbox hub outlives the worktree it ran in.
// A failed clear keeps the worktree and returns the failure with the way forward.
//
// Whether the pair's work landed is req.Landed, or else read before the removal from the task worktree's status file;
// the file goes with the worktree, so a task worktree already gone is not landed,
// and its claim falls to the batten-state rule.
// A failed read of that answer leaves the board alone.
// A failed removal returns its result and error with the board untouched,
// and the settle only warns on a failure.
//
// With req.Local the removal has no origin step and the board is never read or written.
// With req.Snapshot, local or not, the pair's uncommitted paths are first kept under a local snapshot tag.
// Then req.AfterSnapshot runs, and the pair is removed.
// A refused snapshot or a failed AfterSnapshot returns its error with nothing removed,
// and a refused snapshot never runs AfterSnapshot.
// The returned result carries the snapshot's tag, paths and mutation record on every return after the snapshot step.
//
// With req.LeaveClaim and no req.Local, the landed answer is not read and the board claim is not settled.
// The caller does that itself.
//
// With req.ClearStray, a non-worktree directory at the task worktree's path is deleted before the claim is settled.
// It follows a removal that left the pair gone, succeeded, found nothing of the pair, or kept a refilled directory.
//
// RemovePair removes the task's pair.
// When req.Snapshot is set, it keeps the uncommitted paths under a snapshot tag first.
// A failed delete returns its error; a delete that clears a kept directory reports the removal as succeeded.
//
// A successful removal drops the hub's unread creel mail tagged with the pair's run,
// so no notice about the gone run reaches an orch as live; a failed drop never fails the teardown.
//
// While a landing the pair carries or holds is still owed, it refuses with ErrLandingStands before anything is touched.
// A successful removal also removes the pair's push ledger entry.
func (t *Teardown) RemovePair(req Request) (fabriclayout.RemoveResult, error) {
	if err := t.refuseWhileLandingStands(req.Slug, req.rerunCommand()); err != nil {
		return fabriclayout.RemoveResult{}, err
	}

	var snap snapshotOutcome
	if req.Snapshot {
		var err error
		snap, err = t.takeSnapshot(req)
		if err != nil {
			return snap.applyTo(fabriclayout.RemoveResult{}), err
		}
	}

	t.closePR(req.Slug)

	settles := !req.Local && !req.LeaveClaim
	landed, landedKnown := req.Landed, settles
	if !landed && settles {
		gone, err := t.gone(req.Slug)
		switch {
		case err != nil:
			logger.Warn("pairteardown: could not tell whether the task worktree is gone, so the board claim is left alone", "slug", req.Slug, "cause", err)
			landedKnown = false
		case !gone:
			landed, err = t.landed(req.Slug)
			if err != nil {
				logger.Warn("pairteardown: could not read whether the run landed, so the board claim is left alone", "slug", req.Slug, "cause", err)
				landedKnown = false
			}
		}
	}

	t.archive(req.Slug)
	if _, err := t.clearSandbox(req.Slug); err != nil {
		worktree := fabricengine.WorktreePath(t.prime, req.Slug)
		return snap.applyTo(fabriclayout.RemoveResult{}), fmt.Errorf(
			"clear the sandbox root of pair %q: %w; way forward: run `lym harden sandbox clear` in %s, then run the removal again: `lym fabric remove %s`, or `lym loom resume` for a batten run's Worktree-Teardown",
			req.Slug, err, worktree, req.Slug)
	}
	res, err := t.remove(req)
	res = snap.applyTo(res)
	if req.ClearStray {
		res, err = t.clearStray(req.Slug, res, err)
	}
	if err != nil {
		return res, err
	}
	t.dropRunMail(req.Slug)
	t.dropPairLedgerEntry(req.Slug)
	t.dropAccountRow(req.Slug)
	if landedKnown {
		t.settleBoardClaim(req.Slug, landed)
	}
	return res, nil
}

// dropAccountRow removes the removed pair slug's Claude account row from the hub's machine-local account file.
// A failed drop never fails the teardown: it is logged at Warn, and a new worktree of the slug resolves its row afresh.
func (t *Teardown) dropAccountRow(slug string) {
	worktree := shuttleengine.Worktree{Name: slug, Kind: shuttleengine.WorktreeTask, AccountDir: fabriclayout.ClaudeAccountsDir(t.prime.HubPath)}
	keeper, ok := shuttleengines.AccountKeeper(fabricengine.ConfigDirs(t.prime), worktree)
	if !ok {
		return
	}
	if err := keeper.DropAccount(); err != nil {
		logger.Warn("pairteardown: dropping the removed pair's Claude account row failed", "slug", slug, "error", err)
	}
}

// clearWorktreeSandbox runs `lym harden sandbox clear` in the slug's task worktree when it holds a sandbox root,
// and it waits for the verb to end.
// A worktree with no root, or none at all, answers false and starts nothing.
func (t *Teardown) clearWorktreeSandbox(slug string) (bool, error) {
	worktree := fabricengine.WorktreePath(t.prime, slug)
	if !fileExists(filepath.Join(worktree, lymdirs.DotLymDirName, lymdirs.HardenSandboxDirName)) {
		return false, nil
	}
	exe, err := t.lymBinary()
	if err != nil {
		return false, err
	}
	args := []string{"harden", "sandbox", "clear"}
	cmd := exec.Command(exe, args...)
	cmd.Dir = worktree
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Start(); err != nil {
		logger.Warn("pairteardown: spawn sandbox clear failed", "slug", slug, "exe", exe, "args", args, "error", err)
		return false, err
	}
	logger.Info("pairteardown: spawned sandbox clear", "slug", slug, "exe", exe, "args", args, "dir", worktree, "pid", cmd.Process.Pid)
	if err := cmd.Wait(); err != nil {
		return false, fmt.Errorf("%w: %s", err, strings.TrimSpace(output.String()))
	}
	return true, nil
}

// clearStray deletes a directory at the task worktree's path that is no worktree, after a removal left the pair gone.
// Any other removal error is returned as it is, since the pair may still stand.
// When the removal kept the stray path, the call reports success instead of the kept-path error.
func (t *Teardown) clearStray(slug string, res fabriclayout.RemoveResult, err error) (fabriclayout.RemoveResult, error) {
	if err != nil && !errors.Is(err, fabricengine.ErrPairNotFound) && !errors.Is(err, fabricengine.ErrStrayPathKept) {
		return res, err
	}
	removed, strayErr := t.removeStray(slug)
	if strayErr != nil {
		return res, strayErr
	}
	if removed {
		logger.Info("pairteardown: a directory that is no worktree was deleted at the task worktree's path", "slug", slug)
	}
	res.StrayPathDeleted = removed
	res.StrayPath = ""
	if errors.Is(err, fabricengine.ErrStrayPathKept) {
		return res, nil
	}
	return res, err
}

// snapshotOutcome is what the snapshot step of a local removal produced.
type snapshotOutcome struct {
	tag   string
	paths []string
	rec   fabriclayout.Mutations
}

// applyTo puts the snapshot's tag, paths and mutation record on res, the record ahead of the removal's own.
func (s snapshotOutcome) applyTo(res fabriclayout.RemoveResult) fabriclayout.RemoveResult {
	if s.tag == "" && s.rec.Len() == 0 {
		return res
	}
	res.SnapshotTag = s.tag
	res.SnapshotPaths = s.paths
	res.Mutations = fabriclayout.MutationsOf(append(s.rec.Entries(), res.Mutations.Entries()...))
	return res
}

// takeSnapshot keeps the pair's uncommitted paths under a local snapshot tag, then runs req.AfterSnapshot.
// Whatever the snapshot recorded is returned with an error too, so the caller reports it.
func (t *Teardown) takeSnapshot(req Request) (snapshotOutcome, error) {
	rec := fabricengine.NewMutations(t.prime.HubPath)
	tag, paths, err := t.snapshot(rec, req.Slug)
	out := snapshotOutcome{tag: tag, paths: paths, rec: rec.Snapshot()}
	if err != nil {
		return out, err
	}
	if tag != "" {
		logger.Info("pairteardown: uncommitted paths kept before the local removal", "slug", req.Slug, "tag", tag, "paths", paths)
	}
	if req.AfterSnapshot != nil {
		if err := req.AfterSnapshot(); err != nil {
			return out, err
		}
	}
	return out, nil
}

// Run ends the session, then removes the pair; a failed session end skips the removal.
// After a successful removal it deletes the slug's batten run record when the run was cancelled.
// A failed deletion sets Result.Warning naming the cleanup that finishes it, since the pair is already gone.
// After a successful removal without LeaveClaim, it otherwise sets Result.Warning.
// That warning comes from the batten run record that the removal left standing.
// While a landing the pair carries or holds is still owed, it refuses with ErrLandingStands before anything is ended.
func (t *Teardown) Run(ctx context.Context, req Request) (Result, error) {
	if err := t.refuseWhileLandingStands(req.Slug, req.rerunCommand()); err != nil {
		return Result{}, err
	}
	session, err := t.EndSession(ctx, req)
	if err != nil {
		return Result{Session: session}, err
	}
	removal, err := t.RemovePair(req)
	result := Result{Session: session, Removal: removal}
	if err != nil {
		return result, err
	}
	if t.removeCancelledRecord != nil {
		if _, err := t.removeCancelledRecord(req.Slug); err != nil {
			result.Warning = fmt.Sprintf("the pair of %s is removed but its cancelled run record is not: %v; way forward: run \"lym batten cleanup --apply\", which removes it", req.Slug, err)
			return result, nil
		}
	}
	if !req.LeaveClaim {
		if followUp := followUpOver(req.Slug, t.battenRecord); followUp != "" {
			result.Warning = fmt.Sprintf("the batten run of %s still stands; %s", req.Slug, followUp)
		}
	}
	return result, nil
}

// waitQuiet probes until the driver is quiet or the bound is spent.
// It reports whether a busy driver was left to the caller's policy.
func (t *Teardown) waitQuiet(ctx context.Context, req Request) (driverWasLive bool, err error) {
	attempts := int(req.QuietWait / t.interval)
	for i := 0; ; i++ {
		st, err := t.quiet(req.Slug)
		if err != nil {
			return false, err
		}
		if st.quiet {
			return false, nil
		}
		if i >= attempts {
			if req.RefuseWhenBusy {
				return false, t.busyError(req.Slug, st)
			}
			logger.Warn("pairteardown: ending a driver that is not quiet", "slug", req.Slug, "driver", st.driver)
			return true, nil
		}
		if err := t.sleep(ctx, t.interval); err != nil {
			return false, err
		}
	}
}

// busyError builds the ErrDriverBusy refusal naming the blocker and the way forward.
func (t *Teardown) busyError(slug string, st quietState) error {
	blocker := "the run lock is held"
	switch {
	case st.driver != "":
		blocker = fmt.Sprintf("driver strand %q is live", st.driver)
	case st.loop:
		blocker = "the loop is live"
	case st.goDriver:
		blocker = "the Go driver is live"
	}
	anchor, err := t.taskAnchor(slug)
	if err != nil {
		return fmt.Errorf("locate the anchor of pair %q: %w", slug, err)
	}
	attach := fmt.Sprintf("lym reed attach, run from %s", anchor)
	wayForward := fmt.Sprintf("retry once the driver has written its report, or pause the run with `lym tender pause %s` and run the removal again, which the pause lets through", slug)
	if st.loop {
		wayForward = fmt.Sprintf("pause the run with `lym shed pause %s --after <current_producer>`, or retry once the loop stops; %s", slug, wayForward)
	}
	return fmt.Errorf("%w: %s in pair %q%s; attach with %s; %s", ErrDriverBusy, blocker, slug, t.ownedProcessesText(slug), attach, wayForward)
}

// ownedProcessesText renders the slug's live owned processes as a clause for a refusal.
// When the read fails, it renders the error in their place; when there are none, it is empty.
func (t *Teardown) ownedProcessesText(slug string) string {
	records, err := t.ownedProcesses(slug)
	if err != nil {
		return fmt.Sprintf(" (owned processes unreadable: %v)", err)
	}
	if len(records) == 0 {
		return ""
	}
	names := make([]string, len(records))
	for i, record := range records {
		names[i] = fmt.Sprintf("%d (%s)", record.PID, record.Role)
	}
	return fmt.Sprintf(" (live owned processes: %s)", strings.Join(names, ", "))
}

// taskAnchor returns the path of the task's anchor directory inside its worktree.
func (t *Teardown) taskAnchor(slug string) (string, error) {
	pair, err := lymcwd.NamedWorktree(t.prime.HubPath, slug)
	if err != nil {
		return "", err
	}
	return filepath.Join(fabricengine.WorktreePath(t.prime, slug), pair.AnchorRel), nil
}

// topology loads the hub's fabric config fresh and builds a topology over it.
func (t *Teardown) topology() (*fabricengine.Topology, error) {
	cfg, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(t.prime))
	if err != nil {
		return nil, err
	}
	top := fabricengine.NewTopology(cfg)
	top.SetInFlightProbe(t.otherPairSessions)
	return top, nil
}

// otherPairSessions returns the live reed sessions of the hub's pairs other than slug's.
// A hub socket with no tmux server behind it has no sessions.
// The prime's own sessions, the orch among them, are never counted.
func (t *Teardown) otherPairSessions(slug string) ([]string, error) {
	cfg, err := reedengine.LoadConfig(fabricengine.ConfigDirs(t.prime), "reed")
	if err != nil {
		return nil, err
	}
	live, err := reedengine.ListSessions(cfg.Tmux, reedengine.ServerName(t.prime.HubPath))
	if err != nil {
		if reedengine.IsNoServer(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("list the hub's live sessions: %w", err)
	}

	entries, err := fabricengine.List(t.prime.WorktreePath())
	if err != nil {
		return nil, fmt.Errorf("list worktrees: %w", err)
	}
	removed := filepath.Clean(fabricengine.WorktreePath(t.prime, slug))
	var pairSessions []string
	for _, entry := range entries {
		path := filepath.Clean(filepath.FromSlash(entry.Path))
		if entry.Main || path == removed {
			continue
		}
		pairSessions = append(pairSessions, reedengine.SessionName(path))
	}
	return sessionsOfOtherPairs(live, pairSessions), nil
}

// sessionsOfOtherPairs returns the sessions of live that are named in pairSessions, in live's order.
func sessionsOfOtherPairs(live, pairSessions []string) []string {
	var others []string
	for _, session := range live {
		if slices.Contains(pairSessions, session) {
			others = append(others, session)
		}
	}
	return others
}

// endOwnedProcesses ends the pair's registered processes through the hub's owner record.
// The calling process and its ancestors are spared.
// So batten's own teardown, run inside a registered batten, never ends itself.
// Processes of the roles in spare are spared too.
// A teardown child holds the slug's teardown lock to run the remote steps of an earlier teardown.
// It is always spared; only an operator's deliberate end of it stops those steps.
// The orch's provider process registers under the beam's slug and is always spared too:
// only a beam another machine now owns ends its orch.
func (t *Teardown) endOwnedProcesses(slug string, spare ...string) ([]runproc.Ended, error) {
	return runproc.EndSparing(fabriclayout.RunProcDir(t.prime.HubPath), slug, os.Getpid(), append(spare, runproc.RoleTeardown, runproc.RoleOrch)...)
}

// driverLockHeldIn reports whether the Go-driver lock of the slug's task worktree is held.
func (t *Teardown) driverLockHeldIn(slug string) (bool, error) {
	task, err := t.taskLocation(slug)
	if err != nil {
		return false, err
	}
	free, err := runLockFree(shedrun.DriverLock(task, shedrun.SelfRunID))
	return !free, err
}

// registeredBattenAlive reports whether the slug's run has a live lifecycle owner.
// The owner is a live record of the slug carrying the batten role;
// otherwise, batten's status reads running with no cancel under way,
// and a live dobby record stands under the run's parent.
// That second case covers the gap between two passes dobby drives.
func (t *Teardown) registeredBattenAlive(slug string) (bool, error) {
	records, err := t.ownedProcesses(slug)
	if err != nil {
		return false, err
	}
	if hasRole(records, runproc.RoleBatten) {
		return true, nil
	}
	_, state, err := t.battenRun(slug)
	if err != nil || state != string(shedengine.StateRunning) || t.cancelling(slug) {
		return false, err
	}
	parent, err := t.parentOf(slug)
	if err != nil {
		return false, err
	}
	if parent == "" {
		parent = runproc.HubOwner
	}
	dobbies, err := t.ownedProcesses(parent)
	if err != nil {
		return false, err
	}
	return hasRole(dobbies, runproc.RoleDobby), nil
}

// cancelUnderWay reports whether a batten cancel of slug is under way or was interrupted.
// That holds while batten's record carries a cancel intent with no finish.
// It also holds while another process holds the cancel's lock.
// A record that does not read or decode counts as a cancel under way, so a torn write never hides one.
// An absent lock file reads free.
func cancelUnderWay(prime *lymcwd.Location, slug string) bool {
	record, found, err := ReadBattenRecord(prime, slug)
	if err != nil || (found && record.Cancel != nil && record.Cancel.Finish == nil) {
		return true
	}
	lockPath := shedrun.CancelMarkerLock(prime, slug)
	if !fileExists(lockPath) {
		return false
	}
	shared, free, err := lock.TryAcquireReadLock(lockPath)
	if err != nil {
		return true
	}
	if free {
		if err := shared.Release(); err != nil {
			logger.Warn("pairteardown: could not release the shared probe of the cancel's lock", "slug", slug, "cause", err)
		}
	}
	return !free
}

// hasRole reports whether any record carries the role.
func hasRole(records []runproc.Record, role string) bool {
	for _, record := range records {
		if record.Role == role {
			return true
		}
	}
	return false
}

// driverRecordPID returns the pid of a live record of the slug with the driver role.
func (t *Teardown) driverRecordPID(slug string) (int, bool) {
	records, err := runproc.List(fabriclayout.RunProcDir(t.prime.HubPath), slug)
	if err != nil {
		return 0, false
	}
	for _, record := range records {
		if record.Role == runproc.RoleDriver {
			return record.PID, true
		}
	}
	return 0, false
}

// taskWorktreeGone reports whether the task worktree path is not a registered linked worktree of the prime's repo.
func (t *Teardown) taskWorktreeGone(slug string) (bool, error) {
	entries, err := fabricengine.List(t.prime.WorktreePath())
	if err != nil {
		return false, fmt.Errorf("list worktrees: %w", err)
	}
	target := filepath.Clean(fabricengine.WorktreePath(t.prime, slug))
	for _, entry := range entries {
		if !entry.Main && filepath.Clean(filepath.FromSlash(entry.Path)) == target {
			return false, nil
		}
	}
	return true, nil
}

// TaskWorktreeGone reports whether the slug's task worktree path is not a registered linked worktree of the prime's repo.
// It lets a caller tell a pair already removed by hand from a present one.
func (t *Teardown) TaskWorktreeGone(slug string) (bool, error) {
	return t.gone(slug)
}

// taskLocation resolves the present task worktree's own location.
func (t *Teardown) taskLocation(slug string) (*lymcwd.Location, error) {
	return lymcwd.ResolveWorktree(fabricengine.WorktreePath(t.prime, slug))
}

// reedEngine builds the reed engine for the present task worktree.
func (t *Teardown) reedEngine(task *lymcwd.Location) (*reedengine.Engine, error) {
	cfg, err := reedengine.LoadConfig(fabricengine.ConfigDirs(task), "reed")
	if err != nil {
		return nil, err
	}
	geom, err := hubgeom.ReedGeometry(task)
	if err != nil {
		return nil, err
	}
	return reedengine.New(cfg, geom, shuttleengines.EnvScrub()), nil
}

// probeQuiet answers whether the present task worktree's driver is quiet:
// the run lock, the loop lock and the Go-driver lock are free,
// and the driver strand is absent, dead, retiring or parked.
func (t *Teardown) probeQuiet(slug string) (quietState, error) {
	task, err := t.taskLocation(slug)
	if err != nil {
		return quietState{}, err
	}

	lockFree, err := runLockFree(shedrun.RunLock(task, shedrun.SelfRunID))
	if err != nil {
		return quietState{}, err
	}
	loopFree, err := runLockFree(shedrun.LoopLock(task, shedrun.SelfRunID))
	if err != nil {
		return quietState{}, err
	}

	driverLockFree, err := runLockFree(shedrun.DriverLock(task, shedrun.SelfRunID))
	if err != nil {
		return quietState{}, err
	}

	var driver string
	if !fileExists(shedrun.ParkMarker(task, shedrun.SelfRunID)) {
		eng, err := t.reedEngine(task)
		if err != nil {
			return quietState{}, err
		}
		status, err := eng.Status()
		if err != nil && !errors.Is(err, reedengine.ErrNoSession) {
			return quietState{}, err
		}
		for _, s := range status.Strands {
			if loomengine.IsDriverStrand(s.Name) && s.Live && !s.Retiring {
				driver = s.Name
				break
			}
		}
	}
	return quietState{quiet: lockFree && loopFree && driverLockFree && driver == "", driver: driver, loop: !loopFree, goDriver: !driverLockFree}, nil
}

// killPairCapture terminates the pair's drift capture job and reports whether one existed.
// The job name is computed from the pair's worktree path, so it needs no present worktree.
// On Linux it reports false and ends nothing.
func (t *Teardown) killPairCapture(slug string) (bool, error) {
	name := driftengine.CaptureJobName(fabricengine.WorktreePath(t.prime, slug))
	ended, err := proc.TerminateNamedJob(name)
	if err != nil {
		return false, err
	}
	if ended {
		logger.Info("pairteardown: drift capture job terminated", "slug", slug, "job", name)
	}
	return ended, nil
}

// killPairLoop kills the present task worktree's loop and its in-flight step tree.
func (t *Teardown) killPairLoop(slug string) (bool, error) {
	task, err := t.taskLocation(slug)
	if err != nil {
		return false, err
	}
	return killLoop(shedrun.LoopPIDFile(task, shedrun.SelfRunID), shedrun.LoopLock(task, shedrun.SelfRunID), shedrun.LoopJobName(task, shedrun.SelfRunID))
}

// holdPairLoopLock takes the present task worktree's loop lock after kill,
// and it leaves the teardown's mark in its loop pid file.
// The steps directory is created first, since the lock file lives in it.
func (t *Teardown) holdPairLoopLock(ctx context.Context, slug string, kill func() (bool, error)) (func(sessionEnded bool) error, error) {
	task, err := t.taskLocation(slug)
	if err != nil {
		return nil, err
	}
	lockPath := shedrun.LoopLock(task, shedrun.SelfRunID)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return nil, err
	}
	return holdLoopLock(ctx, kill, shedrun.LoopPIDFile(task, shedrun.SelfRunID), lockPath, int(runLockWait/quietPollInterval), t.sleep)
}

// awaitPairRunLock waits for the present task worktree's run lock to be released.
func (t *Teardown) awaitPairRunLock(ctx context.Context, slug string) error {
	task, err := t.taskLocation(slug)
	if err != nil {
		return err
	}
	return awaitRunLockNamingHolder(ctx, shedrun.RunLock(task, shedrun.SelfRunID), shedrun.StepsDir(task, shedrun.SelfRunID), slug, int(runLockWait/quietPollInterval), t.sleep)
}

// endReedSession ends the pair's session:
// Engine.Down while the task worktree is present, EndSessionByName once it is gone.
func (t *Teardown) endReedSession(slug string, gone bool) (bool, string, error) {
	if !gone {
		task, err := t.taskLocation(slug)
		if err != nil {
			return false, "", err
		}
		eng, err := t.reedEngine(task)
		if err != nil {
			return false, "", err
		}
		res, err := eng.Down()
		if err != nil {
			return false, "", err
		}
		return true, res.AbandonedSession, nil
	}

	cfg, err := reedengine.LoadConfig(fabricengine.ConfigDirs(t.prime), "reed")
	if err != nil {
		return false, "", err
	}
	ended, err := reedengine.EndSessionByName(
		cfg.Tmux, cfg.Shell,
		reedengine.ServerName(t.prime.HubPath),
		reedengine.SessionName(fabricengine.WorktreePath(t.prime, slug)),
	)
	return ended, "", err
}

// runLockFree probes the run lock without blocking and releases it at once.
// An absent scratch directory means no run ever took the lock.
func runLockFree(lockPath string) (bool, error) {
	if _, err := os.Stat(filepath.Dir(lockPath)); errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	held, ok, err := lock.TryAcquireWriteLock(lockPath)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	return true, held.Release()
}

// fileExists reports whether path names an existing file or directory.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// sleepCtx waits d or until ctx is done.
func sleepCtx(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
