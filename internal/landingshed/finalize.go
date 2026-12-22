// finalize.go implements the Finalize producer.
// With no parent lock held it merges the parent's tip into the task worktree.
// Under the parent lock it merges again, gates the merged tree and lands:
// it merges the task branch into the parent pair's own worktree and records the landing for the parent's pusher.
// It reports only what the shedengine.ShedProducer seam can carry:
// a verdict, an output pointer whose Reason the engine persists, and an error.
//
// This producer's merge critical section is the parent-side merge.
//
// A merged pull request does not make this producer redundant:
// The remote service sees only one of the two sides, so the other side's branch was never in the pull request at all.
// After a remote-side merge, the visible side reports already-up-to-date while the other side merges.
//
// A landing the pull-request resolver says goes through a pull request merges the run's open pull request on GitHub.
// That merge runs under the parent lock and before the parent-side merge; finalize_pr.go holds it.

package landingshed

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/landingqueue"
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

// parentMerger is the narrow seam Finalize holds the opened parent pair's handle behind.
// The seam lets this package's tests substitute a fake, and it adds no second public way to obtain the handle:
// production opens the pair only through `deps.OpenParentFabric`.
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

// Finalize is the ShedProducer that merges the parent branch into the task worktree and gates it.
// It then lands the task branch on the parent pair's own worktree under the parent lock.
type Finalize struct {
	deps     Deps
	resolver resolver
	// parentOpener adapts deps.OpenParentFabric's concrete *fabricengine.Fabric return type onto the parentMerger seam.
	// It is called once per Call, never at construction:
	// The pair constructor it wraps stat-checks a layout the run's own preflight may not yet have confirmed is wired.
	parentOpener func() (parentMerger, error)
	// gate is the post-merge verify gate the merged tree passes through.
	// A zero value carries no command, so struct-literal tests run without a gate.
	gate verifyGate
	// premerge clears the merge-in a previous attempt left parked.
	// A zero value runs no probe, so struct-literal tests run without it.
	premerge preMerge
	// guard holds the parent lock and tests whether the parent moved.
	// A zero value takes no lock and reads no tips, so struct-literal tests run without it.
	guard parentGuard
	// lockFreed reports that the current locked pass freed the parent lock for an agent session.
	// Call then runs the pass again.
	lockFreed bool
	// lockHeld reports that this process holds the parent lock in a lock store, so freeLock has a lock to free.
	lockHeld bool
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
// It rejects a nil OpenFabric, OpenParentFabric, Lock.Store, Lock.Owner or ReadParentTips in deps:
// each gets a distinct error, so a mis-wired producer fails at construction rather than nil-panicking at call time.
// A nil parent opener is a construction error, since this producer never creates the worktree it merges into.
//
// It builds its resolver at construction, which performs no I/O, so a mis-wired resolver fails there.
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

// assembleFinalize builds a Finalize over deps, resolver and gate, and wires the gate to report its flaky passes to it,
// so the landing texts list their failures.
// The wiring enables the gate's rerun of a test failure and the landing texts' flaky section.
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

// Call runs one Finalize iteration.
//
// Before it takes the parent lock, Finalize merges the parent's tip into the task worktree.
// The merge runs with no lock, and the gate runs under it unless a pre-verify passed.
// Under the lock Finalize merges the parent again and gates the merged tree there.
// That second merge finds a parent that did not move up to date.
// A parent already holding the task's work runs no lock-free merge.
// What lands is a tree that passed the gate on top of the parent it lands on.
//
// With a landing queue, Finalize writes the run's entry between the lock-free merge and the lock.
// A landing that needs GitHub writes no entry.
// A first pass whose entry has no outcome then waits up to landing.batch_wait_min, with no lock held.
// It waits for the other runs on its parent at Finalize or estimated to reach it within that time.
// It waits only for a run past its recipe's last review row:
// a review row's length tells nothing of one run's progress.
// The wait lets them land in one batch.
// A run overdue in its current row by more than that time is not waited for.
// A first pass whose pre-verify passed waits for no batch: it leads only the runs already queued.
// While another run holds the lock, the run first pre-verifies with no lock held:
// it gates the tree the lock-free merge left, and a failure runs the merge fixer then.
// A fixer change sends the run back to the lock-free merge.
// A pre-verify whose gate failed with no failed run is dropped, and the run waits for the lock with no pass.
// A run whose pre-verify stands under the lock leads a batch only while other runs wait, else it lands with no gate.
// Under the lock it finishes the records an earlier move left, prunes dead unheld entries and acts on its own entry.
// A run whose work the parent holds merges nothing and records its own landing commit.
// A run whose outcome is a conflict merges with the lock freed first.
// Any other run leads a batch of the queued runs or lands alone.
// A run that joins the queue while the leader's gate is young stops that gate, and the leader takes it into its batch.
// A run the holder's batch gates, or its young gate can still take, runs no pre-verify.
// A run whose attempt record holds a fixer change joins no batch.
// Such a run leads one only once this pass's pre-verify passed at its task head.
// Before a fixer or fix review, an entry with no outcome gets the failed one, so no leader takes the run meanwhile.
// A merge under the lock that would need a conflict session frees the lock and merges unlocked first.
// A Done removes the entry.
//
// A task worktree left detached with uncommitted paths or no detach marker is Stuck before anything moves.
// After each lock-free merge, a change with a lym directory path off the anchor, or an unapproved autorun file, halts.
//
// Finalize takes the parent lock before anything that moves the parent, and releases it on every way out.
// A paused lock wait or an unreadable lock record is a halting Stuck.
// A landing that reaches Done, a Stuck and an error all free the lock.
// Finalize runs the owner checks before its lock-free merge, and again under that lock.
// A run whose origin has ended or stopped is Stuck.
// A run or parent that another machine owns and a failed owner read halt.
// An unreachable origin is a transient error, so the driver waits it out and the landing goes on once origin answers.
// A parent already holding the task's work skips the owner checks, and an unreachable origin then proceeds.
// Finalize then opens the parent pair and syncs it.
// A pair that is missing, dirty or mid-merge is Stuck with a way forward before any merge.
// A parent that cannot be fast-forwarded to its upstream is Stuck the same way.
// Finalize then merges the parent branch into the task worktree through its resolver.
// The resolver resolves a conflict with the conflict session.
// A directory the merge-in deleted can keep files that only the deleted ignore rules ignored;
// Finalize removes those before it checks the tree clean.
// Finalize gates the merged tree whether the merge conflicted or was large.
// The `landing` gate judges the merged tree, and a failing gate runs the merge fixer in finalize mode.
// A fixer change over the caps is settled in place by the fix review and the fixer.
// Finalize never sends the run back to an earlier row.
// The lock is freed before the fixer or a fix review starts.
// Once their change is let through, Finalize runs its passes again, the lock-free merge first.
// It then takes the lock again at the front of the queue,
// and it runs every step under the lock again, from the pull-request step on.
// A Finalize resumed with such a change already let through starts at the front too.
// After a merge-in-required error from the parent-side merge, Finalize re-runs the merge and its gate once.
// It does so under the same lock, so a code-side parent commit that arrived in between is merged, gated and landed.
//
// Immediately before each landing attempt, Finalize re-reads the parent lock record,
// so a lock that something released lands nothing and is a halting Stuck.
// The re-read and the landing are not atomic: a release between them is caught only by the parent push's rejection.
// Every local landing leaves one commit on the parent that carries the run's landing trailer.
// The landing commit carries the change description.
// A failure of the run's own gate that passed when run once more on the same head is then listed as flaky.
// Both the landing commit and the GitHub merge's body list it.
// After a blank line it carries the credit block, when the config yields one.
//
// A landing that needs GitHub never merges there while the parent branch still owes the push of an earlier landing.
// An owed push is a transient error, so the driver waits it out, and a refused one halts naming its way forward.
// A landing whose need shows without asking GitHub is checked before the lock,
// and every landing that merges on GitHub is checked again under it.
// A local landing is never checked: it lands on top of the owed one.
//
// Right after the lock, Finalize follows the pull-request resolver, which asks GitHub's rules for the parent branch.
// A no closes a recorded open pull request, drops the record and lands locally.
// A rules read that fails for a reason other than a transient or token one halts when a pull request is recorded.
// Such a failed read closes nothing.
// A yes needs the recorded pull request and halts without one.
// A yes halts on a recorded pull request closed without the operator's ending, unless the landing takes it at once.
// That landing reopens a closed pull request only after the owner checks, just before the merge.
// A closed pull request whose record carries the operator's ending is reopened and merged on GitHub like an open one,
// and a merged one lands through the already-landed path.
// An open pull request is merged on GitHub just before the parent-side merge.
// The merge takes the pushed task head as its expected head.
// Then the parent pair is fast-forwarded to that merge,
// so the parent-side merge finds the parent holding the task's work.
// A landing whose beam.pull_request is trail needs no record:
// Finalize opens the pull request itself at that point and squash-merges it with no review.
// A no marked TrueMerge never squashes the parent-side merge,
// so the parent's history keeps the task branch's merge commits.
//
// Finalize pushes nothing itself.
// It records the landing on the parent branch, whose pusher pushes it and marks the board task done, and returns Done.
// With pushes off it commits the run's records, marks the board task done itself and records no landing.
//
// Finalize is idempotent over an already-landed parent.
// Such a parent already contains the task's changes:
// an operator squash-merged the task on the remote, or an earlier Finalize landed and failed later.
// The empty squash is classified as already-up-to-date, so `Fabric.Merge` commits nothing and returns no error.
// Finalize then proceeds as for a fresh landing:
// the landing is recorded again with the parent's head, and the verdict is Done.
func (fz *Finalize) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := entryErr(ctx, finalizeName); err != nil {
		return "", shedengine.OutputPointer{}, err
	}

	// Step 1a: parse the final-summary artifact before any commit, any catch-up merge-in, or any parent-side mutation,
	// so a missing or malformed artifact returns an error and the run never half-lands.
	// The error is never Stuck, and the run never falls back silently to an unset `MergeOptions.Message`;
	// the composed message below is the conclude-commit message.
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

	// Step 1b: commit the product's own status file,
	// so the pair carries no tracked modification when the merge guard below runs.
	// This must happen inside Call rather than once at bootstrap: Shed rewrites that file on every transition.
	// That includes the persist a resumed run makes immediately before calling this producer,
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
	// Both run again each time a fixer or fix review ran with the lock freed.
	// Each later pass queues at the front, and so does a run resumed after its fixer.
	front, err := fz.returningFromFixer()
	if err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	// A parent that moves during the gather makes the run lead, and it then lands with no gather wait.
	at, again := landingcore.StepStart, false
	for {
		step := landingcore.NextPassStep(landingcore.PassFacts{Last: at, Front: front, Again: again, PreVerified: fz.preVerified.taskHead != ""})
		var end *ending
		switch step {
		case landingcore.StepMergeUnlocked:
			front = front || at != landingcore.StepStart
			end = fz.mergeUnlocked(ctx, front)
		case landingcore.StepChangeStop:
			end = fz.changeStop(ctx)
		case landingcore.StepJoinQueue:
			end = fz.joinQueue(ctx, *summary, credit)
		case landingcore.StepPreVerify:
			end, again = fz.preVerify(ctx)
		case landingcore.StepGather:
			end = fz.gatherBatch(ctx)
		case landingcore.StepLandUnderLock:
			end = fz.landUnderLock(ctx, front, *summary, credit)
		}
		if end != nil {
			return end.result()
		}
		at = step
	}
}

