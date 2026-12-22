// finalize_fixer.go judges the merge fixer's change for Finalize and halts the entry the fixer could not settle.

package landingshed

import (
	"context"
	"fmt"

	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/langtable"
)

// judgeFixerChange judges the fixer's change, from the record's Baseline to HEAD, against the size and kind caps.
// It returns nil when the change is let through and the landing goes on.
// An entry whose fixer never ran has no Baseline and no change, and it goes on.
// An entry whose Baseline is HEAD has no change, and it goes on with HEAD kept as Judged.
// A change within the caps goes on the same way.
// So does a change a fix review approved at this HEAD, and one the operator accepted at this HEAD.
// A change over the caps goes to the fix review, which reads only the fixer's commits,
// and each review spends one of landing.finalize_fix_review_rounds:
// an approval lets the landing go on, and the attempt record keeps the HEAD it approved,
// so a later pass at that HEAD lands without a second review;
// a rejection hands its findings to the fixer, on a fresh turn cap, and the fixer's fixed change is judged again;
// a review that gives no verdict runs again;
// a review that changed the task branch halts with LandingStopPrefix;
// and a review that does not approve on the last round halts for the operator with its open findings.
func (fz *Finalize) judgeFixerChange(ctx context.Context, rec FixerAttempts) *ending {
	if landingcore.NextFixStep(landingcore.FixFacts{Last: landingcore.FixJudge, NoBaseline: rec.Baseline == ""}) == landingcore.FixDone {
		return nil
	}
	head, err := fz.deps.TaskHead()
	if err != nil {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: read the task head: %w", finalizeName, err))
	}
	attemptsPath := FixerAttemptsPath(fz.deps.RecordsDir, finalizeName)
	letThrough := func(rec FixerAttempts) *ending {
		rec.Judged, rec.JudgedSpent = head, rec.Spent
		if err := WriteFixerAttempts(attemptsPath, rec); err != nil {
			return fail(ctx, finalizeName, err)
		}
		return nil
	}
	if landingcore.NextFixStep(landingcore.FixFacts{Last: landingcore.FixReadHead, BaselineIsHead: rec.Baseline == head}) == landingcore.FixLetThrough {
		return letThrough(rec)
	}
	change, err := fz.deps.LineChange(rec.Baseline, head)
	if err != nil {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: read the fixer's change: %w", finalizeName, err))
	}
	capReason := FixCap{MaxLines: fz.deps.Config.FinalizeFixMaxLines, IsTestFile: fz.deps.IsTestFile, Languages: langtable.Shipped()}.Exceeded(change)
	switch landingcore.NextFixStep(landingcore.FixFacts{
		Last:           landingcore.FixReadChange,
		WithinCaps:     capReason == "",
		ReviewedAtHead: rec.Reviewed == head,
		AcceptedAtHead: rec.AcceptedHead == head,
		Accepted:       rec.AcceptedHead != "",
	}) {
	case landingcore.FixLetThrough:
		return letThrough(rec)
	case landingcore.FixResetAcceptance:
		// An acceptance covers only the HEAD it was given at, so a change past it starts the fix reviews afresh.
		rec.AcceptedHead, rec.ReviewRounds, rec.Findings = "", 0, nil
	}

	if landingcore.NextFixStep(landingcore.FixFacts{Last: landingcore.FixReviewDue, Landed: fz.landedWhilePreVerifying()}) == landingcore.FixStandDown {
		return nil
	}
	if end := fz.keepOutOfBatches(ctx); end != nil {
		return end
	}
	fz.freeLock()
	for {
		review, err := runFixReview(fz.deps, fz.gate, finalizeName, rec.Entry, rec.Baseline, head, capReason)
		if err != nil {
			return fail(ctx, finalizeName, err)
		}
		rec.ReviewRounds++
		rec.FixReview = ""
		switch landingcore.NextFixStep(landingcore.FixFacts{
			Last:           landingcore.FixRunReview,
			ReviewApproved: review.end == fixReviewEndApproved,
			ReviewChanged:  review.end == fixReviewEndChanged,
			ReviewRejected: review.end == fixReviewEndRejected,
			Rounds:         rec.ReviewRounds,
			RoundCap:       fz.deps.Config.FinalizeFixReviewRounds,
		}) {
		case landingcore.FixApprove:
			rec.Reviewed = head
			return letThrough(rec)
		case landingcore.FixHaltChanged:
			if err := WriteFixerAttempts(attemptsPath, rec); err != nil {
				return fail(ctx, finalizeName, err)
			}
			return landingHalt(ctx, finalizeName, HaltFixReviewChanged, fmt.Sprintf("%sthe fix review session of %s changed the task branch: %s; session: %s; way forward: restore the task branch to the fixer's commits %s..%s with a clean tree, then `lym loom resume`", LandingStopPrefix, finalizeName, review.cause, review.session, rec.Baseline, head))
		case landingcore.FixHaltCapped:
			return fz.haltReviewCapped(ctx, rec, head, capReason, review)
		case landingcore.FixRefix:
			rec.FixReview, rec.Spent, rec.JudgedSpent = review.reportPath, 0, 0
			if err := WriteFixerAttempts(attemptsPath, rec); err != nil {
				return fail(ctx, finalizeName, err)
			}
			return fz.runFixer(ctx, rec)
		}
		if err := WriteFixerAttempts(attemptsPath, rec); err != nil {
			return fail(ctx, finalizeName, err)
		}
	}
}

