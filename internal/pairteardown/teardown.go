// teardown.go ends a pair's work and session and removes the pair.
// It holds the request and result of that teardown.

package pairteardown

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pacedwait"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// RemoveQuietWait is the quiet-wait bound for `lym fabric remove`.
// The wait never kills a working driver on the operator path.
// It is bounded because an unbounded wait would hang the hub's land step.
const RemoveQuietWait = 2 * time.Minute

// quietPollInterval is the pause between two quiet probes.
const quietPollInterval = 2 * time.Second

// ErrDriverBusy is the sentinel error for a teardown that refused a still-busy driver when its quiet wait ran out.
var ErrDriverBusy = errors.New("pair driver is busy")

// Request names the pair to end and the caller's policy on a busy driver.
type Request struct {
	// Slug names the pair.
	Slug string
	// Force and Remote apply to the refusal check and to the removal.
	Force  bool
	Remote bool
	// QuietWait bounds the wait for the driver to go quiet; zero probes once.
	QuietWait time.Duration
	// RefuseWhenBusy makes a spent quiet wait refuse the teardown with a busy error instead of ending the driver.
	RefuseWhenBusy bool
	// QuietAtQuestion reads a pair whose agents are idle at a question as quiet, so its quiet wait is not run.
	// Set it only for a removal the operator asks for, since it ends a run that waits for an answer.
	QuietAtQuestion bool
	// Landed marks the pair's board entry done after the removal.
	// Set it for a pair whose work landed, or for a review pair whose subject is gone.
	Landed bool
	// DropRunRecord deletes the pair's batten run record after the removal whatever state it reads;
	// a request without it deletes only a cancelled record.
	// Set it for a run whose record no step will settle once its pair is gone, such as a halted review's.
	DropRunRecord bool
	// Local removes the pair with no origin step and no board write.
	// A busy teardown or records write lock surfaces as fabricengine.ErrPairBusy.
	Local bool
	// Snapshot keeps the uncommitted paths of the task and records under a local tag before the removal, in both modes.
	Snapshot bool
	// DiscardSubmoduleWork, with Force, removes the pair also while a submodule holds work found nowhere else.
	// Without it such a pair is refused with ErrSubmoduleWork, since no archive or snapshot covers the work.
	// Set it only for a removal the operator asks for.
	DiscardSubmoduleWork bool
	// LeaveClaim, in origin mode, leaves the pair's board claim to the caller; the removal reads no landed answer.
	LeaveClaim bool
	// DiscardTaskBranch, with Remote outside local mode, discards the slug's task branch.
	// The discard archives and deletes it, locally and on origin, whether or not its work landed.
	// No caller waits on the discard.
	DiscardTaskBranch bool
	// ClearStray deletes a non-worktree directory at the task worktree's path, such as build output, once the pair is gone.
	// Set it only for the caller's own pair or on operator request; a failed delete wraps fabricengine.ErrStrayPathKept.
	ClearStray bool
	// AfterSnapshot runs after the snapshot and before the removal; an error stops the removal and keeps the snapshot tag.
	AfterSnapshot func() error
	// Verdict is the caller's origin reconcile verdict for the slug, empty when it ran none.
	// An ended or owned_elsewhere verdict skips the driver checks.
	// An owned_elsewhere verdict also leaves the run's pull request open.
	Verdict fabriclayout.EntryState
	// Rerun is the caller's command that retries the removal.
	// A held teardown lock's refusal and the pending-teardown record name it; empty names `lym fabric remove <slug>`.
	Rerun string
}

// rerunCommand returns the command that retries the removal r asks for.
func (r Request) rerunCommand() string {
	if r.Rerun != "" {
		return r.Rerun
	}
	return "lym fabric remove " + r.Slug
}

// SessionResult reports the outcome of ending a pair's session.
type SessionResult struct {
	// Ended is true when the session end ran.
	Ended bool
	// AbandonedSession names a foreign session the session end reported and did not kill;
	// empty in every ordinary teardown.
	AbandonedSession string
	// DriverWasLive is true when the bound was spent with the driver still busy and the caller's policy ended it anyway.
	DriverWasLive bool
	// EndedProcesses lists the pair's registered processes and their descendants that the end signalled and found gone.
	EndedProcesses []runproc.Ended
	// Survivors lists the processes still alive after that end, reported only when the caller does not refuse a busy driver.
	Survivors []runproc.Ended
}

// Result reports the outcome of a teardown: both phases, with the removal's result whole.
type Result struct {
	Session SessionResult
	Removal fabriclayout.RemoveResult
	// Warning names the step owed to settle the batten run record the removal left, unless the caller settles it.
	Warning string
}