// detachedStop halts a Finalize whose task worktree is on a detached HEAD, naming the way forward.
// It returns nil for a worktree on a branch, and moves nothing either way.
// A clean detached worktree with a detach marker is restored before any row runs.
// Reaching one here is therefore a wiring error.
func (fz *Finalize) detachedStop(ctx context.Context) *ending {
	if fz.deps.DetachState == nil {
		return nil
	}
	detach, err := fz.deps.DetachState()
	if err != nil {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: read whether the task worktree is detached: %w", finalizeName, err))
	}
	switch landingcore.NextPassStep(landingcore.PassFacts{Last: landingcore.StepReadDetach, Detached: detach.Detached, DetachedDirty: len(detach.Dirty) > 0, DetachMarker: detach.Marker}) {
	case landingcore.StepMergeUnlocked:
		return nil
	case landingcore.StepHaltDetachedDirty:
		return halt(ctx, finalizeName, fmt.Sprintf("the task worktree is detached with uncommitted paths: %s; way forward: clean them in the task worktree, then `lym loom resume`", dirtyPathList(detach.Dirty)))
	case landingcore.StepHaltDetachedUnmarked:
		return halt(ctx, finalizeName, fmt.Sprintf("the task worktree is detached at %s with no detach marker; way forward: check the task branch out in the task worktree, then `lym loom resume`", detach.Commit))
	}
	return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: the task worktree is detached at %s with a detach marker, which Shed.Restore restores before any row runs", finalizeName, detach.Commit))
}

