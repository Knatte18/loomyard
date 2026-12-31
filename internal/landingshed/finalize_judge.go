// finalize_judge.go judges the merge fixer's change against the size and kind caps before Finalize lands it.
// A change over them goes to the fix review.
// It also keeps the parent's commits out of what is measured.

package landingshed

import (
	"context"
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/langtable"
)

// applyMergeToAttempts applies the merge of the parent just recorded to the entry's attempt record.
// It moves the record's Baseline to the merge commit when that merge brought parent commits onto one of three heads:
// the head the fixer's change was last let through at, the head the operator accepted it at,
// or the head an unjudged fixer change was left at for that merge.
// It does so for any head on an entry halted at its fix review round cap, or with MergeFrom set or a range carried,
// and the change up to a head that is none of the three is carried, so commits made since then are judged too.
// This keeps the parent's commits from counting as the fixer's change,
// and a fixer change after the merge is judged from that commit.
// Judged and AcceptedHead each move with it only when the merge was made onto them.
// A moved acceptance also sets Judged.
// A merge onto either leaves no range carried, since the change up to that head is settled.
// Any other record, one that does not decode included, is left as it is.
func (fz *Finalize) applyMergeToAttempts() error {
	path := FixerAttemptsPath(fz.deps.RecordsDir, finalizeName)
	rec, reason, err := fz.readAttempts(path)
	if err != nil || reason != "" {
		return err
	}
	waiting := rec.Halt == fixerHaltReviewCapped || rec.MergeFrom != "" || len(rec.Carried) > 0
	if rec.Judged == "" && rec.AcceptedHead == "" && !waiting {
		return nil
	}
	merge, found, err := ReadMergeRecord(fz.deps.MergeRecordPath)
	if err != nil {
		return fmt.Errorf("landingshed: %s: read the merge record: %w", finalizeName, err)
	}
	if !found || merge.UpToDate {
		return nil
	}
	if !slices.Contains([]string{rec.Judged, rec.MergeFrom, rec.AcceptedHead}, merge.TaskHead) {
		if !waiting {
			return nil
		}
		rec.carryUpTo(merge.TaskHead)
	}
	head := merge.MergeCommit
	if merge.TaskHead == rec.Judged {
		rec.Judged, rec.Carried = head, nil
	}
	if merge.TaskHead == rec.AcceptedHead {
		rec.AcceptedHead, rec.Carried = head, nil
		rec.Judged, rec.JudgedSpent = head, rec.Spent
	}
	rec.Baseline, rec.FixerHead, rec.MergeFrom = head, "", ""
	return WriteFixerAttempts(path, rec)
}

