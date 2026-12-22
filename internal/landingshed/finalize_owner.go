// finalize_owner.go implements the owner checks of Finalize.
// The checks let a run land only on the machine that owns it and its parent.

package landingshed

import (
	"context"
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// OwnerHaltPrefix opens the reason of every owner halt,
// so a reader of a halt note or a test tells an owner halt from any other stop.
const OwnerHaltPrefix = "owner check: "

// ownerRerun is the way forward of an owner check that could not be judged: the run's re-entry once the cause is gone.
const ownerRerun = `re-run "lym loom resume" in the task worktree`

// parentHoldsWork reports whether the parent branch already holds the task's work; with no seam wired it does not.
func (fz *Finalize) parentHoldsWork() (bool, error) {
	if fz.deps.ParentHoldsTaskWork == nil {
		return false, nil
	}
	return fz.deps.ParentHoldsTaskWork()
}

// ownerHoldsReadReason is the owner-check halt reason of a failed read of whether the parent holds the task's work.
func ownerHoldsReadReason(err error) string {
	return OwnerHaltPrefix + fmt.Sprintf("could not read whether the parent branch already holds the task's work: %v; %s", err, ownerRerun)
}

// ownerChecks halts a landing on a machine that does not own the run and its parent.
// It returns nil when the landing may go on.
// A run whose pair has no batten run record reads as owned here, since the reconcile judges only recorded pairs,
// but its parent's owner is still read.
//
// held reports that the parent already holds the task's work, which marks a Finalize past its parent-side merge.
// Such a Finalize is judged by the reconcile's ended and stopped verdicts only.
// Neither the owner checks nor an unreachable origin keeps it from finishing.
// Otherwise the run-scope reconcile runs.
// An error is returned, and an unreachable origin is a transient error, so the checks run again once origin answers.
// An ended or stopped entry stops as the reconcile's verdict.
// The run's owner is the owner of its `owned_elsewhere` entry,
// and the parent's owner comes from `Deps.ParentOwner`.
// A run another machine owns is handed over through Deps.HandOver, when it is wired, and halts naming the new owner.
// Otherwise it halts naming the adopt commands that move the owners, as does a parent another machine owns.
// A failed read of the parent's owner halts too.
func (fz *Finalize) ownerChecks(ctx context.Context, held bool) *ending {
	facts := fz.ownerFacts(landingcore.OwnerStart)
	facts.Held = held
	var report fabriclayout.OriginReport
	for {
		answer := landingcore.OwnerCheck(facts)
		switch answer.Step {
		case landingcore.OwnerReconcileOnly:
			// The work already reached the parent while the batten record still reads before Land;
			// a follow-up naming the cancel would release a landed entry.
			return reconcileVerdict(ctx, finalizeName, fz.deps.Reconcile, nil)
		case landingcore.OwnerReadReconcile:
			var err error
			if report, err = reconcileReport(ctx, finalizeName, fz.deps.Reconcile); err != nil {
				return &ending{err: err}
			}
			facts.Unreachable = report.Unreachable
			for _, entry := range report.Entries {
				if entry.State == fabriclayout.EntryOwnedElsewhere {
					facts.ElsewhereOwners = append(facts.ElsewhereOwners, entry.Owner)
				}
			}
		case landingcore.OwnerJudgeReconcile:
			facts.Reconcile = reportStop(report, fz.deps.RemoveFollowUp)
		case landingcore.OwnerReadParent:
			parent, err := fz.deps.ParentOwner()
			facts.ParentError, facts.ParentHere, facts.ParentSlug, facts.ParentOwner = err, parent.Here, parent.Slug, parent.Owner
		case landingcore.OwnerReadSubject:
			facts.Subject = fz.adoptSubject()
		case landingcore.OwnerHandOver:
			return fz.handOver(ctx, answer.Owner, answer.Subject)
		default:
			return stopEnding(ctx, finalizeName, answer.Stop)
		}
		facts.Last = answer.Step
	}
}

// ownerFacts returns the facts every owner choice starts from, at the start step given.
func (fz *Finalize) ownerFacts(start landingcore.OwnerStep) landingcore.OwnerFacts {
	return landingcore.OwnerFacts{
		Last:           start,
		Producer:       finalizeName,
		Prefix:         OwnerHaltPrefix,
		Rerun:          ownerRerun,
		Slug:           fz.deps.Slug,
		RootSubject:    "root",
		ReconcileWired: fz.deps.Reconcile != nil,
		ParentWired:    fz.deps.ParentOwner != nil,
		HandOverWired:  fz.deps.HandOver != nil,
		ElsewhereWired: fz.deps.OwnedElsewhere != nil,
		PushSkipped:    fz.deps.PushSkipped,
	}
}

// adoptSubject reads what `lym adopt` takes to move the run.
// It returns the empty string when no seam is wired or the read fails, so the halt names the slug.
func (fz *Finalize) adoptSubject() string {
	if fz.deps.AdoptSubject == nil {
		return ""
	}
	subject, err := fz.deps.AdoptSubject()
	if err != nil {
		logger.Warn("landingshed: read what adopt takes for the run failed; the halt names the slug", "producer", finalizeName, "cause", err)
		return ""
	}
	return subject
}

// handOver hands the run over to owner through Deps.HandOver, under a takeover entry naming owner and subject.
// It returns the halt that ends the landing; a failed hand-over is an error.
func (fz *Finalize) handOver(ctx context.Context, owner, subject string) *ending {
	err := fz.deps.HandOver(owner, subject)
	facts := fz.ownerFacts(landingcore.OwnerHandOver)
	facts.HandedOver, facts.HandOverError = errors.Is(err, fabricengine.ErrHandedOver), err
	answer := landingcore.OwnerCheck(facts)
	if answer.Step == landingcore.OwnerFailHandOver {
		return &ending{err: fmt.Errorf("landingshed: %s: hand the run over to machine %q: %w", finalizeName, owner, err)}
	}
	return stopEnding(ctx, finalizeName, answer.Stop)
}

// handedOverStop reads whether another machine owns the run now and, when one does, hands the run over and halts.
// It returns nil when the landing may go on.
// An unreadable owner is returned as a transient failure, so the driver re-steps the landing once origin answers,
// and the Finalize never goes on with the owner unread.
// Nothing is read under Deps.PushSkipped, which has no origin to read it from.
func (fz *Finalize) handedOverStop(ctx context.Context) *ending {
	facts := fz.ownerFacts(landingcore.OwnerStartHandedOver)
	var readErr error
	for {
		answer := landingcore.OwnerCheck(facts)
		switch answer.Step {
		case landingcore.OwnerGoOn:
			return nil
		case landingcore.OwnerReadElsewhere:
			facts.ElsewhereOwner, facts.Subject, facts.Elsewhere, readErr = fz.deps.OwnedElsewhere()
			facts.ElsewhereFailed = readErr != nil
		case landingcore.OwnerFailElsewhere:
			return &ending{err: shedengine.MarkTransient(shedengine.TransientGitTransport,
				fmt.Errorf("landingshed: %s: read who owns the run: %w; the landing's re-step reads it again once origin answers", finalizeName, readErr))}
		default:
			return fz.handOver(ctx, answer.Owner, answer.Subject)
		}
		facts.Last = answer.Step
	}
}