// mergeUnlocked is step 1b1: with no lock held, it merges the parent's tip into the task worktree.
// It runs the owner checks first, so a run this machine may not land ends before anything is merged into its worktree.
// A parent ahead of its upstream by owed landing tips alone is merged at its local tip, the head a landing lands on.
// A landing known to need GitHub cannot land until origin holds the owed tips.
// Such a landing is the exception and merges the upstream tip.
// A failed read of whether it needs GitHub merges the upstream tip too.
// A need that only GitHub's repository rules set is not known there, since reading them is a GitHub call.
// A parent already holding the task's work is not merged.
// A run whose queue entry is landed, on a commit the parent holds and at the current task head, is not merged either.
// A failed read of whether it holds the work halts as an owner check.
// When front is set, a lock taken to read the local parent tip is waited for at the front of the queue.
// It returns nil when the caller goes on to the parent lock, and how the call ends otherwise.
func (fz *Finalize) mergeUnlocked(ctx context.Context, front bool) *ending {
	// A landed run's work is not merged back into its branch while the task head is unchanged.
	landedOnParent := func(tipRead bool) (bool, error) {
		facts := landingcore.PassFacts{Last: landingcore.StepStartUnlockedMerge, QueueWired: fz.deps.Queue != nil, TipRead: tipRead}
		var entry landingqueue.Entry
		for {
			step := landingcore.NextPassStep(facts)
			switch step {
			case landingcore.StepReadEntry:
				read, found, err := fz.deps.Queue.Read(fz.deps.Slug)
				if err != nil {
					return false, err
				}
				entry, facts.EntryLanded = read, found && read.Outcome == landingqueue.OutcomeLanded
			case landingcore.StepReadTaskHead:
				head, err := fz.deps.TaskHead()
				if err != nil {
					return false, err
				}
				facts.TaskHeadIsEntry = head == entry.TaskHead
			case landingcore.StepReadEntryOnParent:
				onParent, err := fz.deps.IsAncestor(entry.Commit, "refs/heads/"+fz.deps.ParentBranch)
				if err != nil {
					return false, err
				}
				facts.OnParent = onParent
			default:
				return step == landingcore.StepSkipUnlockedMerge, nil
			}
			facts.Last = step
		}
	}
	landed, err := landedOnParent(false)
	if err != nil {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: read whether the run already landed: %w", finalizeName, err))
	}
	if landed {
		return nil
	}

	held, err := fz.parentHoldsWork()
	if err != nil {
		return halt(ctx, finalizeName, ownerHoldsReadReason(err))
	}
	if landingcore.NextPassStep(landingcore.PassFacts{Last: landingcore.StepReadHeld, Held: held}) == landingcore.StepSkipUnlockedMerge {
		return nil
	}
	// The pre-push check leaves a run at this row alone,
	// so the owners are judged before any commit the merge or a fixer makes.
	if end := fz.ownerChecks(ctx, held); end != nil {
		return end
	}
	fz.readConfigBeforeMerge()
	needsGitHub, readErr := fz.needsGitHubOnDisk()
	takeOwedLocal := landingcore.NextPassStep(landingcore.PassFacts{Last: landingcore.StepReadNeedsGitHub, NeedsGitHub: needsGitHub, NeedsGitHubFailed: readErr != nil}) == landingcore.StepMergeTipTakingOwed
	tip, lockReason, err := parentMergeTip(ctx, fz.deps, fz.guard, finalizeName, front, takeOwedLocal)
	// This is the call's first fetch of the parent, so an unreachable origin is waited out from here.
	transport := err != nil && shedtransient.Class(err) == shedengine.TransientGitTransport
	if landingcore.NextPassStep(landingcore.PassFacts{Last: landingcore.StepReadMergeTip, TransportError: transport}) == landingcore.StepMarkTransient {
		err = shedengine.MarkTransient(shedengine.TransientGitTransport, err)
	}
	if end := lockEnding(ctx, finalizeName, lockReason, err); end != nil {
		return end
	}
	// The tip read under the lock finishes an earlier move's records, which can mark this run landed.
	if landed, err = landedOnParent(true); err != nil {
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
	if landingcore.NextPassStep(landingcore.PassFacts{Last: landingcore.StepReadAttempts, AttemptsRead: err == nil && reason == ""}) == landingcore.StepRebaseBaseline {
		_, err = fz.rebaseAfterParentMerge(rec)
	}
	if err != nil {
		return fail(ctx, finalizeName, err)
	}
	return nil
}

// returningFromFixer reports whether the row's attempt record shows a fixer's change already let through.
// Such a run is coming back from its fixer, and it queues at the front.
// A record that does not decode reads as no, and the gate then halts naming it.
func (fz *Finalize) returningFromFixer() (bool, error) {
	rec, reason, err := fz.readAttempts(FixerAttemptsPath(fz.deps.RecordsDir, finalizeName))
	if err != nil {
		return false, err
	}
	return reason == "" && rec.Judged != "", nil
}

// landUnderLock runs one pass of the steps from the parent lock to the landing.
// It takes the lock, at the front of the queue when front is set, and releases it on every way out.
// A landing that merges on GitHub ends before that merge while the parent branch owes a push.
// One known to need GitHub before the lock ends without taking it.
// A run whose queue entry has no outcome leads a batch of the queued runs when one holds more than itself.
// So does a run whose fixer change this pass's pre-verify passed at the task head.
// A run whose pre-verify still stands leads one only while another live run with no outcome waits.
// It lands alone otherwise, as does a landing that has anything to do with a pull request.
// summary and credit compose the GitHub merge's title and message and the landing commit's message once the gate passed.
// It returns nil when the pass freed the lock for a fixer or fix review whose change was let through.
// On nil the caller runs the passes again.
// Otherwise it returns how the call ends.
func (fz *Finalize) landUnderLock(ctx context.Context, front bool, summary summaryparser.Summary, credit string) *ending {
	fz.lockFreed, fz.join = false, joinState{}

	// A landing already known to need GitHub waits for the parent's push without holding the lock.
	if landingcore.NextPassStep(landingcore.PassFacts{Last: landingcore.StepStartLock, PushStateWired: fz.deps.ParentPushState != nil}) == landingcore.StepReadNeedsGitHubForPush {
		// A failed read answers false here, since the decision under the lock makes the same read and ends the call on it.
		needsGitHub, _ := fz.needsGitHubOnDisk()
		if landingcore.NextPassStep(landingcore.PassFacts{Last: landingcore.StepReadNeedsGitHubForPush, NeedsGitHub: needsGitHub}) == landingcore.StepWaitParentPush {
			if end := fz.parentPushBlocks(ctx); end != nil {
				return end
			}
		}
	}

	// Step 1b2: take the parent lock before anything moves the parent.
	// The lock is released on every way out of this pass.
	// A lock a dead Finalize left is taken over by the acquire:
	// the lock store grants a record whose owner process no longer lives.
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
	// The decision follows the resolver that `PR-Review` follows.
	landing, end := fz.pullRequestLanding(ctx)
	if end != nil {
		return end
	}
	// Inside a tent a landing through GitHub halts here, before the landing gate whose work the host-shell rerun repeats.
	// A landing another run recorded while this one waited for the lock is seen here.
	route := landingcore.NextPassStep(landingcore.PassFacts{Last: landingcore.StepPullRequestLanding, GitHubLanding: landing.merge})
	if route == landingcore.StepTentedHalt {
		if end := tentedHalt(ctx, fz.deps, finalizeName, LandingStopPrefix); end != nil {
			return end
		}
		if end := fz.parentPushBlocks(ctx); end != nil {
			return end
		}
	}

	// Step 1b2c: a landing that does not go through GitHub acts on the run's queue entry.
	action := queueOff
	if route == landingcore.StepActOnEntry {
		if action, end = fz.actOnOutcome(ctx); end != nil {
			return end
		}
		switch landingcore.NextPassStep(landingcore.PassFacts{Last: landingcore.StepActOnEntry, EntryHeld: action == queueHeld, EntryMergeFirst: action == queueMergeFirst, MergedForConflict: fz.mergedForConflict, LockHeld: fz.lockHeld}) {
		case landingcore.StepLandHeld:
			end := fz.landHeld(ctx, fz.configChangeNotice())
			if end.err == nil && end.outcome == shedengine.Done && landing.dropBeamRecord {
				fz.dropBeamRecord()
			}
			return end
		case landingcore.StepFreeForConflict:
			fz.mergedForConflict = true
			fz.freeLock()
			return nil
		}
	}

	// Whether the parent already holds the task's work is read for the owner checks.
	// It is read again after them for the land check and the sync.
	// The owner checks' run-scope reconcile can fast-forward the task branch.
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

		for at := landingcore.StepGatedTree; ; {
			step := landingcore.NextPassStep(landingcore.PassFacts{Last: at, GitHubLanding: landing.merge, Retried: retried})
			if step == landingcore.StepMergeParentSide {
				break
			}
			var end *ending
			switch step {
			// Step 2b: commit the parent pair's own run records,
			// so a sibling run's uncommitted status record does not trip the parent-side merge guard.
			case landingcore.StepCommitParentRecords:
				end = fz.commitParentRecords(ctx)
			// Step 5: re-check the lock immediately before the landing, so a release since the acquire lands nothing.
			case landingcore.StepRecheckLock:
				end = fz.recheckLock(ctx)
			// Step 5b: a landing through an open pull request merges it on GitHub first, once,
			// so the parent-side merge below finds the parent holding the task's work.
			case landingcore.StepMergeOnGitHub:
				end = fz.mergeOnGitHub(ctx, parentHandle, landing, title, body)
			}
			if end != nil {
				return end
			}
			at = step
		}

		// Step 6: the parent-side merge, this producer's own merge critical section.
		// `MergeOptions.Message` is set whether or not `Config.Squash` is true.
		// It is the conclude-commit message for both merge shapes.
		// Gating it on Squash would leave the non-squash landing commit with an unset message.
		// A merge that does not squash never fast-forwards, so it leaves a commit that carries the landing message.
		squash := landingcore.ParentMergeOutcome(landingcore.ParentMergeFacts{ConfigSquash: fz.deps.Config.Squash, AtOnce: landing.atOnce, TrueMerge: landing.trueMerge}).Squash
		mergeOpts := fabriclayout.MergeOptions{Squash: squash, NoFastForward: true, Message: landingMessage}
		mergeResult, mergeErr := parentHandle.Merge(fz.deps.TaskBranch, mergeOpts)
		var mergeInRequired *fabricengine.ErrMergeInRequired
		var guardErr *fabricengine.MergeGuardError
		choice := landingcore.ParentMergeOutcome(landingcore.ParentMergeFacts{
			Last:            landingcore.StepMergeParentSide,
			MergeError:      mergeErr,
			MergeInRequired: errors.As(mergeErr, &mergeInRequired),
			Retried:         retried,
			GuardDirty:      errors.As(mergeErr, &guardErr) && guardErr.WorktreeDirty(),
		})
		if choice.Next == landingcore.StepSettleLanding {
			// The landing has happened on the local parent, and its push is handed to the parent's pusher.
			// A beam's spent pull request record is dropped once that hand-off answers Done.
			// The parent's head right after the merge goes to both landing records.
			// On a pass whose merge commits, it is the run's own landing commit.
			landed, headErr := parentHandle.HeadSHA()
			made := ""
			if landingcore.ParentMergeOutcome(landingcore.ParentMergeFacts{Last: landingcore.StepReadLandedHead, UpToDate: mergeResult.AlreadyUpToDate, HeadFailed: headErr != nil}).MadeCommit {
				made = landed
			}
			if err := fz.settleLanding(made); err != nil {
				return fz.keptRecordFailure(ctx, "keep the landing commit", err)
			}
			fz.recordLanding(landed, fz.parentHeadMerged, headErr)
			end := fz.pushParent(ctx, landed, headErr, notice)
			if end.err == nil && end.outcome == shedengine.Done && landing.dropBeamRecord {
				fz.dropBeamRecord()
			}
			return end
		}
		// Steps 6-7: a guard error carrying the dirty-worktree reason is recognized by its accessor, not a matched string.
		// The error is surfaced verbatim: never stash, never reset, never retry.
		switch choice.Next {
		case landingcore.StepRetryMerge:
			retried = true
			continue
		case landingcore.StepReasonDirtyParent:
			return stuck(ctx, finalizeName, fz.dirtyParentReason(parentHandle, guardErr))
		}
		return stuck(ctx, finalizeName, choice.Stop.Reason, "error", mergeErr)
	}
}

