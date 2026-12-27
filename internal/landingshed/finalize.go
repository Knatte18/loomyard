// finalize.go implements the Finalize producer, which merges the parent branch into the task worktree,
// gates the merged tree and, under the parent lock, lands the task branch on the parent.
// This producer's merge critical section is the parent-side merge.
//
// A merged pull request does not make this producer redundant:
// the remote service sees only one of the two sides, so the other side's branch was never in the pull request at all.
// After a remote-side merge, the visible side reports already-up-to-date while the other side merges.
//
// A landing that goes through a pull request merges it on GitHub under the parent lock, before the parent-side merge.

package landingshed

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/landingwait"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/mergeresolve"
	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedtransient"
	"github.com/Knatte18/loomyard/internal/summaryparser"
)

// finalizeName is the producer name Finalize's log lines and error text carry.
const finalizeName = "Finalize"

// parentMerger is the narrow seam that holds the opened parent pair's handle, so that a fake can stand in for it.
// Production opens the pair only through `deps.OpenParentFabric`.
type parentMerger interface {
	// Merge merges source into the parent pair's own worktree.
	Merge(source string, opts fabriclayout.MergeOptions) (fabriclayout.MergeResult, error)
	// HeadSHA reads the parent pair's own current head commit.
	HeadSHA() (string, error)
	// MidMerge reads the merge the parent pair has parked, if any.
	MidMerge() (fabriclayout.MidMergeState, error)
	// FastForwardPair moves the parent pair to its upstream as a fast-forward only.
	FastForwardPair(opts fabricengine.SyncOptions) (fabriclayout.FastForwardResult, error)
	// CodeDirtyPaths reads the parent pair's code checkout and its tracked uncommitted paths.
	CodeDirtyPaths() (checkout string, paths []string, err error)
	// MoveCodeTo fast-forwards the parent pair's code branch from base to tip, and reports whether it did.
	MoveCodeTo(base, tip string) (bool, error)
}

var _ parentMerger = (*fabricengine.Fabric)(nil)

// Finalize is the producer that merges the parent branch into the task worktree and gates it.
// It then lands the task branch on the parent pair's own worktree under the parent lock.
type Finalize struct {
	deps     Deps
	resolver resolver
	// parentOpener adapts deps.OpenParentFabric's concrete *fabricengine.Fabric return type onto the parentMerger seam.
	// It is called only during a Call, never at construction:
	// The pair constructor it wraps stat-checks a layout the run's own preflight may not yet have confirmed is wired.
	parentOpener func() (parentMerger, error)
	// gate is the post-merge verify gate the merged tree passes through.
	// A zero value carries no command, so no gate runs.
	gate verifyGate
	// premerge clears the merge-in a previous attempt left parked.
	// A zero value runs no probe.
	premerge preMerge
	// guard holds the parent lock and tests whether the parent moved.
	// A zero value takes no lock and reads no tips.
	guard parentGuard
	// lockFreed reports that the current pass ended with no parent lock held and nothing landed,
	// so the passes run again.
	lockFreed bool
	// stand is what the run knows of its wait behind queued runs.
	stand standState
	// movedMerges counts the merges of a moved parent made for a failing gate since a gate passed or a fixer started.
	movedMerges int
	// lockHeld reports that this process holds the parent lock in a lock store, so there is a lock to free.
	lockHeld                 bool
	landingMergedPullRequest bool
	// mergedForConflict reports that the current call already freed the lock to merge for its conflict outcome.
	mergedForConflict bool
	// parentHeadMerged is the parent pair's head read right before the parent branch was last merged into the task worktree.
	// It is the base of the landed diff.
	// It is empty when this process read none, as in a Finalize resumed past the merge.
	parentHeadMerged string
	// mergedUpToDate reports that the latest merge-in of this process found the task already holding the parent's tip.
	mergedUpToDate bool
	// mergeInBase is the task's merge base with the parent branch read right before the latest merge-in of this process:
	// the parent tip last merged into the task, or the fork point when no merge came before.
	// It is empty when no merge base was read.
	mergeInBase string
	// flaky holds each gate failure of this process that passed when run once more on the same head.
	flaky []flakyPass
	// configBeforeMerge is the read of the task's config changes made before the current call's first merge of the parent.
	// It is nil until that read.
	configBeforeMerge *configRead
	// preVerifyState is what the current pass knows of its pre-verify.
	preVerifyState
	// join is what the current locked pass knows of the runs that may join the batch its gate judges.
	join joinState
}

// configRead is what one read of the task's per-worktree config changes answered.
type configRead struct {
	changes fabriclayout.ConfigChanges
	err     error
}

// flakyHeading opens the landing texts' section listing the gate failures a rerun on the same head did not repeat.
const flakyHeading = "## Flaky test failures"

var _ shedengine.ShedProducer = (*Finalize)(nil)

// NewFinalize constructs a Finalize from deps.
// deps must carry a non-nil OpenFabric, OpenParentFabric, Lock.Store, Lock.Owner and ReadParentTips,
// and a non-empty DescriptionPath.
// The worktree that OpenParentFabric opens must already exist, since this producer never creates it.
func NewFinalize(deps Deps) (*Finalize, error) {
	if deps.OpenFabric == nil {
		return nil, fmt.Errorf("landingshed: NewFinalize: Deps.OpenFabric must not be nil")
	}
	if deps.OpenParentFabric == nil {
		return nil, fmt.Errorf("landingshed: NewFinalize: Deps.OpenParentFabric must not be nil")
	}
	if deps.DescriptionPath == "" {
		return nil, fmt.Errorf("landingshed: NewFinalize: Deps.DescriptionPath must not be empty")
	}
	if deps.Lock.Store == nil {
		return nil, fmt.Errorf("landingshed: NewFinalize: Deps.Lock.Store must not be nil")
	}
	if deps.Lock.Owner == nil {
		return nil, fmt.Errorf("landingshed: NewFinalize: Deps.Lock.Owner must not be nil")
	}
	if deps.ReadParentTips == nil {
		return nil, fmt.Errorf("landingshed: NewFinalize: Deps.ReadParentTips must not be nil")
	}

	res, err := newResolver(deps, "NewFinalize", finalizeName, false)
	if err != nil {
		return nil, err
	}
	fz := assembleFinalize(deps, res, newLandingGate(deps))
	fz.premerge = newPreMerge(deps)
	fz.guard = newParentGuard(deps)
	fz.guard.onWaitEnd = fz.recordWait
	fz.parentOpener = func() (parentMerger, error) {
		h, err := deps.OpenParentFabric()
		if err != nil {
			return nil, err
		}
		return h, nil
	}
	return fz, nil
}

// assembleFinalize builds a Finalize over deps, resolver and gate, with the gate's rerun of a test failure enabled,
// so the landing texts list in their flaky section the failures that passed on the rerun.
func assembleFinalize(deps Deps, resolver resolver, gate verifyGate) *Finalize {
	fz := &Finalize{deps: withSharedReads(deps), resolver: resolver, gate: gate}
	fz.gate.onFlakyPass = func(pass flakyPass) { fz.flaky = append(fz.flaky, pass) }
	return fz
}

// landingTexts composes from summary and credit the GitHub merge's title and body and the landing commit's message.
// The body and the message carry the flaky section after summary's body.
// The section lists each gate failure of this process that passed when run once more on the same head.
// The message ends in the trailer that names the run, so the landing is found on the parent branch.
func (fz *Finalize) landingTexts(summary summaryparser.Summary, credit string) (title, body, message string) {
	summary.Body = withSection(summary.Body, fz.flakySection())
	message = fmt.Sprintf("%s\n\n%s: %s", strings.TrimRight(summary.LandingMessage(credit), "\n"), fabriclayout.LandingTrailerKey, fz.deps.Slug)
	return summary.Title, bodyWithCredit(summary.Body, credit), message
}

