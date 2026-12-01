// createtargets.go matches a dropped Create target against the Create targets a plan's cards name.
// A drop skips a done-check only when it spells the target as the card does,
// so a drop no card spells is named with the closest spelling a card uses.

package runplan

import (
	"fmt"
	"sort"

	"github.com/Knatte18/loomyard/internal/planparser"
)

// CreateTarget is one Create target a plan card names, as the card spells it.
type CreateTarget struct {
	// Card is the id of the card that names the target.
	Card string
	// Ref is the target as the card spells it, a `plan:` prefix and parameter list included.
	Ref string
}

// CreateTargets returns every Create target the cards of plan name, in card and body order.
func CreateTargets(plan *planparser.Plan) []CreateTarget {
	var targets []CreateTarget
	for _, c := range plan.Cards {
		for _, g := range c.TargetGroups {
			if g.Type != planparser.CardTypeCreate {
				continue
			}
			for _, ref := range g.Refs {
				targets = append(targets, CreateTarget{Card: c.ID(), Ref: ref})
			}
		}
	}
	return targets
}

// ClosestCreateTarget returns the target whose spelling is nearest to spelling by edit distance over runes.
// The earliest of equally near targets wins.
// It reports false when targets is empty.
func ClosestCreateTarget(targets []CreateTarget, spelling string) (CreateTarget, bool) {
	var closest CreateTarget
	best := -1
	for _, target := range targets {
		if distance := editDistance(target.Ref, spelling); best < 0 || distance < best {
			closest, best = target, distance
		}
	}
	return closest, best >= 0
}

// UnmatchedDropReasons returns one reason for each dropped target that no Create target of plan spells, sorted by target.
// dropped maps each dropped target to the title of the decision that drops it.
// Each reason names the decision and the closest Create target with its card, or that the plan names none.
func UnmatchedDropReasons(plan *planparser.Plan, dropped map[string]string) []string {
	targets := CreateTargets(plan)
	spelled := make(map[string]bool, len(targets))
	for _, target := range targets {
		spelled[target.Ref] = true
	}
	var unmatched []string
	for drop := range dropped {
		if !spelled[drop] {
			unmatched = append(unmatched, drop)
		}
	}
	sort.Strings(unmatched)
	reasons := make([]string, 0, len(unmatched))
	for _, drop := range unmatched {
		reason := fmt.Sprintf("the decision %q drops Create target %q, which no card spells, so no done-check skipped it", dropped[drop], drop)
		if closest, ok := ClosestCreateTarget(targets, drop); ok {
			reason += fmt.Sprintf("; the closest Create target is %q on card %s", closest.Ref, closest.Card)
		} else {
			reason += "; no card of the plan names a Create target"
		}
		reasons = append(reasons, reason)
	}
	return reasons
}

// editDistance returns the Levenshtein distance between a and b, counted in runes.
func editDistance(a, b string) int {
	ar, br := []rune(a), []rune(b)
	previous := make([]int, len(br)+1)
	current := make([]int, len(br)+1)
	for j := range previous {
		previous[j] = j
	}
	for i := range ar {
		current[0] = i + 1
		for j := range br {
			substitution := previous[j]
			if ar[i] != br[j] {
				substitution++
			}
			current[j+1] = min(substitution, previous[j+1]+1, current[j]+1)
		}
		previous, current = current, previous
	}
	return previous[len(br)]
}