// haltReviewCapped halts the entry for the operator when its fix reviews run out of rounds without an approval.
// It keeps the fixer's commits.
// The attempt record notes the halt and the findings the last review left open.
// An acceptance writes those findings into the change description.
func (fz *Finalize) haltReviewCapped(ctx context.Context, rec FixerAttempts, head, capReason string, review fixReviewOutcome) *ending {
	rec.Halt, rec.Findings, rec.AcceptedHead = fixerHaltReviewCapped, review.openFindings(), ""
	if err := WriteFixerAttempts(FixerAttemptsPath(fz.deps.RecordsDir, finalizeName), rec); err != nil {
		return fail(ctx, finalizeName, err)
	}
	return landingHalt(ctx, finalizeName, HaltFixReviewRounds, fmt.Sprintf("%sthe fix review of %s did not approve the fixer's change over the caps (%s) in %d rounds: %s; fixer commits: %s..%s; way forward: run `lym loom circling accept %s` to land the change as it stands with the open findings in the change description, or fix the findings on the task branch; then `lym loom resume`",
		LandingStopPrefix, finalizeName, capReason, rec.ReviewRounds, review.verdictSummary(), rec.Baseline, head, fz.deps.Slug))
}

// endSpent ends an entry whose attempts are spent over a gate that still fails, naming the failed gate's log.
// It keeps the fixer's commits, notes `spent` in the attempt record's Halt and halts with LandingStopPrefix.
// The halt names the fixer's commits, from the record's Baseline to the HEAD its last turn ended at.
// It leaves that clause out when the range is empty or no turn ended, so it never names a later commit or parent merge.
func (fz *Finalize) endSpent(ctx context.Context, rec FixerAttempts, gate spentGate) *ending {
	var commits string
	if landingcore.NextFixStep(landingcore.FixFacts{
		Last:                landingcore.FixEndSpent,
		NoBaseline:          rec.Baseline == "",
		NoFixerHead:         rec.FixerHead == "",
		FixerHeadIsBaseline: rec.Baseline == rec.FixerHead,
	}) == landingcore.FixNameCommits {
		commits = "; fixer commits: " + rec.Baseline + ".." + rec.FixerHead
	}
	rec.Halt = fixerHaltSpent
	if err := WriteFixerAttempts(FixerAttemptsPath(fz.deps.RecordsDir, finalizeName), rec); err != nil {
		return fail(ctx, finalizeName, err)
	}
	cause, wayForward := gate.causeAndWayForward(finalizeName)
	return landingHalt(ctx, finalizeName, HaltFixerSpent, fmt.Sprintf("%s%s%s; way forward: %s", LandingStopPrefix, cause, commits, wayForward))
}