// flakySection renders the section that lists, each once, the gate failures a rerun on the same head did not repeat.
// It is empty when there were none.
func (fz *Finalize) flakySection() string {
	var failures []string
	for _, pass := range fz.flaky {
		for _, failure := range pass.failures {
			if !slices.Contains(failures, failure) {
				failures = append(failures, failure)
			}
		}
	}
	if len(failures) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(flakyHeading + "\n\nThe landing gate failed on these and passed when run once more on the same head, so no fixer ran for them:\n")
	for _, failure := range failures {
		fmt.Fprintf(&b, "\n- `%s`", failure)
	}
	return b.String()
}

// Call runs one Finalize iteration: it merges the parent branch into the task worktree, gates the merged tree
// and lands the task branch on the parent.
// It returns Done once the run has landed, and otherwise Stuck or an error.
// The conflict session resolves a merge conflict or hands it back for a decision.
// It also removes the ignored files that a merge-in strands in a directory it deleted.
// A failing gate runs the merge fixer in finalize mode.
// Finalize never sends the run back to an earlier row.
// What lands is a tree that passed the gate on top of the parent it lands on.
// A beam whose work the parent's upstream holds lands with no merge-in and no gate, as after a merged pull request.
// Finalize is idempotent over a parent that already contains the task's changes: it records the landing and is Done.
//
// A run whose landing is held first waits, with no lock held, until nothing holds it.
// The parent lock is taken before anything that moves the parent and released on every way out.
// It is not held while the fixer or a fix review runs.
// A release of the lock between its last check and the landing is caught only by the parent push's rejection.
// Only the machine that owns the run and its parent lands it;
// a parent already holding the task's work skips that check, and an unreachable origin then proceeds.
// With a landing queue, queued runs may land together as one batch,
// and a first pass with no standing pre-verify may wait up to landing.batch_wait_min for other runs to land with.
// A Done removes the run's queue entry.
//
// Every local landing leaves one commit on the parent that carries the run's landing trailer.
// The landing commit carries the change description and, after a blank line, the credit block,
// when the config yields one.
// Both the landing commit and the GitHub merge's body list as flaky each failure of the run's own gate
// that passed when run once more on the same head.
//
// GitHub's rules for the parent branch decide whether the run lands locally
// or merges its recorded pull request on GitHub.
// A landing whose beam.pull_request is trail needs no record:
// Finalize opens the pull request itself and squash-merges it with no review.
// A local landing marked as a true merge never squashes,
// so the parent's history keeps the task branch's merge commits.
// A landing that needs GitHub never merges there while the parent branch still owes the push of an earlier landing.
// A landing that merges locally lands on top of the owed one.
//
// Finalize pushes nothing itself.
// It records the landing on the parent branch, whose pusher pushes it and marks the board task done, and returns Done.
// With pushes off it commits the run's records, marks the board task done itself and records no landing.
func (fz *Finalize) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := entryErr(ctx, finalizeName); err != nil {
		return "", shedengine.OutputPointer{}, err
	}

	// Step 1a: the final-summary artifact comes before any commit, any catch-up merge-in, or any parent-side mutation,
	// so a missing or malformed artifact never half-lands the run.
	// The error is never Stuck, and the run never falls back silently to an unset `MergeOptions.Message`.
	// The engines the task ran under and the regression check are read with it for the same reason:
	// the credit block and the check, which follows the body, are part of both landing messages.
	summary, err := summaryparser.Parse(fz.deps.DescriptionPath)
	if err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("landingshed: %s: parse change description: %w", finalizeName, err)
	}
	credit, err := fz.deps.completeSummary(summary)
	if err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("landingshed: %s: %w", finalizeName, err)
	}

	// Step 1a1: a detached task worktree stops the call before anything moves.
	if end := fz.detachedStop(ctx); end != nil {
		return end.result()
	}

	// Step 1a2: reap the sandbox a hardener run left, before the lock and the merge, so the worktree's teardown meets none.
	if fz.deps.Reap != nil {
		if err := fz.deps.Reap(); err != nil {
			return halt(ctx, finalizeName, fmt.Sprintf("the sandbox reap failed: %v; way forward: run `lym harden sandbox clear` in the task worktree, then `lym loom resume`", err)).result()
		}
	}

	// Step 1b: the product's own status file is committed,
	// so the pair carries no tracked modification when the merge guard below runs.
	// This must happen inside Call rather than once at bootstrap: that file is rewritten on every transition.
	// That includes a resumed run's last write before this row,
	// so any earlier commit is already stale by now.
	//
	// A commit failure maps to a returned error, never to Stuck:
	// a git fault is infrastructure rather than a merge precondition a human resolves by editing the branch.
	if fz.deps.CommitStatus != nil {
		if err := fz.deps.CommitStatus(); err != nil {
			return "", shedengine.OutputPointer{}, fmt.Errorf("landingshed: %s: commit status file: %w", finalizeName, err)
		}
	}

	fz.configBeforeMerge = nil
	fz.mergedForConflict = false

	// Step 1b1 runs with no lock held, and steps 1b2 to 7 under the parent lock.
	// Both run again each time a pass ends with the lock freed and nothing landed.
	// Each later pass queues at the front, and so does a run resumed after its fixer.
	front, err := fz.returningFromFixer()
	if err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	for ; ; front = true {
		if end := fz.waitBehindQueue(ctx); end != nil {
			return end.result()
		}
		if end := fz.landMergedBeam(ctx, front); end != nil {
			return end.result()
		}
		// The wait comes before the merge, so a run held for long merges the parent as it is when the hold ends.
		if end := fz.waitForHold(ctx); end != nil {
			return end.result()
		}
		if end := fz.mergeUnlocked(ctx, front); end != nil {
			return end.result()
		}
		if end := fz.changeStop(ctx); end != nil {
			return end.result()
		}
		if end := fz.joinQueue(ctx, *summary, credit); end != nil {
			return end.result()
		}
		end, again := fz.preVerify(ctx)
		if end != nil {
			return end.result()
		}
		if again {
			continue
		}
		// A pass back from a fixer lands at the front of the queue, so only a first pass waits for a batch.
		// A pass whose pre-verify stands leads only the runs already queued, so it waits for none.
		// A parent that moves meanwhile makes the run lead, and it then lands with no gather wait.
		if !front && fz.preVerified.taskHead == "" {
			if end := fz.gatherBatch(ctx); end != nil {
				return end.result()
			}
		}
		if end := fz.landUnderLock(ctx, front, *summary, credit); end != nil {
			return end.result()
		}
	}
}

// detachedStop halts a Finalize whose task worktree is on a detached HEAD, naming the way forward.
// It returns nil for a worktree on a branch, and moves nothing either way.
func (fz *Finalize) detachedStop(ctx context.Context) *ending {
	if fz.deps.DetachState == nil {
		return nil
	}
	detach, err := fz.deps.DetachState()
	if err != nil {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: read whether the task worktree is detached: %w", finalizeName, err))
	}
	switch {
	case !detach.Detached:
		return nil
	case len(detach.Dirty) > 0:
		return halt(ctx, finalizeName, fmt.Sprintf("the task worktree is detached with uncommitted paths: %s; way forward: clean them in the task worktree, then `lym loom resume`", dirtyPathList(detach.Dirty)))
	case !detach.Marker:
		return halt(ctx, finalizeName, fmt.Sprintf("the task worktree is detached at %s with no detach marker; way forward: check the task branch out in the task worktree, then `lym loom resume`", detach.Commit))
	}
	return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: the task worktree is detached at %s with a detach marker, which Shed.Restore restores before any row runs", finalizeName, detach.Commit))
}

