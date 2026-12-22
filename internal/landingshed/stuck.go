// stuck.go holds the ending every landing step returns and the helpers that build it.
// It also reads the origin reconcile and acts on its verdict.
// The engine persists a producer's Reason as the blocked error when the row has no `OnStuck` target,
// and every landingshed row has none; the logged warning stays in the trace after that error is overwritten.

package landingshed

import (
	"context"
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/logger"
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

// halt ends producer's call like stuck, and blocks the run at the producer's own row whatever the row's on_stuck route.
func halt(ctx context.Context, producer, reason string) *ending {
	end := stuck(ctx, producer, reason)
	end.out.Halt = end.err == nil
	return end
}

// landingHalt ends producer's call like halt, naming kind as the halt kind the run's status records beside reason.
// An empty kind halts with none.
func landingHalt(ctx context.Context, producer string, kind HaltKind, reason string) *ending {
	end := halt(ctx, producer, reason)
	if end.out.Halt {
		end.out.HaltKind = string(kind)
	}
	return end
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

// stopEnding maps a rule's answer onto producer's ending, and returns nil for one that ends nothing.
func stopEnding(ctx context.Context, producer string, s landingcore.Stop) *ending {
	switch s.Kind {
	case landingcore.StopHalt:
		return landingHalt(ctx, producer, HaltKind(s.HaltKind), s.Reason)
	case landingcore.StopStuck:
		return stuck(ctx, producer, s.Reason)
	case landingcore.StopTransient:
		return fail(ctx, producer, shedengine.MarkTransient(shedengine.TransientGitTransport, errors.New(s.Reason)))
	case landingcore.StopFail:
		return fail(ctx, producer, errors.New(s.Reason))
	}
	return nil
}

// reconcileVerdict runs the run-scope origin reconcile and maps the run's own entry onto the producer's ending.
// It returns nil when the run is active, when no reconcile is wired, or when origin was unreachable.
// An unreachable origin logs one Warn; the run is not judged against it, so the row fails on its own remote steps.
// An ended entry gives a halting Stuck naming the landing or the board removal.
// Its way forward is the end of the run from the prime.
// A stopped entry gives a Stuck naming the branch, its state and its way forward, then the row's re-entry.
// A cancellation or a reconcile error ends the call as an error.
// Each entry of the report's mutation record is logged at Info, since a row has no envelope to carry it.
// followUp, when non-nil, ends a stopped reason whose way forward names the pair's removal.
func reconcileVerdict(ctx context.Context, producer string, reconcile func() (fabriclayout.OriginReport, error), followUp func() string) *ending {
	facts := landingcore.ReconcileFacts{Wired: reconcile != nil}
	if landingcore.ReconcileStop(facts).Next != landingcore.StepRunReconcile {
		return nil
	}
	report, err := reconcileReport(ctx, producer, reconcile)
	if err != nil {
		return &ending{err: err}
	}
	facts.Last, facts.Unreachable = landingcore.StepRunReconcile, report.Unreachable
	if landingcore.ReconcileStop(facts).Next == landingcore.StepWarnOriginUnreachable {
		logger.Warn("landingshed: origin was unreachable, proceeding without judging the run against it", "producer", producer)
		return nil
	}
	return reportVerdict(ctx, producer, report, followUp)
}

// reconcileReport runs the run-scope origin reconcile and logs each entry of the report's mutation record at Info.
// A cancellation is returned as the cancellation error and any other failure wrapped, with the producer named.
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
// Its way forward is the end of the run from the prime.
// A stopped entry gives a Stuck naming the branch, its state and its way forward, then the row's re-entry.
// followUp, when non-nil, ends a stopped reason whose way forward names the pair's removal.
func reportVerdict(ctx context.Context, producer string, report fabriclayout.OriginReport, followUp func() string) *ending {
	return stopEnding(ctx, producer, reportStop(report, followUp))
}

// reportStop judges the entries of a reached origin's report, reading followUp where the verdict asks for it.
func reportStop(report fabriclayout.OriginReport, followUp func() string) landingcore.Stop {
	facts := landingcore.ReconcileFacts{Last: landingcore.StepRunReconcile, Wired: true, FollowUpWired: followUp != nil}
	for _, entry := range report.Entries {
		facts.Entries = append(facts.Entries, landingcore.OriginEntry{
			Ended:      entry.State == fabriclayout.EntryEnded,
			How:        entry.How,
			Stopped:    entry.State == fabriclayout.EntryStopped,
			WayForward: entry.WayForward,
		})
	}
	for _, branch := range report.Branches {
		facts.Branches = append(facts.Branches, landingcore.OriginEntry{Branch: branch.Branch, BranchState: fmt.Sprint(branch.State), WayForward: branch.WayForward})
	}
	verdict := landingcore.ReconcileStop(facts)
	if verdict.Next == landingcore.StepReadRemoveFollowUp {
		facts.Last, facts.FollowUpRead, facts.FollowUp = verdict.Next, true, followUp()
		verdict = landingcore.ReconcileStop(facts)
	}
	return verdict
}
