// stuck.go holds the ending every landing step returns and the helpers that build it.
// It also holds the reconcile mapping built on them.
// A Stuck reason is also logged as a warning, which stays in the trace after the run's blocked error is overwritten.

package landingshed

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/mergeresolve"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// ending is how a step ends a producer's call: a verdict with its output pointer, or an error.
// A step that lets the call go on returns a nil ending.
type ending struct {
	outcome shedengine.Outcome
	out     shedengine.OutputPointer
	err     error
}

// result returns the ending as a producer's Call returns it.
func (e *ending) result() (shedengine.Outcome, shedengine.OutputPointer, error) {
	return e.outcome, e.out, e.err
}

// done ends a producer's call with the Done verdict.
func done() *ending {
	return &ending{outcome: shedengine.Done}
}

// fail ends producer's call with err, or with the cancellation error when ctx is cancelled.
func fail(ctx context.Context, producer string, err error) *ending {
	if cerr := cancelErr(ctx, producer); cerr != nil {
		return &ending{err: cerr}
	}
	return &ending{err: err}
}

// stuck ends producer's call with a Stuck verdict carrying reason, after a warning that logs reason and fields.
// A cancelled ctx ends the call with the cancellation error instead.
func stuck(ctx context.Context, producer, reason string, fields ...any) *ending {
	if cerr := cancelErr(ctx, producer); cerr != nil {
		return &ending{err: cerr}
	}
	logger.Warn("landingshed: producer stuck", append([]any{"producer", producer, "reason", reason}, fields...)...)
	return &ending{outcome: shedengine.Stuck, out: shedengine.OutputPointer{Reason: reason}}
}

// halt ends producer's call with a Stuck verdict carrying reason, after a warning that logs reason,
// and blocks the run at the producer's own row whatever the row's on_stuck route.
// A cancelled ctx ends the call with the cancellation error instead.
func halt(ctx context.Context, producer, reason string) *ending {
	end := stuck(ctx, producer, reason)
	end.out.Halt = end.err == nil
	return end
}

// landingHalt ends producer's call with a Stuck verdict carrying reason, after a warning that logs reason,
// and blocks the run at the producer's own row whatever the row's on_stuck route.
// The run's status records kind as the halt kind beside reason, and an empty kind records none.
// A cancelled ctx ends the call with the cancellation error instead.
func landingHalt(ctx context.Context, producer string, kind HaltKind, reason string) *ending {
	end := halt(ctx, producer, reason)
	if end.out.Halt {
		end.out.HaltKind = string(kind)
	}
	return end
}

// mergeInEnding ends Finalize's call on merge, a merge-in of the parent that is stuck.
// A conflict handed back for a decision is a landing halt whose way forward is that decision,
// and any other cause is a Stuck with the merge's own reason.
func mergeInEnding(ctx context.Context, deps Deps, merge mergeresolve.Result) *ending {
	if !merge.HandedBack {
		return stuck(ctx, finalizeName, merge.Reason)
	}
	wayForward := "settle the conflict on the task branch, then `lym loom resume`"
	if deps.EscalateJudgedFirst {
		wayForward = "record which result holds with `lym loom decision add` in the task worktree, then `lym loom resume`, whose conflict session reads it in the decision record; when the result needs content the task worktree lacks, such as the parent branch's version of a binary file, settle the conflict on the task branch, then `lym loom resume`"
	}
	return landingHalt(ctx, finalizeName, HaltOpenConflict, LandingStopPrefix+merge.Reason+"; way forward: "+wayForward)
}

// lockEnding ends producer's call on the result of a step that takes the parent lock:
// err as an error, and a non-empty reason as a halt.
// An err that is parentlock.ErrPaused halts with reason and marks the pause that ended the wait as spent.
// It returns nil when the step passed, so the producer proceeds.
func lockEnding(ctx context.Context, producer, reason string, err error) *ending {
	switch {
	case errors.Is(err, parentlock.ErrPaused):
		end := halt(ctx, producer, reason)
		end.out.ClearPauseAfter = end.out.Halt
		return end
	case err != nil:
		return fail(ctx, producer, err)
	case reason != "":
		return halt(ctx, producer, reason)
	}
	return nil
}

// gateEnding ends producer's call on one gate step's result: err as an error, a non-empty reason as a Stuck.
// It returns nil when the step passed, so the producer proceeds.
func gateEnding(ctx context.Context, producer, reason string, err error) *ending {
	switch {
	case err != nil:
		return fail(ctx, producer, err)
	case reason != "":
		return stuck(ctx, producer, reason)
	}
	return nil
}