// mergeUnlocked is step 1b1: with no lock held, it merges the parent's tip into the task worktree.
// A run this machine may not land ends before anything is merged into its worktree.
// A parent ahead of its upstream by owed landing tips alone is merged at its local tip, the head a landing lands on.
// A landing known to need GitHub cannot land until origin holds the owed tips.
// Such a landing is the exception and merges the upstream tip.
// A failed read of whether it needs GitHub merges the upstream tip too.
// A need that only GitHub's repository rules set is not known there, since reading them is a GitHub call.
// A parent already holding the task's work is not merged.
// A run whose queue entry is landed, on a commit the parent holds and at the current task head, is not merged either.
// When front is set, a lock taken to read the local parent tip is waited for at the front of the queue.
// It returns nil when the caller goes on to the parent lock, and how the call ends otherwise.
func (fz *Finalize) mergeUnlocked(ctx context.Context, front bool) *ending {
	// A landed run's work is not merged back into its branch while the task head is unchanged.
	if nothing, end := fz.nothingLeftToLand(ctx); nothing || end != nil {
		return end
	}
	// The pre-push check leaves a run at this row alone,
	// so the owners are judged before any commit the merge or a fixer makes.
	if end := fz.ownerChecks(ctx, false); end != nil {
		return end
	}
	fz.readConfigBeforeMerge()
	needsGitHub, readErr := fz.needsGitHubOnDisk()
	// The decision under the lock ends the call on a failed read, so the read's error only keeps the owed tips out here.
	takeOwedLocal := readErr == nil && !needsGitHub
	tip, lockReason, err := parentMergeTip(ctx, fz.deps, fz.guard, finalizeName, front, takeOwedLocal)
	// This is the call's first fetch of the parent, so an unreachable origin is waited out from here.
	if err != nil && shedtransient.Class(err) == shedengine.TransientGitTransport {
		err = shedengine.MarkTransient(shedengine.TransientGitTransport, err)
	}
	if end := lockEnding(ctx, finalizeName, lockReason, err); end != nil {
		return end
	}
	// The tip read under the lock finishes an earlier move's records, which can mark this run landed.
	landed, err := fz.landedOnParent()
	if err != nil {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: read whether the run already landed: %w", finalizeName, err))
	}
	if landed {
		return nil
	}
	if end := fz.mergeParent(ctx, tip); end != nil {
		return end
	}
	// The merge under the lock rewrites the merge record,
	// so parent commits this merge brought onto a fixer's let-through change are taken out of that change now.
	// A record that does not decode is left for the gate, which halts naming it.
	rec, reason, err := fz.readAttempts(FixerAttemptsPath(fz.deps.RecordsDir, finalizeName))
	if err == nil && reason == "" {
		_, err = fz.rebaseAfterParentMerge(rec)
	}
	if err != nil {
		return fail(ctx, finalizeName, err)
	}
	return nil
}

// returningFromFixer reports whether the row's attempt record shows a fixer's change already let through,
// which means the run is coming back from its fixer.
// A record that does not decode reads as no.
func (fz *Finalize) returningFromFixer() (bool, error) {
	rec, reason, err := fz.readAttempts(FixerAttemptsPath(fz.deps.RecordsDir, finalizeName))
	if err != nil {
		return false, err
	}
	return reason == "" && rec.Judged != "", nil
}

