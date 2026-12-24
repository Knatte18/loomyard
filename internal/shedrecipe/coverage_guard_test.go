// coverage_guard_test.go checks that every name in shedrecipe.Names() is reached by a recipe consumer or allowlisted.
// Keep the check in package shedrecipe_test: a copy in one consumer would fail on the other's engines,
// neither consumer may import the other, and an internal test of this package that imports one is an import cycle.

package shedrecipe_test

import (
	"testing"

	"github.com/Knatte18/loomyard/contracts/recipes"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/testkit/shedcheckkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// coverageGuardAllowedUnreachableEngines names the registry engines that no consumer's engine set needs to reference.
// They stay registered, since the registry is generic Shed machinery and not loom's own.
var coverageGuardAllowedUnreachableEngines = map[string]bool{
	"MultiLLM": true,
	"Stub":     true,
}

// reachedEngines returns the union of every recipe consumer's engine set.
func reachedEngines() map[string]bool {
	reached := make(map[string]bool)
	for _, engine := range loomrecipe.RecipeEngines() {
		reached[engine] = true
	}
	for _, engine := range shedcheckkit.RecipeEngines(recipes.BattenRecipe) {
		reached[engine] = true
	}
	return reached
}

//testtiming:keep pins that every registered engine is reached or allowlisted, and that the allowlist does not drift, a guard that fires on a new registry key
func TestCoverageGuard(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	reached := reachedEngines()
	registered := make(map[string]bool)
	for _, name := range shedrecipe.Names() {
		registered[name] = true
	}

	t.Run("EveryRegisteredEngineIsReachedOrAllowlisted", func(t *testing.T) {
		t.Parallel()
		for name := range registered {
			if reached[name] || coverageGuardAllowedUnreachableEngines[name] {
				continue
			}
			t.Errorf("shedrecipe.Names() has %q, which no consumer's engine set reaches and which is not in coverageGuardAllowedUnreachableEngines", name)
		}
	})

	t.Run("AllowlistDoesNotDrift", func(t *testing.T) {
		t.Parallel()
		for name := range coverageGuardAllowedUnreachableEngines {
			if !registered[name] {
				t.Errorf("coverageGuardAllowedUnreachableEngines names %q, which shedrecipe.Names() no longer registers", name)
			}
			if reached[name] {
				t.Errorf("coverageGuardAllowedUnreachableEngines names %q, which a consumer's engine set now reaches -- remove it from the allowlist", name)
			}
		}
	})
}