// quietState is one quiet probe's answer.
type quietState struct {
	quiet bool
	// loop is true when the pair's loop lock is held, so a detached step loop is live or starting.
	loop bool
	// goDriver is true when the Go driver's lock is held, so a detached Go driver is live between its steps.
	goDriver bool
}

// Teardown runs the pair-teardown sequence.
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
	// submoduleRefusal returns an error wrapping ErrSubmoduleWork while the pair's submodules hold work found nowhere else.
	submoduleRefusal func(slug string) error
	// endOwned ends the pair's processes.
	// It spares the caller, its ancestors, teardown children and the orch.
	endOwned func(slug string) ([]runproc.Ended, error)
	// suspendOwned ends the pair's processes like endOwned, sparing the roles named in spare too,
	// and marks the end as one the run's next driver resumes.
	suspendOwned func(slug string, spare ...string) ([]runproc.Ended, error)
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
	// atQuestion reports whether the present task worktree's agents are idle at a question.
	atQuestion func(slug string) bool
	// awaitOrPass waits for the pair's run lock before the owned processes are ended.
	// A holder the end reaches passes at once; retry names the step the operator runs again, which a refusal names.
	// quietAtQuestion lets a holder pass whose agent is idle at a question.
	awaitOrPass func(ctx context.Context, slug string, paused, hubEntry, quietAtQuestion bool, retry string) error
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
	// scratchDirs returns the temporary directories of the pair's ended agent sessions; nil finds none.
	scratchDirs func(slug string) []string
	sleep       func(ctx context.Context, d time.Duration) error

	// reviewing reports whether the pair stands over another author's branch; nil reads no such pair.
	reviewing func(slug string) (bool, error)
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
	// removeRecord deletes the slug's batten run record when its state is cancelled, or in any state when anyState is set.
	// It reports whether it did.
	// Nil removes nothing.
	removeRecord func(slug string, anyState bool) (removed bool, err error)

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
	// stopStrands stops the present task worktree's live strands and returns their names.
	stopStrands func(slug string) ([]string, error)
	// writeLockWait bounds the wait for each records write lock in the cancel phase.
	writeLockWait time.Duration
}