// landUnderLock makes one attempt to land the run under the parent lock.
// It takes the lock, at the front of the queue when front is set, and releases it on every way out.
// A landing that merges on GitHub ends before that merge while the parent branch owes a push.
// One known to need GitHub before the lock ends without taking it.
// A run whose queue entry has no outcome leads a batch of the queued runs when one holds more than itself.
// So does a run whose fixer change this pass's pre-verify passed at the task head.
// A run whose pre-verify still stands leads one only while another live run with no outcome waits.
// It lands alone otherwise, as does a landing that has anything to do with a pull request.
// A landing that takes or drops a pull request, or holds an unjudged fixer change, first waits behind the queued runs.
// summary and credit compose the GitHub merge's title and message and the landing commit's message once the gate passed.
// It returns nil when the pass freed the lock with nothing landed, as for a fixer whose change was let through or a hold.
// On nil the caller runs the passes again.
// Otherwise it returns how the call ends.
func (fz *Finalize) landUnderLock(ctx context.Context, front bool, summary summaryparser.Summary, credit string) *ending {
	fz.lockFreed, fz.join = false, joinState{}

	// A landing already known to need GitHub waits for the parent's push without holding the lock.
	if fz.deps.ParentPushState != nil {
		// A failed read answers false here, since the decision under the lock makes the same read and ends the call on it.
		if needsGitHub, _ := fz.needsGitHubOnDisk(); needsGitHub {
			if end := fz.parentPushBlocks(ctx); end != nil {
				return end
			}
		}
	}

	// Step 1b2: take the parent lock before anything moves the parent.
	// A lock whose owner process no longer lives, as a dead Finalize leaves, is taken over.
	lockReason, err := fz.guard.ensure(ctx, finalizeName, front)
	if end := lockEnding(ctx, finalizeName, lockReason, err); end != nil {
		return end
	}
	fz.lockHeld = fz.guard.lock.Store != nil
	defer func() {
		fz.lockHeld, fz.join.watch = false, nil
		fz.guard.release(finalizeName)
	}()

	// Step 1b2a: make the queue upkeep writes before any entry is acted on.
	if err := fz.runQueueUpkeep(); err != nil {
		return fail(ctx, finalizeName, err)
	}

	// Step 1b2b: under the lock, decide how the landing relates to the run's pull request.
	// The decision must match the one made for the pull request's review.
	landing, end := fz.pullRequestLanding(ctx)
	if end != nil {
		return end
	}
	// A landing another run recorded while this one waited for the lock is seen here.
	if landing.merge {
		if end := fz.parentPushBlocks(ctx); end != nil {
			return end
		}
	}

	// Step 1b2c: a landing that does not go through GitHub acts on the run's queue entry.
	action := queueOff
	if !landing.merge {
		if action, end = fz.actOnOutcome(ctx); end != nil {
			return end
		}
		switch {
		case action == queueHeld:
			end := fz.landHeld(ctx, fz.configChangeNotice())
			if end.err == nil && end.outcome == shedengine.Done && landing.dropBeamRecord {
				fz.dropBeamRecord()
			}
			return end
		case action == queueMergeFirst && !fz.mergedForConflict && fz.lockHeld:
			// The conflict session never runs under the lock, so the pass ends here to merge unlocked and queue again.
			fz.mergedForConflict = true
			fz.freeLock()
			return nil
		}
	}

	// The owner checks' run-scope reconcile can fast-forward the task branch,
	// so whether the parent already holds the task's work is read again after them, for the land check and the sync.
	// A failed read halts as an owner check, so a doubt never skips the checks.
	held, err := fz.parentHoldsWork()
	if err != nil {
		return halt(ctx, finalizeName, ownerHoldsReadReason(err))
	}

	// Step 1b3: judge the run against origin under the lock, and halt unless this machine owns the run and its parent.
	// A run whose Finalize already merged into the local parent here is never read as ended or owned elsewhere,
	// so a Finalize re-entered after its done mark proceeds.
	if end := fz.ownerChecks(ctx, held); end != nil {
		return end
	}
	if held, err = fz.parentHoldsWork(); err != nil {
		return halt(ctx, finalizeName, ownerHoldsReadReason(err))
	}

	// Step 1b3a: a hold written while the run waited for the lock is met here, before a gate is spent on the landing.
	if !held {
		if stopped, end := fz.stopForHold(ctx); stopped {
			return end
		}
	}

	// Step 1b3b: under the same lock, halt a beam's landing while a member or a forked pair remains under it.
	if end := fz.landCheck(ctx, held); end != nil {
		return end
	}

	// Step 1b4: open the parent pair, which this producer never creates, and sync it before any merge.
	parentHandle, err := fz.parentOpener()
	if err != nil {
		return stuck(ctx, finalizeName, fmt.Sprintf("no live pair for parent branch %q: %v; way forward: re-create the parent pair, then run \"lym loom resume\"", fz.deps.ParentBranch, err), "error", err)
	}
	syncReason, err := fz.syncParent(parentHandle, held)
	if end := gateEnding(ctx, finalizeName, syncReason, err); end != nil {
		return end
	}

	// Step 1c: compose the notice about the task's per-worktree config changes after the parent pair's sync,
	// so it holds the parent's current values, and before any merge under the lock.
	// It is queued only at Done.
	notice := fz.configChangeNotice()

	// Step 1c1: a run that can only land alone lets the runs already queued land first.
	if stands, end := fz.standBehindQueue(ctx, action, landing, held); stands || end != nil {
		return end
	}

	// Step 1d: a run with no outcome, or one whose fixer change a gate pass judged, leads a batch of the queued runs.
	leads, err := fz.leadsBatch(action, landing, parentHandle)
	if err != nil {
		return fail(ctx, finalizeName, err)
	}
	if leads {
		if settled, end := fz.leadQueued(ctx, parentHandle, notice); settled {
			return end
		}
	}

	// Steps 2 to 6 run once, and once more after a merge-in-required error from the parent-side merge:
	// the second pass merges the parent again under the same lock,
	// so a code-side commit that arrived between the check and the parent-side merge is merged, gated and landed.
	// A run that joined while the gate was young sends the leader back to take its batch first.
	for retried := false; ; {
		// A queued run's merge that would stop on a conflict is made unlocked, since its session holds up no other run.
		if action != queueOff && fz.lockHeld {
			needsSession, err := fz.mergeNeedsSession()
			if err != nil {
				return fail(ctx, finalizeName, err)
			}
			if needsSession {
				return fz.freeLeaderLock(ctx)
			}
		}

		// Steps 2 and 3: merge the parent branch into the task worktree and judge the merge, then gate the merged tree.
		if end := fz.mergeAndGate(ctx, parentHandle); end != nil {
			return end
		}
		if fz.lockFreed {
			return nil
		}
		// The merge above can run the conflict session, so the head it left is checked before anything lands it.
		// A queue entry may already name that head, so a halted run is kept out of other leaders' batches.
		if end := fz.changeStop(ctx); end != nil {
			if kept := fz.keepOutOfBatches(ctx); kept != nil {
				return kept
			}
			return end
		}
		if fz.join.joined {
			if settled, end := fz.leadQueued(ctx, parentHandle, notice); settled {
				return end
			}
			continue
		}
		title, body, landingMessage := fz.landingTexts(summary, credit)

		// Step 2b: commit the parent pair's own run records,
		// so a sibling run's uncommitted status record does not trip the parent-side merge guard.
		if end := fz.commitParentRecords(ctx); end != nil {
			return end
		}

		// Step 5: re-check the lock immediately before the landing, so a release since the acquire lands nothing.
		if end := fz.recheckLock(ctx); end != nil {
			return end
		}

		// Step 5a: a hold written since stops the landing, unless its pull request is already merged on GitHub.
		if !held && !(landing.merge && retried) {
			if stopped, end := fz.stopForHold(ctx); stopped {
				return end
			}
		}

		// Step 5b: a landing through an open pull request merges it on GitHub first, once,
		// so the parent-side merge below finds the parent holding the task's work.
		// The retry never comes back here, since the GitHub merge is done.
		if landing.merge && !retried {
			if end := fz.mergeOnGitHub(ctx, parentHandle, landing, title, body); end != nil {
				return end
			}
		}

		// Step 6: the parent-side merge.
		// `MergeOptions.Message` is the conclude-commit message for both merge shapes,
		// so gating it on `Config.Squash` would leave the non-squash landing commit with an unset message.
		// A parent that takes its pull request at once always squashes on GitHub,
		// so the parent-side merge squashes too, whatever landing.yaml says.
		// A true merge never squashes, since a squash would drop the merged commit from the parent's history.
		// A merge that does not squash never fast-forwards, so it leaves a commit that carries the landing message.
		mergeOpts := fabriclayout.MergeOptions{Squash: (fz.deps.Config.Squash || landing.atOnce) && !landing.trueMerge, NoFastForward: true, Message: landingMessage}
		mergeResult, mergeErr := parentHandle.Merge(fz.deps.TaskBranch, mergeOpts)
		if mergeErr == nil {
			// The landing has happened on the local parent.
			// The parent's head right after the merge goes to both landing records.
			// On a pass whose merge commits, it is the run's own landing commit.
			landed, headErr := parentHandle.HeadSHA()
			// A merge that reports it was up to date made no commit, so its landing commit is found in the parent's history.
			made := ""
			if !mergeResult.AlreadyUpToDate && headErr == nil {
				made = landed
			}
			if err := fz.settleLanding(made); err != nil {
				return fz.keptRecordFailure(ctx, "keep the landing commit", err)
			}
			fz.recordLanding(landed, fz.parentHeadMerged, headErr, landedBatch{})
			end := fz.pushParent(ctx, landed, headErr, notice)
			if end.err == nil && end.outcome == shedengine.Done && landing.dropBeamRecord {
				fz.dropBeamRecord()
			}
			return end
		}
		var mergeInRequired *fabricengine.ErrMergeInRequired
		if !retried && errors.As(mergeErr, &mergeInRequired) {
			retried = true
			continue
		}

		// Steps 6-7: a guard error carrying the dirty-worktree reason is surfaced verbatim:
		// never stash, never reset, never retry.
		var guardErr *fabricengine.MergeGuardError
		if errors.As(mergeErr, &guardErr) && guardErr.WorktreeDirty() {
			return stuck(ctx, finalizeName, fz.dirtyParentReason(parentHandle, guardErr))
		}
		return stuck(ctx, finalizeName, fmt.Sprintf("parent-side merge failed: %v", mergeErr), "error", mergeErr)
	}
}

// freeLock frees the parent lock before work that needs no lock, so other runs land on the parent meanwhile.
// The run then runs its passes again and takes the lock again at the front of the queue.
// A Finalize that holds no lock, as with no lock store, frees nothing; it goes on in the same pass.
func (fz *Finalize) freeLock() {
	if !fz.lockHeld {
		return
	}
	fz.guard.release(finalizeName)
	fz.lockHeld, fz.lockFreed = false, true
	logger.Info("landingshed: freed the parent lock with nothing landed; the run takes it again later", "producer", finalizeName, "branch", fz.deps.ParentBranch)
}