// freeLock frees the parent lock before an agent session that works on the task worktree alone.
// This lets other runs land on the parent meanwhile.
// The run then runs its passes again and takes the lock again at the front of the queue.
// A Finalize that holds no lock, as with no lock store, frees nothing; it goes on in the same pass.
func (fz *Finalize) freeLock() {
	if !fz.lockHeld {
		return
	}
	fz.guard.release(finalizeName)
	fz.lockHeld, fz.lockFreed = false, true
	logger.Info("landingshed: freed the parent lock for an agent session; the run takes it again after", "producer", finalizeName, "branch", fz.deps.ParentBranch)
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
// The changes and their base are read before the call's first merge of the parent, the parent values again here.
// A file the parent came to hold, a comments-only change and a key the parent already holds are not named.
// The keys left out as a worktree's own setting are beam.autonomy, beam.orch_wake_batched and beam.report_batch_min.
// Also left out are any beam.autonomy_cells entry and the beam.triage_, beam.piecer and beam.answerer keys.
// A beam's landing also leaves out beam.account and beam.task_account, which a new beam drops before its first mark.
// Finalize never carries those files, so the notice tells the orchestrator to re-apply each change meant for the parent.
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
	facts := landingcore.ConfigNoticeFacts{
		TaskBranch:   fz.deps.TaskBranch,
		ParentBranch: fz.deps.ParentBranch,
		ReadError:    err,
		BeamLanding:  fz.deps.PullRequest.BeamRecord != nil,
		BeamModule:   beamsetting.Module,
		OwnKeys:      []string{beamsetting.AutonomyKey, beamsetting.TriageCadenceKey, beamsetting.TriageTypesKey, beamsetting.TriageQuietMinKey, beamsetting.TriageBatchMinKey, beamsetting.TriageBatchCountKey, beamsetting.OrchWakeBatchedKey, beamsetting.ReportBatchMinKey, beamsetting.PiecerKey, beamsetting.PiecerTimeoutMinKey, beamsetting.TriageAgentKey, beamsetting.TriageAgentTimeoutMinKey, beamsetting.AnswererKey, beamsetting.AnswererTimeoutMinKey},
		AccountKeys:  []string{beamsetting.AccountKey, beamsetting.TaskAccountKey},
		CellsKey:     beamsetting.AutonomyCellsKey,
		Absent:       configengine.AbsentValue,
	}
	if err != nil {
		logger.Warn("landingshed: read config changes failed", "producer", finalizeName, "cause", err)
		return landingcore.ConfigChangeNotice(facts)
	}

	for _, file := range changes.Files {
		now, differs := current.Contents[file]
		if !differs {
			continue
		}
		contents := changes.Contents[file]
		contents.Parent = now.Parent
		keys, err := configengine.ChangedKeys(contents.Base, contents.Tip, contents.Parent)
		if err != nil {
			logger.Warn("landingshed: compare config keys failed", "producer", finalizeName, "file", file, "cause", err)
		}
		compared := landingcore.ConfigFile{Path: file, CompareError: err}
		for _, key := range keys {
			compared.Keys = append(compared.Keys, landingcore.ConfigKey(key))
		}
		facts.Files = append(facts.Files, compared)
	}
	return landingcore.ConfigChangeNotice(facts)
}