// reconcileVerdict runs the run-scope origin reconcile and maps the run's own entry onto the producer's ending.
// It returns nil when the run is active, when no reconcile is wired, or when origin was unreachable.
// An unreachable origin logs one Warn; the run is not judged against it.
// An ended entry gives a halting Stuck naming the landing or the board removal.
// Its way forward is the removal of the run's pair from the prime.
// A stopped entry gives a Stuck naming the branch, its state and its way forward, then the row's re-entry.
// Each entry of the report's mutation record is logged at Info.
// followUp, when non-nil, ends a reason whose way forward names the pair's removal.
func reconcileVerdict(ctx context.Context, producer string, reconcile func() (fabriclayout.OriginReport, error), followUp func() string) *ending {
	if reconcile == nil {
		return nil
	}
	report, err := reconcileReport(ctx, producer, reconcile)
	if err != nil {
		return &ending{err: err}
	}
	if report.Unreachable {
		logger.Warn("landingshed: origin was unreachable, proceeding without judging the run against it", "producer", producer)
		return nil
	}
	return reportVerdict(ctx, producer, report, followUp)
}

// reconcileReport runs the run-scope origin reconcile and logs each entry of the report's mutation record at Info.
func reconcileReport(ctx context.Context, producer string, reconcile func() (fabriclayout.OriginReport, error)) (fabriclayout.OriginReport, error) {
	report, err := reconcile()
	for _, mutation := range report.Mutations.Entries() {
		logger.Info("landingshed: origin reconcile mutation", "producer", producer, "kind", string(mutation.Kind), "target", mutation.Target, "detail", mutation.Detail)
	}
	if err != nil {
		if cerr := cancelErr(ctx, producer); cerr != nil {
			return report, cerr
		}
		return report, fmt.Errorf("landingshed: %s: origin reconcile: %w", producer, err)
	}
	return report, nil
}

// reportVerdict maps the ended and stopped entries of a reached origin's report onto the producer's ending.
// It returns nil when no entry ended or stopped, including an entry another machine owns, so the producer proceeds.
// An ended entry gives a halting Stuck naming the landing or the board removal.
// Its way forward is the removal of the run's pair from the prime.
// A stopped entry gives a Stuck naming the branch, its state and its way forward, then the row's re-entry.
// followUp, when non-nil, ends a reason whose way forward names the pair's removal.
func reportVerdict(ctx context.Context, producer string, report fabriclayout.OriginReport, followUp func() string) *ending {
	for _, entry := range report.Entries {
		switch entry.State {
		case fabriclayout.EntryEnded:
			return halt(ctx, producer, endedReason(entry, followUp))
		case fabriclayout.EntryStopped:
			return stuck(ctx, producer, stoppedReason(entry, report.Branches, followUp))
		}
	}
	return nil
}

// endedReason words the Stuck reason for the run of entry, which origin ended.
// The way forward is the removal of the run's pair from the prime, then followUp's text when it returns one.
func endedReason(entry fabriclayout.EntryOutcome, followUp func() string) string {
	ended := "its board entry was removed from the board"
	if entry.How == "done" {
		ended = "its landing is done and its board entry is done"
	}
	reason := fmt.Sprintf("origin ended this run: %s; way forward: pause the run, then run \"%s %s\" from the prime, which removes this pair and no other", ended, fabricRemoveCommand, entry.Slug)
	if followUp != nil {
		if text := followUp(); text != "" {
			reason += "; " + text
		}
	}
	return reason
}

// stoppedReason words the Stuck reason for a run whose origin judgment stopped.
// The reason names the stopping branch, its state and its way forward, then the row's re-entry.
// The stopping branch is the one whose way forward equals the entry's; without one, no branch is named.
// A way forward that names the pair's removal ends in followUp instead, when followUp returns non-empty text.
// That removal deletes the task worktree the resume runs in.
func stoppedReason(entry fabriclayout.EntryOutcome, branches []fabriclayout.BranchOutcome, followUp func() string) string {
	for _, branch := range branches {
		if branch.WayForward != "" && branch.WayForward == entry.WayForward {
			return fmt.Sprintf("origin reconcile stopped this run: branch %s is %s against origin; way forward: %s; %s", branch.Branch, branch.State, branch.WayForward, reentryAfter(branch.WayForward, followUp))
		}
	}
	return fmt.Sprintf("origin reconcile stopped this run; way forward: %s; %s", entry.WayForward, reentryAfter(entry.WayForward, followUp))
}

// resumeReentry is the step that ends a stopped reason: the resume in the task worktree.
const resumeReentry = `then run "lym loom resume" in the task worktree`

// fabricRemoveCommand is the removal a way forward names for an ended run, or for a branch only the removal clears.
const fabricRemoveCommand = "lym fabric remove"

// reentryAfter returns the step that ends a stopped reason, given that reason's way forward.
// It is followUp's text when wayForward names the pair's removal and followUp returns non-empty text;
// otherwise it is the resume.
func reentryAfter(wayForward string, followUp func() string) string {
	if followUp != nil && strings.Contains(wayForward, fabricRemoveCommand) {
		if text := followUp(); text != "" {
			return text
		}
	}
	return resumeReentry
}