// recordWait adds a landing wait of kind, from from to to, to the run's landing wait record.
// The run's records then keep how long its landing waited on other runs after its worktree is gone.
// A wait of no length is left out, and so is every wait when no records directory is told.
// A failed write is logged, since the record decides nothing about the landing.
func (fz *Finalize) recordWait(kind string, from, to time.Time) {
	if fz.deps.RecordsDir == "" || !to.After(from) {
		return
	}
	wait := landingwait.Wait{Kind: kind, From: from.UTC(), To: to.UTC()}
	if err := landingwait.Append(filepath.Join(fz.deps.RecordsDir, landingwait.FileName), wait); err != nil {
		logger.Warn("landingshed: could not record a landing wait", "producer", finalizeName, "kind", kind, "cause", err)
	}
}

// syncParent probes the opened parent pair and, with a push, brings its local branch level with its upstream;
// it returns a Stuck reason, or "" when Finalize may go on.
// Under the push skip, syncParent neither fetches nor fast-forwards.
// A parent ahead of its upstream by landing tips whose push is owed reads as level, so the landing adds its own on top.
// Finalize never rewrites the parent:
// a parent behind its upstream is fast-forwarded in its own pair, to the upstream tip, and no local commit is touched.
// A parent already holding the task's work, as held reports, is past its parent-side merge and is left as it is.
func (fz *Finalize) syncParent(parent parentMerger, held bool) (string, error) {
	branch := fz.deps.ParentBranch
	const resume = `then run "lym loom resume"`
	if held {
		return "", nil
	}

	state, err := parent.MidMerge()
	if err != nil {
		return "", fmt.Errorf("landingshed: %s: read the merge state of the parent pair of %q: %w", finalizeName, branch, err)
	}
	if state.Kind != fabriclayout.MidMergeNone {
		return fmt.Sprintf("a merge is in progress in the parent pair of %q; way forward: finish or abort that merge in the parent pair, %s", branch, resume), nil
	}
	checkout, dirty, err := parent.CodeDirtyPaths()
	if err != nil {
		return "", fmt.Errorf("landingshed: %s: read the dirty paths of the parent pair of %q: %w", finalizeName, branch, err)
	}
	if len(dirty) > 0 {
		return DirtyParentRefusal(checkout, dirty), nil
	}
	if fz.deps.PushSkipped {
		return "", nil
	}

	tips, err := fz.deps.ReadParentTips(true)
	if err != nil {
		err = fmt.Errorf("landingshed: %s: read the tips of parent branch %q: %w", finalizeName, branch, err)
		if shedtransient.Class(err) == shedengine.TransientGitTransport {
			err = shedengine.MarkTransient(shedengine.TransientGitTransport, err)
		}
		return "", err
	}
	switch tips.Relation {
	case fabriclayout.ParentNoUpstream, fabriclayout.ParentEqual:
		return "", nil
	case fabriclayout.ParentAhead:
		if fz.deps.ParentAheadByOwed != nil {
			owed, err := fz.deps.ParentAheadByOwed()
			if err != nil {
				return "", fmt.Errorf("landingshed: %s: read whether parent branch %q is ahead by owed landings alone: %w", finalizeName, branch, err)
			}
			if owed {
				return "", nil
			}
		}
		return fmt.Sprintf("the local parent branch %q is ahead of its upstream; way forward: push or reconcile %q in its own pair, %s", branch, branch, resume), nil
	case fabriclayout.ParentDiverged:
		return fmt.Sprintf("the local parent branch %q has diverged from its upstream; way forward: push or reconcile %q in its own pair, %s", branch, branch, resume), nil
	case fabriclayout.ParentBehind:
	default:
		return "", fmt.Errorf("landingshed: %s: unknown relation %q of parent branch %q to its upstream", finalizeName, tips.Relation, branch)
	}

	result, err := parent.FastForwardPair(fabricengine.SyncOptions{SkipPush: fz.deps.PushSkipped})
	if err != nil {
		return "", fmt.Errorf("landingshed: %s: fast-forward the parent pair of %q: %w", finalizeName, branch, err)
	}
	switch result.Refusal {
	case "":
		return "", nil
	case fabriclayout.FastForwardDirty:
		return fmt.Sprintf("the parent pair of %q has uncommitted changes; way forward: commit or stash them in the parent pair, %s", branch, resume), nil
	case fabriclayout.FastForwardMergeInProgress:
		return fmt.Sprintf("a merge is in progress in the parent pair of %q; way forward: finish or abort that merge in the parent pair, %s", branch, resume), nil
	case fabriclayout.FastForwardNotFastForward:
		return fmt.Sprintf("the upstream of %q is no longer a fast-forward of the parent pair; way forward: reconcile %q with its upstream in its own pair, %s", branch, branch, resume), nil
	default:
		return "", fmt.Errorf("landingshed: %s: unknown fast-forward refusal %q for parent branch %q", finalizeName, result.Refusal, branch)
	}
}

// readConfigBeforeMerge reads the task's per-worktree config changes, once per call.
// A merge of the parent moves the base the changes are measured from, so the read precedes the call's first one.
func (fz *Finalize) readConfigBeforeMerge() {
	if fz.configBeforeMerge != nil || fz.deps.ConfigChanges == nil {
		return
	}
	changes, err := fz.deps.ConfigChanges()
	fz.configBeforeMerge = &configRead{changes: changes, err: err}
}

