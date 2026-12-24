// build_engines_test.go tests that every registered engine, those with the most complex config shapes included,
// is buildable from a recipe given a sufficiently filled environment.
// The test is not filesystem-free.

package shedbuild

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/testkit/envkit"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// engineMinimalConfig maps each engine name to the minimal Config its row needs to build.
// An engine it omits needs no Config value, so none is given;
// a non-empty block on an engine with no keys is an error from its constructor.
// The MultiLLM seats take the "opus" model alias, one of the test environment's models.
// advisorStencilName and leadStencilName name the MultiLLM advisor's and lead's stencils;
// the lead's includes seat-directive-chair.
func engineMinimalConfig(advisorStencilName, leadStencilName, rubricStencilName string) map[string]map[string]any {
	return map[string]map[string]any{
		"AheadCheck": {
			"model_setting":          "arras.plan_ahead.check_model",
			"fallback_model_setting": "arras.plan.reviewer_model",
			"snapshot_wait_setting":  "arras.plan_ahead.snapshot_wait_min",
		},
		"DependencyAwait": {
			"phase": "after-plan",
		},
		"Bouncer": {
			"run_subdir":     "review-segment",
			"artifact_paths": []string{"out/artifact.md"},
			"rubric_stencil": rubricStencilName,
		},
		"BurlerReview": {
			"run_subdir": "review-segment",
			"profile":    map[string]any{"rubric": "a rubric"},
		},
		"BurlerFix": {
			"run_subdir": "review-segment",
			"review_row": "Row-Burler-Review",
			"profile":    map[string]any{"fix-scope": "source"},
		},
		"Command": {
			"command": "batten.open_window_command",
		},
		"HardenFix": {
			"run_subdir": "review-segment",
			"review_row": "Row-Burler-Review",
			"profile":    map[string]any{"fix-scope": "source"},
		},
		"DriftBaseline": {
			"subject": "decision-record",
		},
		"DriftExpect": {
			"subject": "decision-record",
			"gates":   []any{map[string]any{"name": "expectation", "attempts": 3}},
		},
		"DriftVerify": {
			"subject": "decision-record",
			"gates":   []any{map[string]any{"name": "judgement", "attempts": 3}},
		},
		"PRReview": {},
		"MultiLLM": {
			"role":    "coverage",
			"segment": "plan",
			"seats": []any{
				map[string]any{
					"stencil": leadStencilName,
					"model":   "opus",
					"inputs":  []string{"out/advisor.md"},
					"outputs": []string{"out/chair.md"},
				},
				map[string]any{
					"name":    "advisor-1",
					"stencil": advisorStencilName,
					"model":   "opus",
					"outputs": []string{"out/advisor.md"},
				},
			},
		},
	}
}

func TestBuild_EveryRegisteredEngineBuilds(t *testing.T) {
	tiergate.Require(t, 0)
	env := envkit.FullEnv(t)

	const advisorStencil = "advisor-coverage"
	const bouncerRubricStencil = "bouncer-coverage"
	const multiLLMLeadStencil = "multillm-lead-coverage"
	stencilkit.SeedInto(t, env.StencilsDir)
	writeStencilFile(t, env.StencilsDir, multiLLMLeadStencil, `{{template "seat-directive-chair"}}`+"\n")
	writeStencilFile(t, env.StencilsDir, advisorStencil, "Body text with no markers.\n")
	writeStencilFile(t, env.StencilsDir, bouncerRubricStencil, "Rubric body with no markers.\n")

	configByEngine := engineMinimalConfig(advisorStencil, multiLLMLeadStencil, bouncerRubricStencil)

	// A review engine's row needs a segment with settings, and the environment holds them for Plan-Review and Harden-Review.
	reviewSegments := map[string]string{"Bouncer": "Plan-Review", "BurlerReview": "Plan-Review", "BurlerFix": "Plan-Review", "HardenFix": "Harden-Review"}

	// The names come from the registry, not a local list,
	// so that a newly registered engine fails this test until the fixture covers it.
	for _, name := range shedrecipe.Names() {
		name := name
		t.Run(name, func(t *testing.T) {
			row := Row{Name: "Row-" + name, Engine: name, Segment: reviewSegments[name], Config: configByEngine[name]}
			if name == shedrecipe.EngineBlock {
				row.BlockGate = shedrecipe.BlockGateAlways
			}
			r := Recipe{Producers: []Row{row}}
			defs, err := Build(r, env)
			if err != nil {
				t.Fatalf("Build() for engine %q: error = %v; want nil", name, err)
			}
			if len(defs) != 1 {
				t.Fatalf("Build() for engine %q: returned %d defs; want 1", name, len(defs))
			}
			if defs[0].Producer == nil {
				t.Fatalf("Build() for engine %q: Producer = nil; want non-nil", name)
			}
		})
	}
}