// recordLandedSize hands `Deps.RecordLandedSize` base, where the landed diff starts, and the landing commit.
// With no base it records nothing, which is logged at Info;
// a failed record is logged at Warn and never changes the verdict.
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
// A failed read is logged at Warn and keeps no head, so the landed size goes unrecorded.
func (fz *Finalize) keepParentHead(parentHandle parentMerger) {
	head, err := parentHandle.HeadSHA()
	if err != nil {
		logger.Warn("landingshed: read the parent head before the merge-in failed", "producer", finalizeName, "cause", err)
		head = ""
	}
	fz.parentHeadMerged = head
}

// recheckLock re-reads the parent lock record immediately before a landing attempt.
// It returns nil when the record still names this run, so the landing proceeds.
// Otherwise it ends the call:
// a halting Stuck for a release or an unreadable record, an error for an infrastructure fault.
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
// Its call is narrowed only where the merge-in and the change allow;
// otherwise it runs every tier of its key over the whole tree.
// A merge-in that brought no parent commits onto the head the pass's pre-verify passed runs no gate.
// A failing gate writes the landing failure record, and a verify that writes none, a passing one included, removes it.
// The fixer and the fix review run with the parent lock freed.
//
// A failing gate spawns the fixer while the entry has attempts left under landing.finalize_fix_attempts.
// The attempts are read from the attempt record under the row's entry.
// A gate whose result is a runner crash, a lost prebuilt binary or another stop that judged no code;
// it halts with the gate's LandingStopPrefix reason, spawning no fixer and spending no attempt.
// So does a gate failing only on test package budgets or counts, and one that failed with no failed run.
// A lock-free gate that failed with no failed run is the exception: it returns nil, with no halt and no fixer.
// A pass after the lock was taken again spends from the same attempts,
// so a second failed verify never grants a fresh cap.
// The fixer's whole change is judged against the size and kind caps from the entry's Baseline.
// That is the HEAD before the fixer's first turn, so turns that each stay under the cap but sum past it are over it.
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
// An unusable turn and an attempt record that does not decode each halt with LandingStopPrefix;
// a failed spawn is an error that spends no attempt.
// It returns nil when the tree passed and its change is settled, and the caller proceeds.
// It returns nil too, with no fixer or fix review run, when a lock holder's batch landed the run during a lock-free gate.
// So it does when a run joining the batch stopped the gate, which the pass's join state then says.
func (fz *Finalize) gateAndFix(ctx context.Context) *ending {
	attemptsPath := FixerAttemptsPath(fz.deps.RecordsDir, finalizeName)
	rec, reason, err := fz.readAttempts(attemptsPath)
	if err != nil {
		return fail(ctx, finalizeName, err)
	}
	if landingcore.NextFixStep(landingcore.FixFacts{Last: landingcore.FixReadRecord, Undecodable: reason != ""}) == landingcore.FixHaltRecord {
		return landingHalt(ctx, finalizeName, HaltAttemptRecord, reason)
	}
	step := landingcore.NextFixStep(landingcore.FixFacts{Last: landingcore.FixReadRecord, ReviewCapped: rec.Halt == fixerHaltReviewCapped, Accepted: rec.AcceptedHead != ""})
	if step != landingcore.FixGate {
		rec.Halt = ""
		if step == landingcore.FixClearReviews {
			rec.ReviewRounds, rec.FixReview, rec.Findings = 0, "", nil
		}
		if err := WriteFixerAttempts(attemptsPath, rec); err != nil {
			return fail(ctx, finalizeName, err)
		}
	}
	if rec, err = fz.rebaseAfterParentMerge(rec); err != nil {
		return fail(ctx, finalizeName, err)
	}

	gateReason, halting, gateResult, err := fz.checkGate(ctx, fz.narrowedGate())
	if err != nil {
		return fail(ctx, finalizeName, err)
	}
	facts := landingcore.FixFacts{
		Last:               landingcore.FixGate,
		Joined:             fz.join.joined,
		Halting:            halting,
		GatePassed:         gateReason == "",
		Spent:              rec.Spent,
		Cap:                fz.deps.Config.FinalizeFixAttempts,
		PendingReview:      rec.FixReview != "",
		Judged:             rec.Judged != "",
		ChargedSinceJudged: rec.Spent != rec.JudgedSpent,
	}
	if end := fz.gateStop(ctx, halting, gateReason, gateResult); end != nil || fz.preVerifyDropped {
		return end
	}
	step = landingcore.NextFixStep(facts)
	if step == landingcore.FixCleanTree {
		fz.gate.clearFailure()
		reason, err = fz.gate.clean(finalizeName, "after the verify")
		if end := gateEnding(ctx, finalizeName, reason, err); end != nil {
			return end
		}
		facts.Last = landingcore.FixCleanTree
		step = landingcore.NextFixStep(facts)
	}

	switch step {
	case landingcore.FixStandDown:
		return nil
	case landingcore.FixJudge:
		return fz.judgeFixerChange(ctx, rec)
	case landingcore.FixEndSpent, landingcore.FixEndSpentRepaired:
		gate := spentGateOf(gateResult, gateReason)
		gate.repairedEarlier = step == landingcore.FixEndSpentRepaired
		return fz.endSpent(ctx, rec, gate)
	}
	return fz.runFixer(ctx, rec)
}