// configChangeNotice composes the one-line notice about the task's per-worktree config changes, key by key.
// It returns "" when there is nothing to report or no seam is wired.
// The changes and their base are as of before the call's first merge of the parent, and the parent values are current.
// It names each key whose tip value differs from both the fork point and the parent, with all three values.
// A file the parent came to hold, a comments-only change and a key the parent already holds are not named.
// Nor is a key the worktree sets for itself.
// Finalize never carries those files, so the notice says to re-apply each change meant for the parent.
// A read or parse failure is logged and reported in the notice instead of stopping the landing.
func (fz *Finalize) configChangeNotice() string {
	if fz.deps.ConfigChanges == nil {
		return ""
	}
	fz.readConfigBeforeMerge()
	changes, err := fz.configBeforeMerge.changes, fz.configBeforeMerge.err
	var current fabriclayout.ConfigChanges
	if err == nil {
		current, err = fz.deps.ConfigChanges()
	}
	if err != nil {
		logger.Warn("landingshed: read config changes failed", "producer", finalizeName, "cause", err)
		line := fmt.Sprintf("loom: the config changes of task branch %q could not be read: %v; diff its config files against the parent branch %q by hand",
			fz.deps.TaskBranch, err, fz.deps.ParentBranch)
		return strings.Join(strings.Fields(line), " ")
	}

	beamLanding := fz.deps.PullRequest.BeamRecord != nil
	var keyed, unread []string
	for _, file := range changes.Files {
		now, differs := current.Contents[file]
		if !differs {
			continue
		}
		contents := changes.Contents[file]
		contents.Parent = now.Parent
		module := strings.TrimSuffix(path.Base(file), path.Ext(file))
		keys, err := configengine.ChangedKeys(contents.Base, contents.Tip, contents.Parent)
		if err != nil {
			logger.Warn("landingshed: compare config keys failed", "producer", finalizeName, "file", file, "cause", err)
			unread = append(unread, fmt.Sprintf("%s (module %s): %v", file, module, err))
			continue
		}
		var named []string
		for _, key := range namedConfigKeys(module, keys, beamLanding) {
			named = append(named, fmt.Sprintf("%s.%s: base %s, tip %s, parent %s", module, key.Key, key.Base, key.Tip, key.Parent))
		}
		if len(named) > 0 {
			keyed = append(keyed, fmt.Sprintf("%s (module %s): %s", file, module, strings.Join(named, "; ")))
		}
	}

	var parts []string
	if len(keyed) > 0 {
		parts = append(parts, fmt.Sprintf("task branch %q changed per-worktree config keys since it forked from %q: %s; landing does not carry them to the parent branch, so re-apply each change meant for the parent on the parent's copy of the same file",
			fz.deps.TaskBranch, fz.deps.ParentBranch, strings.Join(keyed, "; ")))
	}
	if len(unread) > 0 {
		parts = append(parts, fmt.Sprintf("the config files of task branch %q changed since it forked from %q could not be compared key by key: %s; diff them against the parent branch by hand",
			fz.deps.TaskBranch, fz.deps.ParentBranch, strings.Join(unread, "; ")))
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(strings.Fields("loom: "+strings.Join(parts, "; also, ")), " ")
}

// recordLandedSize records the size of the landed diff, from base, where that diff starts, to the landing commit.
// With no base it records nothing;
// a failure is only logged and never changes the verdict.
func (fz *Finalize) recordLandedSize(base, landing string) {
	if fz.deps.RecordLandedSize == nil {
		return
	}
	if base == "" {
		logger.Info("landingshed: no base of the landed diff is known, so the landed size is not recorded", "producer", finalizeName)
		return
	}
	if err := fz.deps.RecordLandedSize(base, landing); err != nil {
		logger.Warn("landingshed: record the landed size failed", "producer", finalizeName, "cause", err)
	}
}

// keepParentHead reads the parent pair's head before the merge of the parent branch brings it into the task worktree.
// It keeps that head as the base of the landed diff.
// A failed read is only logged and keeps no head, so the landed size goes unrecorded.
func (fz *Finalize) keepParentHead(parentHandle parentMerger) {
	head, err := parentHandle.HeadSHA()
	if err != nil {
		logger.Warn("landingshed: read the parent head before the merge-in failed", "producer", finalizeName, "cause", err)
		head = ""
	}
	fz.parentHeadMerged = head
}

// pushParent hands the push of the parent branch the merge just landed on to that parent's pusher, and reports Done,
// so no failed push fails a landing.
// A run that another machine now owns is taken over by it, and the call halts.
// It records landed as the landing's tip through `Deps.LandLocally`.
// landed is the parent's head after the parent-side merge, the run's landing commit on a pass whose merge commits.
// A non-nil headErr is the failed read of landed, which fails the call only when `Deps.LandLocally` is to be used.
// It writes no board `done`, since that write is made once origin holds the landing.
// With no `Deps.LandLocally` or under `Deps.PushSkipped` it records no landing and commits the run's records;
// the latter also writes `done`.
// The hand-off is the same whether the landing went through a pull request merged on GitHub or not.
// The declared changes of local PATTERN entries are applied before the hand-off, so a re-stepped landing repeats them.
// On its Done return only, the run's queue entry is removed and a non-empty notice is queued through `Deps.Notify`;
// a failure of either is a logged warning that never changes the verdict.
func (fz *Finalize) pushParent(ctx context.Context, landed string, headErr error, notice string) *ending {
	if end := fz.handedOverStop(ctx); end != nil {
		return end
	}
	// The row is written before the records commit that carries it to the run's records and its archive tag.
	if err := fz.writeIndexRow(); err != nil {
		return fz.keptRecordFailure(ctx, "write the index row", err)
	}
	notice = joinNotices(notice, fz.applyLocalPattern())
	handOff := decideHandOff(fz.deps.PushSkipped, fz.deps.LandLocally != nil)
	if !handOff.ledger {
		if end := fz.pushRecords(); end != nil {
			return end
		}
		if handOff.writesDone {
			if err := fz.markTaskDone(); err != nil {
				return &ending{err: err}
			}
		}
	} else {
		if headErr != nil {
			return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: read the head of parent branch %q: %w", finalizeName, fz.deps.ParentBranch, headErr))
		}
		if err := fz.deps.LandLocally(landed); err != nil {
			return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: record the landing on parent branch %q: %w", finalizeName, fz.deps.ParentBranch, err))
		}
	}
	// The landing is done, so a failed removal of the attempt record changes no verdict.
	if err := RemoveFixerAttempts(FixerAttemptsPath(fz.deps.RecordsDir, finalizeName)); err != nil {
		logger.Warn("landingshed: remove the fixer attempt record failed", "producer", finalizeName, "cause", err)
	}
	if fz.deps.Queue != nil {
		if err := fz.deps.Queue.Remove(fz.deps.Slug); err != nil {
			logger.Warn("landingshed: remove the landing queue entry failed", "producer", finalizeName, "cause", err)
		}
	}
	if notice != "" && fz.deps.Notify != nil {
		if err := fz.deps.Notify(notice); err != nil {
			logger.Warn("landingshed: queue config-change notice failed", "producer", finalizeName, "cause", err)
		}
	}
	return done()
}

// recheckLock checks, immediately before a landing attempt, that the parent lock record still names this run.
// It returns nil when it does, so the landing proceeds, and otherwise how the call ends.
func (fz *Finalize) recheckLock(ctx context.Context) *ending {
	kind, reason, err := fz.guard.stillHeld(finalizeName)
	if err != nil {
		return fail(ctx, finalizeName, err)
	}
	if reason != "" {
		return landingHalt(ctx, finalizeName, kind, reason)
	}
	return nil
}

// mergeAndGate merges the parent branch into the task worktree, judges the merge and gates the merged tree.
// It returns nil when the merged tree passed and the caller goes on to the parent-side merge.
// Every pass is committed and verified before the parent-side merge.
// That covers the first pass and the retry after the parent moved again.
// A halt, a gate failure or a dirty tree ends the call before the parent-side merge, the board update and the push.
// Right before the merge it keeps the parent pair's head, the base of the landed diff.
func (fz *Finalize) mergeAndGate(ctx context.Context, parentHandle parentMerger) *ending {
	fz.keepParentHead(parentHandle)
	if end := fz.mergeParent(ctx, ""); end != nil {
		return end
	}
	return fz.gateAndFix(ctx)
}

// gateAndFix runs the `landing` gate over the merged tree and, on a failure, the merge fixer in finalize mode.
// The gate skips a tree it already verified,
// so a run that went right holds the lock for one merge, a skipped gate and the landing.
// A merge-in that brought no parent commits onto the head the pass's pre-verify passed runs no gate.
// A failing gate writes the landing failure record, and a verify that writes none, a passing one included, removes it.
// The fixer and the fix review run with the parent lock freed.
//
// A failing gate spawns the fixer while the entry has attempts left under landing.finalize_fix_attempts.
// A parent that has moved since the gated merge is merged and gated again first, which spends no attempt.
// The attempts are counted per row entry, in the attempt record.
// A gate whose result is a runner crash, a lost prebuilt binary or another stop that judged no code
// halts with the gate's LandingStopPrefix reason, spawning no fixer and spending no attempt.
// So does a gate failing only on test package budgets or counts.
// A gate that failed with no failed run runs again under the lock until a call judges code.
// A lock-free one returns nil, with no halt and no fixer.
// A pass after the lock was taken again spends from the same attempts,
// so a second failed verify never grants a fresh cap.
// The fixer's whole change is judged against the size and kind caps from the entry's Baseline.
// That is the HEAD before the fixer's first turn, so turns that each stay under the cap but sum past it are over it.
// A change left unjudged for a merge of the parent is added to what is measured from the Baseline past that merge.
// An entry has no attempts left when its Spent reaches the cap, whatever the record's Halt notes.
// Such an entry spawns no fixer.
// A failing gate then ends it as a spent cap, and a passing one judges its change since Baseline.
// A passing gate with a fix review's findings pending, and a turn left, spawns the fixer on those findings.
// A spent cap keeps the fixer's commits and halts with LandingStopPrefix, noting `spent` in the attempt record's Halt.
// A later merge of the parent onto a let-through fixer change refills no attempt.
// Its halt says the attempts went to an earlier failure that has since passed.
// It says so only when no turn was charged after that change.
// A resume after a halt at the fix review round cap lands the change when the operator accepted it.
// The acceptance counts only at the task HEAD the resume finds;
// otherwise the resume runs the fix reviews afresh over the change as it then stands.
// An escalate report halts with EscalateStopPrefix when Deps.EscalateJudgedFirst is set, else with LandingStopPrefix.
// A failed spawn spends no attempt.
// It returns nil when the tree passed and its change is settled, and the caller proceeds.
// It returns nil too, with no fixer or fix review run, when a lock holder's batch landed the run during a lock-free gate.
// So it does when a run joining the batch stopped the gate, which the pass's join state then says.
func (fz *Finalize) gateAndFix(ctx context.Context) *ending {
	attemptsPath := FixerAttemptsPath(fz.deps.RecordsDir, finalizeName)
	rec, reason, err := fz.readAttempts(attemptsPath)
	if err != nil {
		return fail(ctx, finalizeName, err)
	}
	if reason != "" {
		return landingHalt(ctx, finalizeName, HaltAttemptRecord, reason)
	}
	if rec.Halt == fixerHaltReviewCapped {
		rec.Halt = ""
		if rec.AcceptedHead == "" {
			rec.ReviewRounds, rec.FixReview, rec.Findings = 0, "", nil
		}
		if err := WriteFixerAttempts(attemptsPath, rec); err != nil {
			return fail(ctx, finalizeName, err)
		}
	}
	if rec, err = fz.rebaseAfterParentMerge(rec); err != nil {
		return fail(ctx, finalizeName, err)
	}

	gateReason, halting, gateResult, end := fz.gateAlone(ctx, fz.narrowedGate())
	if end != nil {
		return end
	}
	if fz.join.joined {
		return nil
	}
	if end := fz.gateStop(ctx, halting, gateReason, gateResult); end != nil || fz.preVerifyDropped {
		return end
	}
	passed := gateReason == ""
	if passed {
		fz.movedMerges = 0
		fz.gate.clearFailure()
		reason, err = fz.gate.clean(finalizeName, "after the verify")
		if end := gateEnding(ctx, finalizeName, reason, err); end != nil {
			return end
		}
	}

	spent := rec.Spent >= fz.deps.Config.FinalizeFixAttempts
	switch {
	case passed && (rec.FixReview == "" || spent):
		return fz.judgeFixerChange(ctx, rec)
	case spent:
		gate := spentGateOf(gateResult, gateReason)
		gate.repairedEarlier = rec.Judged != "" && rec.Spent == rec.JudgedSpent
		return fz.endSpent(ctx, rec, gate)
	case !passed:
		return fz.fixFailure(ctx, rec)
	}
	return fz.runFixer(ctx, rec)
}

// readAttempts reads the fixer attempt record at path for the row's current entry, entry 0 with no row-entry read.
// A record that does not decode comes back as a halting reason naming the file and how to remove it.
func (fz *Finalize) readAttempts(path string) (FixerAttempts, string, error) {
	entry := 0
	if fz.deps.RowEntry != nil {
		var err error
		if entry, err = fz.deps.RowEntry(finalizeName); err != nil {
			return FixerAttempts{}, "", fmt.Errorf("landingshed: %s: read the row entry: %w", finalizeName, err)
		}
	}
	return readRowAttempts(finalizeName, path, entry)
}

// runFixer runs the merge fixer in finalize mode on the attempts the entry has left.
// It returns the call's ending for how the fixer run ended.
// The first spawn writes the HEAD before its first turn as the record's Baseline, which every resume of the entry keeps.
// A fixed end clears the pending findings and is judged against the caps.
// An end over a parent that has moved clears them too, and the run then starts over from the lock-free merge.
// Its change is not judged while its gate fails: the record keeps it for the next judging.
// A spent end ends as a spent cap, and every other end halts with its reason.
// A run a lock holder's batch landed during the pre-verify's gate runs no fixer, and it returns nil.
func (fz *Finalize) runFixer(ctx context.Context, rec FixerAttempts) *ending {
	if fz.landedWhilePreVerifying() {
		return nil
	}
	if end := fz.keepOutOfBatches(ctx); end != nil {
		return end
	}
	fz.freeLock()
	mergeRecord, _, err := ReadMergeRecord(fz.deps.MergeRecordPath)
	if err != nil {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: read the merge record the fixer reads: %w", finalizeName, err))
	}
	if rec.Baseline == "" {
		head, err := fz.deps.TaskHead()
		if err != nil {
			return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: read the task head: %w", finalizeName, err))
		}
		rec.Baseline = head
	}
	fz.movedMerges, fz.stand.stood = 0, false
	fixerLoop := newFixerRun(fz.deps, finalizeName, fz.gate)
	fixerLoop.takesMovedParent = fz.takesMovedParent
	outcome, updated, err := fixerLoop.run(ctx, FixerModeFinalize, rec, fz.deps.Config.FinalizeFixAttempts, mergeRecord.MergedTip)
	if err != nil {
		return fail(ctx, finalizeName, err)
	}
	switch outcome.end {
	case fixerEndFixed:
		fz.gate.clearFailure()
		if updated.FixReview != "" {
			updated.FixReview = ""
			if err := WriteFixerAttempts(FixerAttemptsPath(fz.deps.RecordsDir, finalizeName), updated); err != nil {
				return fail(ctx, finalizeName, err)
			}
		}
		return fz.judgeFixerChange(ctx, updated)
	case fixerEndParentMoved:
		fz.gate.clearFailure()
		return fz.carryFixerChange(ctx, updated)
	case fixerEndSpent:
		return fz.endSpent(ctx, updated, outcome.spent)
	}
	return outcome.haltRow(ctx, finalizeName, fz.deps.EscalateJudgedFirst)
}

// endSpent ends an entry whose attempts are spent over a gate that still fails, naming the failed gate's log.
// It keeps the fixer's commits, notes `spent` in the attempt record's Halt and halts with LandingStopPrefix.
// The halt names the fixer's commits, from the record's Baseline to the HEAD its last turn ended at.
// It leaves that clause out when the range is empty or no turn ended, so it never names a later commit or parent merge.
func (fz *Finalize) endSpent(ctx context.Context, rec FixerAttempts, gate spentGate) *ending {
	var commits string
	if rec.Baseline != "" && rec.FixerHead != "" && rec.Baseline != rec.FixerHead {
		commits = "; fixer commits: " + rec.Baseline + ".." + rec.FixerHead
	}
	rec.Halt = fixerHaltSpent
	if err := WriteFixerAttempts(FixerAttemptsPath(fz.deps.RecordsDir, finalizeName), rec); err != nil {
		return fail(ctx, finalizeName, err)
	}
	cause, wayForward := gate.causeAndWayForward(finalizeName)
	return landingHalt(ctx, finalizeName, HaltFixerSpent, fmt.Sprintf("%s%s%s; way forward: %s", LandingStopPrefix, cause, commits, wayForward))
}

// mergeParent merges the parent branch into the task worktree, and judges the merge.
// A non-empty tip is the parent commit merged in place of the local parent branch's tip.
// A parked merge-in is cleared first, and the conflict session resolves a conflict or hands it back.
// The ignored leftovers of directories the merge-in deleted are removed,
// also by the next pass when this one stops after the merge.
//
// The merge is large when a change the parent made touches a file the task changed.
// The parent's changes are those since the merged tip the merge record names.
// A merge record that cannot be read is logged and read as absent.
// The parent side is then measured from the task's merge base.
// A parent already holding the task's work is never large.
// The merge record is written with the new merged tip, the aligned tip as it was, and the overlap.
// A large merge goes on to the gate like any other merge.
// It returns nil when the merge settled and the step goes on to the gate.
func (fz *Finalize) mergeParent(ctx context.Context, tip string) *ending {
	reason, err := fz.premerge.clear(finalizeName, fz.deps.ParentBranch)
	if end := gateEnding(ctx, finalizeName, reason, err); end != nil {
		return end
	}
	if end := fz.removeLeftovers(ctx); end != nil {
		return end
	}
	reason, err = fz.gate.clean(finalizeName, "before the merge-in")
	if end := gateEnding(ctx, finalizeName, reason, err); end != nil {
		return end
	}

	before, err := readMergeBefore(fz.deps, finalizeName)
	if err != nil {
		return &ending{err: err}
	}
	if err := fz.keepMergeInBase(before.taskHead); err != nil {
		return &ending{err: err}
	}
	if err := fz.keepTaskTip(before.earlier); err != nil {
		return fz.keptRecordFailure(ctx, "keep the task tip", err)
	}
	merge, err := fz.resolver.Resolve(ctx, fz.deps.ParentBranch, tip)
	if err != nil {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: merge-in against parent branch %q: %w", finalizeName, fz.deps.ParentBranch, err))
	}
	if merge.Outcome == mergeresolve.OutcomeStuck {
		return mergeInEnding(ctx, fz.deps, merge)
	}
	fz.mergedUpToDate, fz.mergeInBase = merge.AlreadyUpToDate, before.taskBase
	if end := fz.removeLeftovers(ctx); end != nil {
		return end
	}
	reason, err = fz.gate.clean(finalizeName, "after the merge-in")
	if end := gateEnding(ctx, finalizeName, reason, err); end != nil {
		return end
	}

	newTip, overlap, err := fz.judgeParentMerge(before, merge.AlreadyUpToDate, tip)
	if err != nil {
		return &ending{err: err}
	}
	mergeCommit := ""
	if !merge.AlreadyUpToDate {
		if mergeCommit, err = fz.deps.TaskHead(); err != nil {
			return &ending{err: fmt.Errorf("landingshed: %s: read the merge commit: %w", finalizeName, err)}
		}
	}
	if fz.gate.recorder != nil {
		fz.gate.recorder.mergeCommit = mergeCommit
	}
	record := MergeRecord{
		ParentBranch: fz.deps.ParentBranch,
		MergedTip:    newTip,
		AlignedTip:   before.earlier.AlignedTip,
		TaskBase:     before.taskBase,
		TaskHead:     before.taskHead,
		MergeCommit:  mergeCommit,
		UpToDate:     merge.AlreadyUpToDate,
		Overlap:      overlap,
	}
	if err := WriteMergeRecord(fz.deps.MergeRecordPath, record); err != nil {
		return &ending{err: fmt.Errorf("landingshed: %s: %w", finalizeName, err)}
	}
	return nil
}

// keepMergeInBase writes head, the task head before a merge-in, to the base file.
// A file that already stands is kept, since an earlier pass wrote it before the merge this one resumes.
func (fz *Finalize) keepMergeInBase(head string) error {
	if fz.deps.MergeInBasePath == "" || fz.deps.RemoveLeftovers == nil {
		return nil
	}
	_, err := os.Stat(fz.deps.MergeInBasePath)
	switch {
	case err == nil:
		return nil
	case !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("landingshed: %s: read the merge-in base file: %w", finalizeName, err)
	}
	if err := writeBytesAtomic(fz.deps.MergeInBasePath, "merge-in-base", []byte(head+"\n")); err != nil {
		return fmt.Errorf("landingshed: %s: %w", finalizeName, err)
	}
	return nil
}

// removeLeftovers removes the ignored files left in the directories deleted since the task head the base file holds.
// It then removes the base file.
// It does nothing while no base file stands.
// It returns nil on success, and otherwise how the call ends.
func (fz *Finalize) removeLeftovers(ctx context.Context) *ending {
	if fz.deps.MergeInBasePath == "" || fz.deps.RemoveLeftovers == nil {
		return nil
	}
	base, err := os.ReadFile(fz.deps.MergeInBasePath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: read the merge-in base file: %w", finalizeName, err))
	}
	removed, err := fz.deps.RemoveLeftovers(strings.TrimSpace(string(base)))
	for _, file := range removed {
		logger.Info("landingshed: removed an ignored leftover of a directory the merge-in deleted", "producer", finalizeName, "path", file)
	}
	if err != nil {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: remove the leftovers of the merge-in: %w", finalizeName, err))
	}
	if err := os.Remove(fz.deps.MergeInBasePath); err != nil {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: remove the merge-in base file: %w", finalizeName, err))
	}
	return nil
}

// judgeParentMerge takes the parent tip merged: tip when it is set, and the local parent branch's tip otherwise.
// It reports the overlap between the paths the parent changed and the paths the task changed.
// The parent's changes are measured from the earlier merge record's merged tip, or the task's merge base without one.
// An up-to-date merge, a parent already holding the task's work, and an unchanged parent tip all report no overlap.
// A missing path read or merge-base read also reports no overlap.
func (fz *Finalize) judgeParentMerge(before mergeBefore, upToDate bool, tip string) (string, Overlap, error) {
	if tip == "" {
		tips, err := fz.deps.ReadParentTips(false)
		if err != nil {
			return "", Overlap{}, fmt.Errorf("landingshed: %s: read the tips of parent branch %q: %w", finalizeName, fz.deps.ParentBranch, err)
		}
		tip = tips.Local
	}
	parentFrom := before.earlier.MergedTip
	if parentFrom == "" {
		parentFrom = before.taskBase
	}
	if upToDate || fz.deps.ChangedPaths == nil || before.taskBase == "" || parentFrom == "" || parentFrom == tip {
		return tip, Overlap{}, nil
	}
	held, err := fz.parentHoldsWork()
	if err != nil {
		return "", Overlap{}, fmt.Errorf("landingshed: %s: read whether the parent branch already holds the task's work: %w", finalizeName, err)
	}
	if held {
		return tip, Overlap{}, nil
	}
	parentPaths, err := fz.deps.ChangedPaths(parentFrom, tip)
	if err != nil {
		return "", Overlap{}, fmt.Errorf("landingshed: %s: list the paths the parent changed: %w", finalizeName, err)
	}
	taskPaths, err := fz.deps.ChangedPaths(before.taskBase, before.taskHead)
	if err != nil {
		return "", Overlap{}, fmt.Errorf("landingshed: %s: list the paths the task changed: %w", finalizeName, err)
	}
	return tip, computeOverlap(langtable.Shipped(), pattern.TreeDirs(fz.deps.AnchorPath, fz.deps.WorktreeRoot), parentPaths, taskPaths), nil
}

// commitParentRecords commits the parent pair's run records, and is a no-op when no commit function is wired.
// It returns nil on success, and otherwise how the call ends.
func (fz *Finalize) commitParentRecords(ctx context.Context) *ending {
	if fz.deps.CommitParentRecords == nil {
		return nil
	}
	err := fz.deps.CommitParentRecords()
	if err == nil {
		return nil
	}
	reason := fmt.Sprintf("the parent pair's run records could not be committed: %v; way forward: run \"lym fabric commit\" in the parent pair, then \"lym loom resume\"", err)
	return stuck(ctx, finalizeName, reason, "error", err)
}