// New returns a production Teardown for the hub at the given prime location.
func New(prime *lymcwd.Location) (*Teardown, error) {
	if prime == nil {
		return nil, errors.New("pairteardown: New needs the hub's prime location")
	}
	t := &Teardown{prime: prime, interval: quietPollInterval, goos: runtime.GOOS, sleep: pacedwait.Sleep, writeLockWait: runLockWait, lymBinary: selfexec.LymBinary}
	t.holdWriteLocks = t.holdRecordsWriteLocks
	t.stopStrands = t.stopPairStrands
	t.gone = t.taskWorktreeGone
	t.quiet = t.probeQuiet
	t.endOwned = t.endOwnedProcesses
	t.suspendOwned = t.suspendOwnedProcesses
	t.driverLockHeld = t.driverLockHeldIn
	t.battenAlive = t.registeredBattenAlive
	t.parentOf = func(slug string) (string, error) { return hubgeom.ParentOf(prime, slug) }
	t.cancelling = func(slug string) bool { return cancelUnderWay(prime, slug) }
	t.removeRecord = t.removeRunRecord
	t.driverPID = t.driverRecordPID
	t.paused = t.pausedIn
	t.atQuestion = t.agentsAtQuestion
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
	t.submoduleRefusal = func(slug string) error { return refuseOverSubmoduleWork(prime, slug) }
	t.endSession = t.endReedSession
	t.archive = t.archivePairLogs
	t.clearSandbox = t.clearWorktreeSandbox
	t.closePR = t.closePairPullRequest
	t.dropRunMail = t.dropPairRunMail
	t.scratchDirs = t.endedScratchDirs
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
	t.reviewing = func(slug string) (bool, error) { return IsReview(prime, slug) }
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

// EndSession ends a pair's work and session ahead of its removal:
// its registered processes, its loop and step tree, and its session.
// It first waits for the driver to go quiet and checks for removal refusals.
// A pair with nothing left to do skips the quiet wait.
// So does a pair that is paused, ended, owned by another machine, or done locally while batten is not running.
// With Request.QuietAtQuestion, so does one whose agents are idle at a question.
// With the task worktree present, it waits for the run lock first instead,
// and a holder that a pause or a network-gate wait leaves is passed on to the owned-process end.
// With Request.QuietAtQuestion, so is one that an agent's question leaves.
// A refusal or a busy driver leaves the session and its strands untouched,
// and a refusal ends no registered process.
// The registered processes are ended for a present or a gone task worktree.
// The pair's drift capture job, which only Windows holds, is ended too.
// With Request.RefuseWhenBusy, surviving processes and a driver lock still held refuse the teardown with ErrDriverBusy;
// otherwise survivors land in the result and a held lock sets DriverWasLive.
// No step starts once the session end begins,
// and the teardown's mark stays in the loop's pid file after the session has ended.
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
			if err := t.awaitOrPass(ctx, req.Slug, covered, hubEntry, req.QuietAtQuestion, "the removal"); err != nil {
				return res, err
			}
		} else {
			res.DriverWasLive, err = t.waitQuiet(ctx, req)
			if err != nil {
				return res, err
			}
		}
	}

	removal, err := t.removalOf(req)
	if err != nil {
		return res, err
	}
	if err := t.refusal(removal.Slug, removal.Force, removal.Remote); err != nil {
		return res, err
	}
	if err := t.refuseLosingSubmoduleWork(removal); err != nil {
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

// endOwnedBeforeSession ends the pair's registered processes, which should release the driver lock.
// With the task worktree present, a driver lock still held afterwards means a process the owner record could not reach,
// such as one an older binary started.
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

// RemovePair closes the run's open pull request, archives the pair's logs, and removes the pair.
// It then settles the pair's board claim.
// With an owned_elsewhere req.Verdict the pull request stays open, since the run goes on at its owner machine.
// Call it only after EndSession succeeded for the same request.
// A failure to close the pull request or to archive the logs never stops the teardown.
// A hardener sandbox root in the worktree is cleared before the removal,
// so no process or server of a sandbox hub outlives the worktree it ran in.
// A failed clear keeps the worktree.
//
// The pair's work counts as landed when req.Landed is set or the task worktree's status file says so;
// a task worktree already gone is not landed,
// and its claim falls to the batten-state rule.
// A failed read of that answer leaves the board alone.
// A failed removal leaves the board untouched,
// and a failed settle is only logged.
//
// With req.Local the removal has no origin step and the board is never read or written.
// With req.Snapshot, local or not, the pair's uncommitted paths are first kept under a local snapshot tag.
// Then req.AfterSnapshot runs, and the pair is removed.
// A refused snapshot or a failed req.AfterSnapshot removes nothing,
// and a refused snapshot never runs req.AfterSnapshot.
// The returned result carries the snapshot's tag, paths and mutation record on every return after the snapshot step.
//
// A removal with force refuses with ErrSubmoduleWork while a submodule holds work found nowhere else.
// With req.DiscardSubmoduleWork it removes the pair and that work.
// The refusal comes before the snapshot.
// A review pair with req.Landed is removed with force, whatever req.Force says.
//
// With req.LeaveClaim and no req.Local, the landed answer is not read and the board claim is not settled.
// The caller does that itself.
//
// With req.ClearStray, a non-worktree directory at the task worktree's path is deleted before the claim is settled.
// It follows a removal that left the pair gone, succeeded, found nothing of the pair, or kept a refilled directory.
// A delete that clears a kept directory reports the removal as succeeded.
//
// A successful removal drops the hub's unread creel mail tagged with the pair's run,
// so no notice about the gone run reaches an orch as live; a failed drop never fails the teardown.
//
// A review pair is removed with no origin step whatever req asks, and its board claim is settled as req says.
//
// While a landing the pair carries or holds is still owed, it refuses with ErrLandingStands before anything is touched.
// A successful removal also removes the pair's push ledger entry and its Claude account row;
// a failed drop of the row is only logged.
// It removes the temporary directories of the pair's ended agent sessions and the folders of its tents too,
// and a failure of that is only logged.
func (t *Teardown) RemovePair(req Request) (fabriclayout.RemoveResult, error) {
	if err := t.refuseWhileLandingStands(req.Slug, req.rerunCommand()); err != nil {
		return fabriclayout.RemoveResult{}, err
	}
	removal, err := t.removalOf(req)
	if err != nil {
		return fabriclayout.RemoveResult{}, err
	}
	if err := t.refuseLosingSubmoduleWork(removal); err != nil {
		return fabriclayout.RemoveResult{}, err
	}

	var snap snapshotOutcome
	if removal.Snapshot {
		var err error
		snap, err = t.takeSnapshot(req)
		if err != nil {
			return snap.applyTo(fabriclayout.RemoveResult{}), err
		}
	}

	if req.Verdict != fabriclayout.EntryOwnedElsewhere {
		t.closePR(req.Slug)
	}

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
		dir := fabricengine.WorktreePath(t.prime, req.Slug)
		if pair, anchorErr := lymcwd.NamedWorktree(t.prime.HubPath, req.Slug); anchorErr == nil {
			dir = pair.AnchorPath()
		}
		return snap.applyTo(fabriclayout.RemoveResult{}), fmt.Errorf(
			"clear the sandbox root of pair %q: %w; way forward: run `lym harden sandbox clear` in %s, then run the removal again: `lym fabric remove %s`, or `lym loom resume` for a batten run's Worktree-Teardown",
			req.Slug, err, dir, req.Slug)
	}
	var scratchDirs []string
	if t.scratchDirs != nil {
		scratchDirs = t.scratchDirs(req.Slug)
	}
	res, err := t.remove(removal)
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
	removeScratchDirs(req.Slug, scratchDirs)
	t.dropTentFiles(req.Slug)
	if landedKnown {
		t.settleBoardClaim(req.Slug, landed)
	}
	return res, nil
}