// rebaseAfterParentMerge moves the entry's Baseline to the task head.
// It does so when this pass's merge brought parent commits onto the head the fixer's change was last let through at.
// This keeps the parent's commits from counting as the fixer's change,
// and a fixer change after the merge is judged from that head.
// Any other record comes back as it is.
func (fz *Finalize) rebaseAfterParentMerge(rec FixerAttempts) (FixerAttempts, error) {
	if landingcore.NextPassStep(landingcore.PassFacts{Last: landingcore.StepRebaseBaseline, Judged: rec.Judged != ""}) != landingcore.StepReadMergeRecord {
		return rec, nil
	}
	merge, found, err := ReadMergeRecord(fz.deps.MergeRecordPath)
	if err != nil {
		return rec, fmt.Errorf("landingshed: %s: read the merge record: %w", finalizeName, err)
	}
	facts := landingcore.PassFacts{Last: landingcore.StepReadMergeRecord, MergeFound: found, MergeUpToDate: merge.UpToDate, MergeAtJudged: merge.TaskHead == rec.Judged}
	if landingcore.NextPassStep(facts) != landingcore.StepMoveBaseline {
		return rec, nil
	}
	head, err := fz.deps.TaskHead()
	if err != nil {
		return rec, fmt.Errorf("landingshed: %s: read the task head: %w", finalizeName, err)
	}
	rec.Baseline, rec.Judged, rec.FixerHead = head, head, ""
	return rec, WriteFixerAttempts(FixerAttemptsPath(fz.deps.RecordsDir, finalizeName), rec)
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
// It maps how the run ended onto the call's ending.
// The first spawn writes the HEAD before its first turn as the record's Baseline, which every resume of the entry keeps.
// A fixer spawned on a fix review's findings reads that review's report, which the record names.
// A fixed end clears the pending findings and is judged against the caps;
// a spent end ends as a spent cap, and every other end halts with its reason.
// A run a lock holder's batch landed during the pre-verify's gate runs no fixer, and it returns nil.
func (fz *Finalize) runFixer(ctx context.Context, rec FixerAttempts) *ending {
	if landingcore.NextFixStep(landingcore.FixFacts{Last: landingcore.FixRun, Landed: fz.landedWhilePreVerifying()}) == landingcore.FixStandDown {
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
	if landingcore.NextFixStep(landingcore.FixFacts{Last: landingcore.FixSpawn, NoBaseline: rec.Baseline == ""}) == landingcore.FixReadBaseline {
		head, err := fz.deps.TaskHead()
		if err != nil {
			return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: read the task head: %w", finalizeName, err))
		}
		rec.Baseline = head
	}
	outcome, updated, err := newFixerRun(fz.deps, finalizeName, fz.gate).run(ctx, FixerModeFinalize, rec, fz.deps.Config.FinalizeFixAttempts, mergeRecord.MergedTip)
	if err != nil {
		return fail(ctx, finalizeName, err)
	}
	step := landingcore.NextFixStep(landingcore.FixFacts{
		Last:          landingcore.FixRan,
		Fixed:         outcome.end == fixerEndFixed,
		TurnsSpent:    outcome.end == fixerEndSpent,
		PendingReview: updated.FixReview != "",
	})
	switch step {
	case landingcore.FixDropFindings, landingcore.FixJudge:
		fz.gate.clearFailure()
		if step == landingcore.FixDropFindings {
			updated.FixReview = ""
			if err := WriteFixerAttempts(FixerAttemptsPath(fz.deps.RecordsDir, finalizeName), updated); err != nil {
				return fail(ctx, finalizeName, err)
			}
		}
		return fz.judgeFixerChange(ctx, updated)
	case landingcore.FixEndSpent:
		return fz.endSpent(ctx, updated, outcome.spent)
	}
	return outcome.haltRow(ctx, finalizeName, fz.deps.EscalateJudgedFirst)
}

// mergeParent merges the parent branch into the task worktree, and judges the merge.
// A non-empty tip is the parent commit merged in place of the local parent branch's tip.
// It clears a parked merge-in, checks the tree clean and merges.
// The merge goes through the resolver, which resolves a conflict with the conflict session.
// The task head is kept in the base file before the merge,
// and the ignored leftovers measured from it are removed before each clean check,
// so a pass stopped after the merge leaves the next one its base.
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
	resolved := landingcore.ParentMergeOutcome(landingcore.ParentMergeFacts{Last: landingcore.StepResolveMergeIn, ResolverStuck: merge.Outcome == mergeresolve.OutcomeStuck, ResolverReason: merge.Reason})
	if end := stopEnding(ctx, finalizeName, resolved.Stop); end != nil {
		return end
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
	if landingcore.ParentMergeOutcome(landingcore.ParentMergeFacts{Last: landingcore.StepJudgedMergeIn, UpToDate: merge.AlreadyUpToDate}).Next == landingcore.StepReadMergeCommit {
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
// It returns nil when the caller goes on to its clean check.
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
	facts := landingcore.PassFacts{
		Last:            landingcore.StepJudgeMerge,
		UpToDate:        upToDate,
		PathsWired:      fz.deps.ChangedPaths != nil,
		TaskBaseKnown:   before.taskBase != "",
		ParentFromKnown: parentFrom != "",
		ParentUnchanged: parentFrom == tip,
	}
	if landingcore.NextPassStep(facts) != landingcore.StepReadOverlapHeld {
		return tip, Overlap{}, nil
	}
	held, err := fz.parentHoldsWork()
	if err != nil {
		return "", Overlap{}, fmt.Errorf("landingshed: %s: read whether the parent branch already holds the task's work: %w", finalizeName, err)
	}
	if landingcore.NextPassStep(landingcore.PassFacts{Last: landingcore.StepReadOverlapHeld, Held: held}) != landingcore.StepReadOverlapPaths {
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
// It returns nil when the records are committed;
// a failed commit ends the call with a Stuck verdict naming the parent pair's run records.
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
