// finalize_owner.go implements the owner checks of Finalize.
// The checks let a run land only on the machine that owns it and its parent.

package landingshed

import (
	"context"
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// OwnerHaltPrefix opens the reason of every owner halt,
// so a reader of a halt note or a test tells an owner halt from any other stop.
const OwnerHaltPrefix = "owner check: "

// ownerRerun is the way forward of an owner check that could not be judged: the run's re-entry once the cause is gone.
const ownerRerun = `re-run "lym loom resume" in the task worktree`

// parentHoldsWork reports whether the parent branch already holds the task's work;
// with no seam wired it does not.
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
// A run whose pair has no batten run record reads as owned here, but its parent's owner is still read.
//
// held reports that the parent already holds the task's work, which marks a Finalize past its parent-side merge.
// Such a Finalize is judged by the reconcile's ended and stopped verdicts only.
// Neither the owner checks nor an unreachable origin keeps it from finishing.
// When held is false, an ended or stopped entry stops as the reconcile's verdict.
// A run another machine owns is handed over through Deps.HandOver, when it is wired, and halts naming the new owner.
// Otherwise it halts, as does a parent another machine owns.
func (fz *Finalize) ownerChecks(ctx context.Context, held bool) *ending {
	if held {
		// The work already reached the parent while the batten record still reads before Land;
		// a follow-up naming the cancel would release a landed entry.
		end := reconcileVerdict(ctx, finalizeName, fz.originReconcile(ctx), nil)
		if end != nil {
			if failed := fz.statusReadEnding(ctx, end.err); failed != nil {
				return failed
			}
		}
		return end
	}

	var report fabriclayout.OriginReport
	if reconcile := fz.originReconcile(ctx); reconcile != nil {
		var err error
		if report, err = reconcileReport(ctx, finalizeName, reconcile); err != nil {
			if failed := fz.statusReadEnding(ctx, err); failed != nil {
				return failed
			}
			return &ending{err: err}
		}
		if report.Unreachable {
			return fail(ctx, finalizeName, shedengine.MarkTransient(shedengine.TransientGitTransport,
				fmt.Errorf("landingshed: %s: origin was unreachable, so who owns this run could not be judged; the landing's re-step judges it once origin answers", finalizeName)))
		}
		if end := reportVerdict(ctx, finalizeName, report, fz.deps.RemoveFollowUp); end != nil {
			return end
		}
	}

	var runOwner string
	for _, entry := range report.Entries {
		if entry.State == fabriclayout.EntryOwnedElsewhere {
			runOwner = entry.Owner
			break
		}
	}

	if runOwner != "" && fz.deps.HandOver != nil {
		subject := fz.adoptSubject()
		if subject == "" {
			subject = fz.deps.Slug
		}
		return fz.handOver(ctx, runOwner, subject)
	}

	parent := ParentOwnership{Here: true}
	if fz.deps.ParentOwner != nil {
		var err error
		if parent, err = fz.deps.ParentOwner(); err != nil {
			return halt(ctx, finalizeName, OwnerHaltPrefix+fmt.Sprintf("could not read who owns the parent: %v; %s", err, ownerRerun))
		}
	}

	if runOwner == "" && parent.Here {
		return nil
	}
	return halt(ctx, finalizeName, OwnerHaltPrefix+ownerHaltReason(fz.deps.Slug, fz.adoptSubject(), runOwner, parent))
}

// originReconcile returns the run-scope origin reconcile, nil when none is wired.
// While a merged pull request is being landed, an entry stopped only by its own deleted code branch reads as active.
// GitHub can delete the branch of a pull request it merged.
func (fz *Finalize) originReconcile(ctx context.Context) func() (fabriclayout.OriginReport, error) {
	reconcile := fz.deps.Reconcile
	if reconcile == nil {
		return nil
	}
	return func() (fabriclayout.OriginReport, error) {
		report, err := reconcile()
		if err != nil {
			return report, err
		}
		for i, entry := range report.Entries {
			if entry.State != fabriclayout.EntryStopped || !stoppedByGoneCodeBranchAlone(entry.Slug, report.Branches) {
				continue
			}
			merged, err := fz.landsMergedPullRequest(ctx)
			if err != nil {
				return report, err
			}
			if merged {
				report.Entries[i].State = fabriclayout.EntryActive
			}
		}
		return report, nil
	}
}

// statusReadError is a failed GitHub read of a pull request's status.
// It names the failed call's action beside its error.
type statusReadError struct {
	action string
	err    error
}

// Error implements error.
func (e *statusReadError) Error() string {
	return fmt.Sprintf("%s: %v", e.action, e.err)
}

// Unwrap returns the failed call's error.
func (e *statusReadError) Unwrap() error {
	return e.err
}

// statusReadEnding ends Finalize's call on the failed status read err holds, as any other failed GitHub call ends it.
// It returns nil when err holds none.
func (fz *Finalize) statusReadEnding(ctx context.Context, err error) *ending {
	var failed *statusReadError
	if !errors.As(err, &failed) {
		return nil
	}
	return fz.githubFailure(ctx, failed.action, failed.err)
}

// landsMergedPullRequest reports whether the landing is of a pull request merged on GitHub.
// It marks the landing as one when GitHub reports the run's recorded pull request merged.
func (fz *Finalize) landsMergedPullRequest(ctx context.Context) (bool, error) {
	pr := fz.deps.PullRequest
	if fz.landingMergedPullRequest || pr.Mode == nil {
		return fz.landingMergedPullRequest, nil
	}
	rec, found, err := pullrequest.ReadRecord(pr.RecordPath, pr.RecordLockPath)
	if err != nil || !found {
		return false, err
	}
	origin, err := pr.Origin()
	if err != nil {
		return false, fmt.Errorf("read the origin: %w", err)
	}
	_, status, action, err := pullRequestStatus(ctx, pr, origin.URL, rec.Number)
	if err != nil {
		return false, &statusReadError{action: action, err: err}
	}
	fz.landingMergedPullRequest = status.State == pullrequest.StateMerged
	return fz.landingMergedPullRequest, nil
}

// stoppedByGoneCodeBranchAlone reports whether only the loss of its code branch on origin stops the entry slug.
// A stop on the board branch or on the prime's records branch stops every entry, so it counts for slug too.
func stoppedByGoneCodeBranchAlone(slug string, branches []fabriclayout.BranchOutcome) bool {
	gone := false
	for _, branch := range branches {
		shared := branch.Repo == fabriclayout.RepoBolt || (branch.Repo == fabriclayout.RepoRecords && branch.Prime)
		busyRecords := branch.State == fabriclayout.BranchBusy && branch.Repo != fabriclayout.RepoCode
		if !branch.State.Stops() || busyRecords || (!shared && branch.Slug != slug) {
			continue
		}
		if branch.Slug != slug || branch.Repo != fabriclayout.RepoCode || branch.State != fabriclayout.BranchGone {
			return false
		}
		gone = true
	}
	return gone
}

// adoptSubject reads what `lym adopt` takes to move the run.
// It returns the empty string when no seam is wired or the read fails.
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
// After a hand-over it returns the halt that ends the landing.
func (fz *Finalize) handOver(ctx context.Context, owner, subject string) *ending {
	err := fz.deps.HandOver(owner, subject)
	if !errors.Is(err, fabricengine.ErrHandedOver) {
		return &ending{err: fmt.Errorf("landingshed: %s: hand the run over to machine %q: %w", finalizeName, owner, err)}
	}
	return fz.handedOverHalt(ctx, err)
}

// handedOverStop reads whether another machine owns the run now and, when one does, hands the run over and halts.
// It returns nil when the landing may go on.
// An unreadable owner is returned as a transient failure, to be read again once origin answers,
// and the Finalize never goes on with the owner unread.
// Nothing is read under Deps.PushSkipped, which has no origin to read it from.
func (fz *Finalize) handedOverStop(ctx context.Context) *ending {
	if fz.deps.OwnedElsewhere == nil || fz.deps.PushSkipped {
		return nil
	}
	owner, subject, elsewhere, err := fz.deps.OwnedElsewhere()
	if err != nil {
		return &ending{err: shedengine.MarkTransient(shedengine.TransientGitTransport,
			fmt.Errorf("landingshed: %s: read who owns the run: %w; the landing's re-step reads it again once origin answers", finalizeName, err))}
	}
	if !elsewhere {
		return nil
	}
	return fz.handOver(ctx, owner, subject)
}

// handedOverHalt returns the Stuck that halts a landing whose run was handed over, naming the hand-over's error.
func (fz *Finalize) handedOverHalt(ctx context.Context, handedOver error) *ending {
	return halt(ctx, finalizeName, OwnerHaltPrefix+fmt.Sprintf("%v; the landing finishes on that machine, and nothing more is merged or pushed here", handedOver))
}

// ownerHaltReason words the reason of an owner halt for the run slug.
// subject is what `lym adopt` takes to move the run, the beam or `root`, and reads as slug when empty.
// runOwner is the machine owning the run, empty when this machine does;
// the parent is judged by parent.Here.
// Each wording names the owners at fault and the adopt commands that move them, with `root` for the prime.
func ownerHaltReason(slug, subject, runOwner string, parent ParentOwnership) string {
	if subject == "" {
		subject = slug
	}
	parentSubject, parentName := "root", "the prime"
	if parent.Slug != "" {
		parentSubject, parentName = parent.Slug, fmt.Sprintf("the parent pair %q", parent.Slug)
	}
	adoptParentHere := "lym adopt " + parentSubject
	adoptRunWithParent := fmt.Sprintf("lym adopt %s %s", parentSubject, subject)
	if parentSubject == subject {
		adoptRunWithParent = "lym adopt " + subject
	}
	adoptOnParentOwner := fmt.Sprintf(`run "lym adopt %s" on machine %q`, subject, parent.Owner)

	switch {
	case runOwner == "":
		return fmt.Sprintf(`%s is owned by machine %q, so this machine does not land on it; way forward: adopt it here with "%s", which takes the run over and runs its check, after which the run goes on by itself once the check is green, or %s`,
			parentName, parent.Owner, adoptParentHere, adoptOnParentOwner)
	case parent.Here:
		return fmt.Sprintf(`this run is owned by machine %q, so this machine does not land it; way forward: run "lym adopt %s" here`, runOwner, subject)
	default:
		return fmt.Sprintf(`this run is owned by machine %q and %s by machine %q, so this machine lands neither; way forward: %s, or run "%s" here`,
			runOwner, parentName, parent.Owner, adoptOnParentOwner, adoptRunWithParent)
	}
}
