// parentstep.go records the drift amendments at a needs-parent stop and words what later attempts are told.

package weaverengine

import (
	"fmt"
	"strings"
)

// parentStepGateRule closes the digest of an attempt that runs after the parent settled a needs-parent stop.
const parentStepGateRule = "Let the batch's gates judge the committed tree before you report NEEDS_PARENT again: " +
	"finish and commit your cards, write an OK report and end your turn. " +
	"Report NEEDS_PARENT again only when a gate's findings show that the step is still needed, " +
	"and never for a drift the parent has rejected."

// markNeedsParentStop fills the drift facts of stop, the needs-parent stop attempt asked for.
// It counts the parent's drift amendments so far, so the re-entry names the ones recorded after the stop.
// A failed read marks the count as unread and is returned.
// It marks the stop as awaiting an amendment when the attempt asked for one over a failing drift gate.
func markNeedsParentStop(deps RunDeps, stop *StopRecord, attempt *AttemptState) error {
	if attempt != nil {
		stop.AwaitsDriftAmend = attempt.DriftGateFailed
	}
	amendments, err := deps.driftAmendments()
	if err != nil {
		stop.DriftAmendmentsUnread = true
		return fmt.Errorf("weaver: read the drift amendments at the stop: %w", err)
	}
	stop.DriftAmendments = len(amendments)
	return nil
}

// parentStepDigest words why an attempt runs after prior stopped for the parent:
// the need prior stopped on, and the drift amendments the parent recorded since stop.
// It closes with the rule that the gates judge the tree before the attempt asks the parent again.
func parentStepDigest(deps RunDeps, stop *StopRecord, prior *AttemptState) (string, error) {
	digest := fmt.Sprintf("Attempt %d, on rung %d, stopped on a step only the run's parent can take: %s. The parent has since settled that stop and resumed the run.",
		prior.Number, prior.Rung+1, prior.Cause)
	amended, err := amendmentsSinceStop(deps, stop, prior.Batch)
	if err != nil {
		return "", err
	}
	if amended != "" {
		digest += "\n\n" + amended
	}
	return digest + "\n\n" + parentStepGateRule, nil
}

// amendmentsSinceStop lists the drift amendments recorded since batch first stopped for the parent.
// It reads where they start from stop, the batch's latest stop.
// It is empty when none was, for a stop of another batch and for one that does not know where they start.
func amendmentsSinceStop(deps RunDeps, stop *StopRecord, batch int) (string, error) {
	if stop == nil || stop.Batch != batch {
		return "", nil
	}
	from, known := stop.firstToldAmendment()
	if !known {
		return "", nil
	}
	amendments, err := deps.driftAmendments()
	if err != nil {
		return "", fmt.Errorf("weaver: read the drift amendments since the stop: %w", err)
	}
	recorded := amendments[min(from, len(amendments)):]
	if len(recorded) == 0 {
		return "", nil
	}
	return "The drift amendments the parent recorded since this batch first stopped for it:\n\n" + strings.Join(recorded, "\n\n"), nil
}

// newStopOfBatch returns the record of a stop of kind on batch at rung, which replaces prior.
// A batch stop keeps the amendment count that prior holds for the same batch,
// and a batch or needs-parent stop keeps where the amendments that the batch's attempts are told start.
func newStopOfBatch(prior *StopRecord, kind string, batch, rung int) *StopRecord {
	next := &StopRecord{Kind: kind, Batch: batch, Rung: rung}
	if prior == nil || prior.Batch != batch {
		return next
	}
	if from, known := prior.firstToldAmendment(); known && kind == stopKindNeedsParent {
		next.DriftAmendmentsFrom = &from
	}
	if kind == stopKindBatch && prior.holdsAmendmentCount() {
		next.DriftAmendments, next.DriftAmendmentsUnread = prior.DriftAmendments, prior.DriftAmendmentsUnread
		next.DriftAmendmentsFrom, next.DriftAmendmentsCounted = prior.DriftAmendmentsFrom, true
	}
	return next
}
