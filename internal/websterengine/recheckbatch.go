// recheckbatch.go implements the re-check of a batch failed on its done-checks:
// RecheckFailedBatch runs its post-batch checks again.
// A parent decision made after such a failure, such as a dropped Create target, can clear the batch.
// recover-batch therefore re-checks the committed work at HEAD before it spends a recovery on a strand.

package websterengine

import (
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/runplan"
)

// recheckable reports whether bs failed on done-check findings alone and leaves a recovery strand nothing else to do:
// no suspect path to re-derive, no finding recovery cannot check, and no amended card to render.
func recheckable(bs *BatchState) bool {
	return bs != nil && bs.Terminal && bs.Status == DigestStatusFailed && bs.Digest != nil && bs.DoneCheckReport != "" &&
		len(bs.SuspectPaths) == 0 && len(bs.Uncheckable) == 0 && !rendersNewAmendment(bs)
}

// RecheckFailedBatch re-runs the post-batch checks of batch batchNumber at the commit it failed at.
// It applies to a batch that failed on its done-checks alone.
// It records the batch done when the checks now pass, and it returns the done digest with their warnings.
// They pass, for one, once a parent decision drops the Create target that failed them.
// It spends no recovery and starts no strand.
//
// It returns a nil digest and a nil error when the re-check does not apply:
// the batch failed otherwise, its archived report is gone or is not OK, or the worktree is dirty.
// It does not apply either when HEAD holds more above the failed commit than clean parent merges.
// A dirty worktree and a moved HEAD come with a warning saying why nothing was re-checked.
// The caller then goes on to the recovery spawn.
// Checks that fail again re-fail the batch on their new findings, mutating deps.State.
// The call then returns the *BatchFailedError with the warnings, and the recovery spawn still follows.
// A plan or card edited since the run recorded it is refused, as the recovery's own terminal pass refuses it.
func RecheckFailedBatch(deps RecoverDeps, batchNumber int) (*Digest, []string, error) {
	bs := deps.State.Batches[batchNumber]
	if !recheckable(bs) {
		return nil, nil, nil
	}
	batch, err := findBatch(deps.Batches, batchNumber)
	if err != nil {
		return nil, nil, err
	}
	number, slug := runplan.BatchIdentity(batch)

	report, err := ParseReport(filepath.Join(deps.Geom.ReportsDir, bs.DoneCheckReport))
	if err != nil || report.Status != ReportStatusOK {
		return nil, nil, nil
	}
	if err := refuseMidMerge(deps.Geom.git(), deps.Geom.WorktreeRoot); err != nil {
		return nil, nil, err
	}
	// A clean parent merge-in since the failure leaves the batch's commits as they were checked.
	// Any other commit is a recovery's to account for, not a re-check's.
	head := bs.Digest.HeadSHA
	moved, err := reconcileReportHead(deps.Geom.git(), deps.Geom.WorktreeRoot, head, fmt.Sprintf("failed record of batch %02d-%s", number, slug), deps.ParentBranch, number)
	var mismatch headMismatchError
	if errors.As(err, &mismatch) {
		return nil, []string{fmt.Sprintf("webster: batch %02d-%s was not re-checked: HEAD holds commits above the commit it failed at beyond clean parent merges, which a recovery accounts for", number, slug)}, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("webster: read HEAD to re-check batch %02d-%s: %w; way forward: transient, re-run `lym webster recover-batch %d`", number, slug, err, number)
	}
	// The done-checks read the worktree, so uncommitted work could pass checks the recorded commit fails.
	dirty, err := deps.Geom.git().Dirty(deps.Geom.WorktreeRoot)
	if err != nil {
		return nil, nil, fmt.Errorf("webster: read the worktree's status to re-check batch %02d-%s: %w; way forward: transient, re-run `lym webster recover-batch %d`", number, slug, err, number)
	}
	if dirty {
		return nil, []string{fmt.Sprintf("webster: batch %02d-%s was not re-checked: the worktree holds uncommitted or untracked changes; commit or remove them, then re-run `lym webster recover-batch %d`", number, slug, number)}, nil
	}

	if err := PlanEditError(deps.State, deps.Geom.PlanDir, deps.Geom.WebsterDir); err != nil {
		return nil, nil, err
	}
	if err := batchCardEditError(deps.State, bs, batch, deps.Geom.PlanDir, deps.Geom.WebsterDir); err != nil {
		return nil, nil, err
	}

	var warnings []string
	if moved != "" {
		warnings = append(warnings, moved)
	}
	deviations, postWarnings, err := runplan.PostBatchChecks(postBatchInputs(deps.Geom, deps.Plan, deps.Batches, deps.State, bs, batch.Cards, head, report.Renames, false))
	warnings = append(warnings, postWarnings...)
	if err != nil {
		if !errors.Is(err, ErrCardNotDone) {
			return nil, warnings, err
		}
		bfe, ferr := failCardNotDone(cardNotDoneInputs{
			Plan:    deps.Plan,
			Batches: deps.Batches,
			State:   deps.State,
			Batch:   bs,
			Cards:   batch.Cards,
			Number:  number,
			Slug:    slug,
			Geom:    deps.Geom,
			HeadSHA: head,
			Verb:    "recover-batch",
		}, err)
		if ferr != nil {
			return nil, warnings, ferr
		}
		return nil, warnings, bfe
	}

	departures, err := runplan.BatchDepartures(deps.Geom.runPlan(), bs.StartSHA, head)
	if err != nil {
		return nil, warnings, err
	}
	digest := runplan.Distill(report)
	digest.Batch = fmt.Sprintf("%02d-%s", number, slug)
	digest.HeadSHA = head
	digest.Deviations = deviations
	digest.Departures = departures
	digest.Renames = mergeRenames(bs.EarlierRenames, report.Renames)
	digest.SignatureChanges = runplan.MergeSignatureChanges(bs.EarlierSignatureChanges, digest.SignatureChanges)

	bs.Digest = &digest
	bs.MarkTerminal(digest.Status, time.Now())
	bs.AmendedCards = nil
	bs.DoneCheckReport = ""
	bs.CardSHAs = []string{head}
	deps.State.CurrentBatch = 0
	return &digest, warnings, nil
}
