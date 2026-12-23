// digest.go defines the batch Digest, the snapshot of one batch's outcome.
// The run records each Digest in its state file and the resume trail.
// Distill derives a terminal Digest from a batch's Report.

package runplan

import (
	"fmt"
	"slices"
)

// The three legal Digest.Status values.
// DigestStatusWaiting marks a batch stopped on a step or an answer only the run's parent can give;
// it is in flight, never terminal.
const (
	DigestStatusDone    = "done"
	DigestStatusStuck   = "stuck"
	DigestStatusWaiting = "waiting"
)

// Digest is the batch-outcome snapshot the run records in its state file and the resume trail.
type Digest struct {
	Batch string `json:"batch"`
	// Status is DigestStatusDone, Stuck, or Waiting.
	Status  string `json:"status"`
	HeadSHA string `json:"head_sha,omitempty"`
	// Deviations are the scope guard's files changed outside the batch's targets; informational only, never affects Status.
	Deviations []string `json:"deviations,omitempty"`
	// Departures are the Pattern-Departure trailers of the batch's commits as "<subject>: <value>";
	// informational only, never affects Status.
	Departures []string `json:"departures,omitempty"`
	// Renames are the glyph renames the batch's report lists; the post-batch pass applies them to the cards not yet begun.
	Renames []ReportRename `json:"renames,omitempty"`
	// SignatureChanges are the targets the batch's report says it built with another signature than its card declared.
	// The digest also lists those of the batch's earlier attempts.
	// Informational only, never affects Status.
	SignatureChanges []ReportSignatureChange `json:"signature_changes,omitempty"`
	// BatchGate is the batch gate result the batch's report gave, nil when it gave none.
	// A failed gate lists the failures the batch judged its cards did not cause; informational only, never affects Status.
	BatchGate *ReportBatchGate `json:"batch_gate,omitempty"`
	// Need is the step only the parent can take or the question only it can answer; set only when Status is Waiting.
	Need string `json:"need,omitempty"`
}

// BatchDepartures returns the departure lines of every non-merge commit a batch made, from startSHA to headSHA.
// An empty startSHA, from a record written before the field existed, yields none.
// A commit before startSHA, or one a parent merge-in brought in, is never attributed to the batch.
// A failed read is returned as an error with a transient way forward, before any batch is marked terminal.
func BatchDepartures(geom Geometry, startSHA, headSHA string) ([]string, error) {
	if startSHA == "" {
		return nil, nil
	}
	entries, err := geom.Git.CommitLog(geom.WorktreeRoot, startSHA, headSHA)
	if err != nil {
		return nil, fmt.Errorf("runplan: read the commits of %s..%s for the digest's departures: %w; way forward: transient, re-run the verb", startSHA, headSHA, err)
	}
	var lines []string
	for _, entry := range entries {
		lines = append(lines, entry.DepartureLines()...)
	}
	return lines, nil
}

// MergeSignatureChanges returns the entries of earlier whose target later does not list, followed by later.
// A target both list is kept once, with later's signatures.
// It returns nil when both are empty.
func MergeSignatureChanges(earlier, later []ReportSignatureChange) []ReportSignatureChange {
	var merged []ReportSignatureChange
	for _, change := range earlier {
		if !slices.ContainsFunc(later, func(l ReportSignatureChange) bool { return l.Target == change.Target }) {
			merged = append(merged, change)
		}
	}
	return append(merged, later...)
}

// Distill computes the digest for a batch report.
// An OK report maps to Done, a FAILED report to Stuck, and a NEEDS_PARENT report to Waiting with its Need.
// HeadSHA, Renames, SignatureChanges and BatchGate carry through.
// The caller sets Batch, and the scope guard fills Deviations afterwards.
func Distill(r *Report) Digest {
	d := Digest{HeadSHA: r.HeadSHA, Renames: r.Renames, SignatureChanges: r.SignatureChanges, BatchGate: r.BatchGate}
	switch r.Status {
	case ReportStatusOK:
		d.Status = DigestStatusDone
	case ReportStatusNeedsParent:
		d.Status, d.Need = DigestStatusWaiting, r.Need
	default:
		d.Status = DigestStatusStuck
	}
	return d
}