// dropAccountRow removes the removed pair slug's Claude account row from the hub's machine-local account file.
// A failed drop is only logged and never fails the teardown,
// since a new worktree of the slug resolves its row afresh.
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
// With req.DropRunRecord it deletes the record whatever its state.
// A failed deletion sets Result.Warning naming the cleanup that finishes it, since the pair is already gone.
// Otherwise, after a successful removal without LeaveClaim,
// Result.Warning reports a batten run record that the removal left standing.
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
	if t.removeRecord != nil {
		if _, err := t.removeRecord(req.Slug, req.DropRunRecord); err != nil {
			wayForward := `run "lym batten cleanup --apply", which removes it`
			if req.DropRunRecord {
				wayForward = "delete the run's record directory of " + req.Slug + " under the prime's batten runs and commit that deletion"
			}
			result.Warning = fmt.Sprintf("the pair of %s is removed but its run record is not: %v; way forward: %s", req.Slug, err, wayForward)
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

// waitQuiet waits until the driver is quiet or the bound is spent.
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
			logger.Warn("pairteardown: ending a driver that is not quiet", "slug", req.Slug)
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
		wayForward = fmt.Sprintf("pause the run with `lym loom pause %s --after <current_producer>`, or retry once the loop stops; %s", slug, wayForward)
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

// topology returns a topology over the hub's fabric config, loaded fresh.
func (t *Teardown) topology() (*fabricengine.Topology, error) {
	cfg, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(t.prime))
	if err != nil {
		return nil, err
	}
	top := fabricengine.NewTopology(cfg)
	top.SetInFlightProbe(t.otherPairSessions)
	return top, nil
}

// endOwnedProcesses ends the pair's registered processes.
// The calling process and its ancestors are spared,
// so a teardown run inside one of those processes never ends itself.
// A teardown child holds the slug's teardown lock to run the remote steps of an earlier teardown.
// It is always spared; only an operator's deliberate end of it stops those steps.
// The orch's provider process registers under the beam's slug and is always spared too.
func (t *Teardown) endOwnedProcesses(slug string) ([]runproc.Ended, error) {
	return runproc.EndSparing(fabriclayout.RunProcDir(t.prime.HubPath), slug, os.Getpid(), runproc.RoleTeardown, runproc.RoleOrch)
}

// suspendOwnedProcesses ends the pair's registered processes for the run's next driver to resume.
// The calling process, its ancestors, teardown children, the orch and the roles in spare are spared.
func (t *Teardown) suspendOwnedProcesses(slug string, spare ...string) ([]runproc.Ended, error) {
	return runproc.SuspendSparing(fabriclayout.RunProcDir(t.prime.HubPath), slug, os.Getpid(), append(spare, runproc.RoleTeardown, runproc.RoleOrch)...)
}

// driverLockHeldIn reports whether the Go-driver lock of the slug's task worktree is held.
func (t *Teardown) driverLockHeldIn(slug string) (bool, error) {
	task, err := t.taskLocation(slug)
	if err != nil {
		return false, err
	}
	return lock.Held(shedrun.DriverLock(task, shedrun.SelfRunID))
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
	return lymcwd.ResolveForCleanup(fabricengine.WorktreePath(t.prime, slug))
}

// probeQuiet answers whether the present task worktree's driver is quiet:
// the run lock, the loop lock and the Go-driver lock are free.
func (t *Teardown) probeQuiet(slug string) (quietState, error) {
	task, err := t.taskLocation(slug)
	if err != nil {
		return quietState{}, err
	}

	runLockHeld, err := lock.Held(shedrun.RunLock(task, shedrun.SelfRunID))
	if err != nil {
		return quietState{}, err
	}
	loopLockHeld, err := lock.Held(shedrun.LoopLock(task, shedrun.SelfRunID))
	if err != nil {
		return quietState{}, err
	}

	driverLockHeld, err := lock.Held(shedrun.DriverLock(task, shedrun.SelfRunID))
	if err != nil {
		return quietState{}, err
	}

	return quietState{quiet: !runLockHeld && !loopLockHeld && !driverLockHeld, loop: loopLockHeld, goDriver: driverLockHeld}, nil
}

// killPairCapture terminates the pair's drift capture job and reports whether one existed.
// It needs no present task worktree.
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

// fileExists reports whether path names an existing file or directory.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
