// finalize_narrowing.go decides whether Finalize's landing gate narrows its call, and how far.
// A narrowed call runs fewer tests than the key's whole call, so each narrowing holds only on a change it can trust.

package landingshed

import (
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/logger"
)

// narrowedGate returns the landing gate this pass runs, narrowed where the merge-in and the change allow it.
// The gate narrows tier0 alone when a merge base was read before the merge-in and the key has scope all.
// The change must also trust narrowing.
// Tier0 then runs over the diff from the task's merge base with the parent before that merge, the other tiers whole.
// That diff holds the run's whole change and the parent commits merged by that merge,
// so a break between the two that each passed alone still reaches tier0.
// A darn tree-scoped call keeps its targets, which that narrowing does not touch.
// Any other pass runs the key's call as it is.
// The fixer and the fix review verify with the key's call as it is.
func (fz *Finalize) narrowedGate() verifyGate {
	gate := fz.gate
	// Each read is asked about before the next is made.
	if landingcore.NarrowingTrusted(landingcore.NarrowingFacts{NoMergeBase: fz.mergeInBase == ""}) &&
		landingcore.NarrowingTrusted(landingcore.NarrowingFacts{KeyNotWhole: !gate.keyRunsWhole(finalizeName)}) &&
		fz.changeTrustsNarrowing() {
		gate.tier0Base = fz.mergeInBase
		logger.Info("landingshed: the gate's call names the task's merge base with the parent before the merge-in for tier0 to diff from; a call with explicit targets keeps them", "producer", finalizeName, "base", fz.mergeInBase)
	}
	return gate
}

// changeTrustsNarrowing reports whether the landing gate may narrow its call to the import graph of the landed change.
// The change is the diff from the merge base read before the latest merge-in to the task head,
// so it holds the run's whole change and the parent commits that merge-in brought.
// A beam's landing on its parent never narrows: it lands many runs' work at once.
// Nor does a landing with no merge base read, or one whose change the gate config does not trust a narrowed gate over.
// A high-risk change is one the config does not trust so.
// A failed read is logged, and the gate then runs its call as it is.
func (fz *Finalize) changeTrustsNarrowing() bool {
	facts := landingcore.NarrowingFacts{Beam: fz.deps.PullRequest.BeamRecord != nil}
	if !landingcore.NarrowingTrusted(facts) {
		logger.Info("landingshed: a beam's landing on its parent runs the gate's call as it is", "producer", finalizeName)
		return false
	}
	facts.NoMergeBase = fz.mergeInBase == ""
	facts.Unwired = fz.deps.ChangedPaths == nil || fz.deps.TaskHead == nil || fz.deps.GateNarrowingTrusted == nil
	if !landingcore.NarrowingTrusted(facts) {
		return false
	}
	failedRead := landingcore.NarrowingFacts{ReadFailed: true}
	head, err := fz.deps.TaskHead()
	if err != nil {
		logger.Warn("landingshed: could not read the task head, so the gate runs its call as it is", "producer", finalizeName, "cause", err)
		return landingcore.NarrowingTrusted(failedRead)
	}
	paths, err := fz.deps.ChangedPaths(fz.mergeInBase, head)
	if err != nil {
		logger.Warn("landingshed: could not read the landed change's files, so the gate runs its call as it is", "producer", finalizeName, "base", fz.mergeInBase, "cause", err)
		return landingcore.NarrowingTrusted(failedRead)
	}
	trusted, err := fz.deps.GateNarrowingTrusted(paths)
	if err != nil {
		logger.Warn("landingshed: could not read whether the gate config trusts a narrowed gate, so the gate runs its call as it is", "producer", finalizeName, "cause", err)
		return landingcore.NarrowingTrusted(failedRead)
	}
	facts.Untrusted = !trusted
	if facts.Untrusted {
		logger.Info("landingshed: the landed change touches a file a narrowed gate may miss or a path "+gateslot.RiskHighPathsKeyName()+" names, so the gate runs its call as it is", "producer", finalizeName, "base", fz.mergeInBase)
	}
	return landingcore.NarrowingTrusted(facts)
}
