// dependencyrules.go decides the next step of a DependencyAwait pass from the reads and effects the pass has made so far.

package loomshed

// awaitFacts is what one pass of a DependencyAwait row has read and done so far.
// The zero value is a before-plan row that found no plan-ahead record.
type awaitFacts struct {
	// found and settled describe the plan-ahead record.
	found, settled bool
	// afterPlan is true for a row that runs after the plan's approval.
	afterPlan bool
	// waitVerdict is true when the record's verdict is wait.
	waitVerdict bool
	// amended reports the plan amendment record, and counts only once amendmentRead is true.
	amendmentRead, amended bool
	// hasMergedTip is true once the record holds a merged parent tip.
	hasMergedTip bool
	// pending counts the pending dependencies, and counts only once pendingRead is true.
	pendingRead bool
	pending     int
	// mergeRan is true once the parent merge has returned.
	// mergePaused, mergeFailed and mergeStuck describe how it ended.
	mergeRan    bool
	mergePaused bool
	mergeFailed bool
	mergeStuck  string
}

// awaitStep is the next read, effect or ending of a DependencyAwait pass.
type awaitStep int

// The steps of a DependencyAwait pass.
const (
	// awaitDone ends the pass as Done.
	awaitDone awaitStep = iota
	// awaitReadAmendment reads the plan amendment record.
	awaitReadAmendment
	// awaitReroute ends the pass on the reroute to the plan review.
	awaitReroute
	// awaitClearAheadOf clears the plan-ahead mark and ends the pass as Done.
	awaitClearAheadOf
	// awaitReadPending reads the pending dependencies.
	awaitReadPending
	// awaitPark parks the run on the pending dependencies.
	awaitPark
	// awaitMergeParent clears the park mark and merges the parent.
	awaitMergeParent
	// awaitHaltOnPause halts the run on the pause that ended the merge.
	awaitHaltOnPause
	// awaitFailOnMerge fails the pass on the merge's error.
	awaitFailOnMerge
	// awaitStuckOnMerge ends the pass Stuck on the merge's reason.
	awaitStuckOnMerge
	// awaitMarkMergedTip records the merged tip.
	awaitMarkMergedTip
	// awaitRealign runs the after-plan steps on the merged tree.
	awaitRealign
	// awaitSettle settles the record and ends the pass as Done.
	awaitSettle
)

// AwaitStillMergesParent reports whether a pass over record can still merge the parent.
// found says whether the record exists, and afterPlan is true for a row that runs after the plan's approval.
func AwaitStillMergesParent(record PlanAheadRecord, found, afterPlan bool) bool {
	return decideAwait(awaitFacts{
		found:        found,
		settled:      record.Settled,
		afterPlan:    afterPlan,
		waitVerdict:  record.Verdict == AheadVerdictWait,
		hasMergedTip: record.MergedTip != "",
	}) == awaitReadPending
}

// decideAwait returns the next step of a DependencyAwait pass over facts.
func decideAwait(facts awaitFacts) awaitStep {
	if !facts.found || facts.settled {
		switch {
		case !facts.afterPlan:
			return awaitDone
		case facts.found && !facts.amendmentRead:
			return awaitReadAmendment
		case facts.amended:
			return awaitReroute
		}
		return awaitClearAheadOf
	}
	if !facts.afterPlan && !facts.waitVerdict {
		return awaitDone
	}

	if !facts.hasMergedTip {
		switch {
		case facts.mergePaused:
			return awaitHaltOnPause
		case facts.mergeFailed:
			return awaitFailOnMerge
		case facts.mergeStuck != "":
			return awaitStuckOnMerge
		case facts.mergeRan:
			return awaitMarkMergedTip
		case !facts.pendingRead:
			return awaitReadPending
		case facts.pending > 0:
			return awaitPark
		}
		return awaitMergeParent
	}

	if facts.afterPlan {
		return awaitRealign
	}
	return awaitSettle
}
