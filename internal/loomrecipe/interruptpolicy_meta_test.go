// interruptpolicy_meta_test.go checks loomshed.InterruptPolicies against the rows New assembles.
// Keep it here, not beside the table in internal/loomshed:
// a test there cannot see `wantProducerTable` in `fixture_test.go`, which alone shows the engine behind each row.

package loomrecipe

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

//testtiming:keep pins the interrupt-policy table against the assembled rows in both directions, which TestDriftRows_EntryGate never asserts
func TestInterruptPolicies_MatchAssembledRows(t *testing.T) {
	tiergate.Require(t, 0)
	env, paths := testEnv(t)
	rowNames := map[string]bool{}
	for _, name := range []string{shedrun.RecipeTapestry, shedrun.RecipeArras, shedrun.RecipeDarn, shedrun.RecipeSampler, shedrun.RecipeMotif, shedrun.RecipeRaddle, shedrun.RecipeHardener, shedrun.RecipePawl} {
		// Pawl is last, since its build has no review segment to budget and the others need theirs.
		if name == shedrun.RecipePawl {
			delete(env.Segments, codeReviewSegment)
		}
		shed, err := New(name, env, paths)
		if err != nil {
			t.Fatalf("New(%s) error = %v, want nil", name, err)
		}
		for _, p := range shed.Producers {
			rowNames[p.Name] = true
			if _, ok := loomshed.InterruptPolicies[p.Name]; !ok {
				t.Errorf("New(%s) row %q has no entry in loomshed.InterruptPolicies", name, p.Name)
			}
		}
	}

	for rowName := range loomshed.InterruptPolicies {
		if !rowNames[rowName] {
			t.Errorf("loomshed.InterruptPolicies names row %q, which none of tapestry, arras, darn, sampler, motif, raddle, hardener and pawl has", rowName)
		}
	}
}

//testtiming:keep pins the Weaver-handback and reinvoke-otherwise policy per row engine, which TestApproveSeam_FailsToBuild never asserts
func TestInterruptPolicies_MatchEngineIdentity(t *testing.T) {
	tiergate.Require(t, 0)
	for rowName, engineName := range rowEngines() {
		policy, ok := loomshed.InterruptPolicies[rowName]
		if !ok {
			t.Errorf("loomshed.InterruptPolicies has no entry for row %q", rowName)
			continue
		}

		// The exception is derived from the engine name, not kept by hand,
		// so a row that changes adapter cannot silently keep the wrong policy.
		// It applies to Weaver, the only implementer the engine builds.
		if engineName == "Implementer" {
			if policy != shedverbs.InterruptPolicyHandback {
				t.Errorf("row %q (engine %q) policy = %q; want %q", rowName, engineName, policy, shedverbs.InterruptPolicyHandback)
			}
			continue
		}

		if policy != shedverbs.InterruptPolicyReinvoke {
			t.Errorf("row %q (engine %q) policy = %q; want %q", rowName, engineName, policy, shedverbs.InterruptPolicyReinvoke)
		}
	}
	// The pawl recipe's rows are absent from wantProducerTable and spawn no agent of their own.
	for _, row := range wantPawlRows() {
		if policy := loomshed.InterruptPolicies[row.name]; policy != shedverbs.InterruptPolicyReinvoke {
			t.Errorf("pawl row %q policy = %q; want %q", row.name, policy, shedverbs.InterruptPolicyReinvoke)
		}
	}
}