// judgeFixerChange judges the fixer's change against the size and kind caps.
// The change is what runs from the record's Baseline to HEAD, with every carried range.
// It returns nil when the change is let through and the landing goes on, with no range carried any longer.
// An entry whose fixer never ran has no Baseline and no change, and it goes on.
// An entry whose Baseline is HEAD and that carries nothing has no change, and it goes on with HEAD kept as Judged.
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
	if rec.Baseline == "" {
		return nil
	}
	head, err := fz.deps.TaskHead()
	if err != nil {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: read the task head: %w", finalizeName, err))
	}
	attemptsPath := FixerAttemptsPath(fz.deps.RecordsDir, finalizeName)
	letThrough := func(rec FixerAttempts) *ending {
		rec.Judged, rec.JudgedSpent = head, rec.Spent
		rec.Carried, rec.MergeFrom = nil, ""
		if err := WriteFixerAttempts(attemptsPath, rec); err != nil {
			return fail(ctx, finalizeName, err)
		}
		return nil
	}
	ranges := rec.changeRanges(head)
	if len(ranges) == 0 {
		return letThrough(rec)
	}
	change, err := fz.lineChangeOver(ranges)
	if err != nil {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: read the fixer's change: %w", finalizeName, err))
	}
	languages := langtable.Shipped()
	inlineTestFiles, err := fz.inlineTestFiles(languages, ranges, change.Paths)
	if err != nil {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: read the files the fixer changed: %w", finalizeName, err))
	}
	isTestFile := func(p string) bool { return fz.deps.IsTestFile(p) || slices.Contains(inlineTestFiles, p) }
	capReason := FixCap{MaxLines: fz.deps.Config.FinalizeFixMaxLines, IsTestFile: isTestFile, Languages: languages}.Exceeded(change)
	if capReason == "" || rec.Reviewed == head || rec.AcceptedHead == head {
		return letThrough(rec)
	}
	// restoreAt names the reviewed head where the ranges alone may not end at it.
	restoreAt := ""
	if carried := rec.carriedApart(); len(carried) > 0 {
		capReason += "; the fixer also committed " + rangeList(carried) + " before a merge of the parent"
		restoreAt = " at HEAD " + head
	}
	// A merge of the parent has already moved the acceptance with it, so a HEAD past it holds a change nobody accepted.
	if rec.AcceptedHead != "" {
		rec.AcceptedHead, rec.ReviewRounds, rec.Findings = "", 0, nil
	}

	if fz.landedWhilePreVerifying() {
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
		switch review.end {
		case fixReviewEndApproved:
			rec.Reviewed = head
			return letThrough(rec)
		case fixReviewEndChanged:
			if err := WriteFixerAttempts(attemptsPath, rec); err != nil {
				return fail(ctx, finalizeName, err)
			}
			return landingHalt(ctx, finalizeName, HaltFixReviewChanged, fmt.Sprintf("%sthe fix review session of %s changed the task branch: %s; session: %s; way forward: restore the task branch to the fixer's commits %s%s with a clean tree, then `lym loom resume`", LandingStopPrefix, finalizeName, review.cause, review.session, rangeList(ranges), restoreAt))
		}
		if rec.ReviewRounds >= fz.deps.Config.FinalizeFixReviewRounds {
			return fz.haltReviewCapped(ctx, rec, head, capReason, review)
		}
		if review.end == fixReviewEndRejected {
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

// lineChangeOver returns one change that adds up the tree differences of ranges, naming each changed path once.
func (fz *Finalize) lineChangeOver(ranges []CommitRange) (fabriclayout.LineChange, error) {
	var sum fabriclayout.LineChange
	for _, r := range ranges {
		change, err := fz.deps.LineChange(r.From, r.To)
		if err != nil {
			return fabriclayout.LineChange{}, err
		}
		sum.Lines += change.Lines
		sum.Paths = append(sum.Paths, change.Paths...)
		sum.AddedLines = append(sum.AddedLines, change.AddedLines...)
	}
	slices.Sort(sum.Paths)
	sum.Paths = slices.Compact(sum.Paths)
	return sum, nil
}

// inlineTestFiles returns those of paths that hold tests beside their code, by any row of languages.
// A file counts when it does so at either end of any of ranges, so one whose tests the change removed counts too.
func (fz *Finalize) inlineTestFiles(languages langtable.Table, ranges []CommitRange, paths []string) ([]string, error) {
	var holding []string
	for _, p := range paths {
		for _, row := range languages.Rows() {
			if !row.MayHoldInlineTests(p) {
				continue
			}
			holds, err := fz.heldInlineTests(row, ranges, p)
			if err != nil {
				return nil, err
			}
			if holds {
				holding = append(holding, p)
			}
		}
	}
	return holding, nil
}

// heldInlineTests reports whether the file at p holds tests beside its code, by row, at either end of any of ranges.
func (fz *Finalize) heldInlineTests(row langtable.Row, ranges []CommitRange, p string) (bool, error) {
	for _, r := range ranges {
		for _, commit := range []string{r.From, r.To} {
			source, found, err := fz.deps.CodeFileAt(commit, p)
			if err != nil {
				return false, err
			}
			if found && row.HoldsInlineTests(p, source) {
				return true, nil
			}
		}
	}
	return false, nil
}

// leaveReviewCapHalt clears the halt of an entry halted at its fix review round cap and returns the record it wrote.
// Any other record comes back as it is.
// An entry with no acceptance starts its fix reviews afresh.
// The change up to the task head is carried,
// so a merge of the parent onto that head after a later halt still keeps the parent's commits apart.
func (fz *Finalize) leaveReviewCapHalt(rec FixerAttempts) (FixerAttempts, error) {
	if rec.Halt != fixerHaltReviewCapped {
		return rec, nil
	}
	head, err := fz.deps.TaskHead()
	if err != nil {
		return rec, fmt.Errorf("landingshed: %s: read the task head: %w", finalizeName, err)
	}
	rec.Halt = ""
	if rec.AcceptedHead == "" {
		rec.ReviewRounds, rec.FixReview, rec.Findings = 0, "", nil
	}
	rec.carryUpTo(head)
	return rec, WriteFixerAttempts(FixerAttemptsPath(fz.deps.RecordsDir, finalizeName), rec)
}

// haltReviewCapped halts the entry for the operator when its fix reviews run out of rounds without an approval.
// It keeps the fixer's commits.
// The attempt record notes the halt and the findings the last review left open.
func (fz *Finalize) haltReviewCapped(ctx context.Context, rec FixerAttempts, head, capReason string, review fixReviewOutcome) *ending {
	rec.Halt, rec.Findings, rec.AcceptedHead = fixerHaltReviewCapped, review.openFindings(), ""
	if err := WriteFixerAttempts(FixerAttemptsPath(fz.deps.RecordsDir, finalizeName), rec); err != nil {
		return fail(ctx, finalizeName, err)
	}
	return landingHalt(ctx, finalizeName, HaltFixReviewRounds, fmt.Sprintf("%sthe fix review of %s did not approve the fixer's change over the caps (%s) in %d rounds: %s; fixer commits: %s; way forward: run `lym loom circling accept %s` to land the change as it stands with the open findings in the change description, or fix the findings on the task branch; then `lym loom resume`",
		LandingStopPrefix, finalizeName, capReason, rec.ReviewRounds, review.verdictSummary(), rangeList(rec.changeRanges(head)), fz.deps.Slug))
}
