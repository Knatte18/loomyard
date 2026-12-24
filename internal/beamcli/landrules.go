// landrules.go holds the landing's rules as pure decisions:
// the slugs already held, a parent ahead of its beam and a beam push that must wait.

package beamcli

import (
	"fmt"
	"slices"
)

// heldSlugFacts holds the slugs that runs and task branches of the prime already use.
type heldSlugFacts struct {
	runIDs       []string
	taskBranches []string
}

// heldSlugsOf returns every slug a new task may not take, run ids first.
func heldSlugsOf(f heldSlugFacts) []string {
	return append(f.runIDs, f.taskBranches...)
}

// parentTipFacts holds, per parent tip read so far, whether the beam's head holds it:
// as an ancestor, or because merging it into the head changes nothing.
type parentTipFacts struct {
	held []bool
}

// parentUnmergedOf reports whether any parent tip read is one the beam's head does not hold.
func parentUnmergedOf(f parentTipFacts) bool {
	return slices.Contains(f.held, false)
}

// pushBeamFacts counts the landings the beam carries that its parent push has not settled.
type pushBeamFacts struct {
	slug              string
	owedTips          int
	unsettledLandings int
}

// pushBeamRefusal returns the refusal of a push of the beam branch, or nil when the beam carries no unsettled landing.
// A refusal wraps the package's sentinel error for a beam that holds landings.
func pushBeamRefusal(f pushBeamFacts) error {
	if f.owedTips == 0 && f.unsettledLandings == 0 {
		return nil
	}
	return fmt.Errorf("%w: the beam %s carries a landing its parent push has not settled, so nothing was pushed; way forward: wait for the beam's parent push, or run the step its refused-push record names, then rerun `lym beam pr`", errBeamHoldsLandings, f.slug)
}
