// samplerrecipe_test.go covers New over the sampler recipe: its row path and its entry gates.
// It also covers Finalize's lack of a reroute edge and the engine-row accessor.

package loomrecipe

import (
	"maps"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/envkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestSamplerRecipe asserts the sampler recipe builds under the loom contract;
// it walks Preflight to Finalize on the Done edges.
// It also asserts that the three Code-Review rows are left out unless sampler.code_review holds;
// that Describe, PR-Review and Finalize are left out only when sampler.land is off, whatever the perch does;
// that Finalize declares no reroute; and that the session row is found by engine.
func TestSamplerRecipe(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("on_done path", func(t *testing.T) {
		t.Parallel()
		rows, err := Rows(shedrun.RecipeSampler)
		if err != nil {
			t.Fatalf("Rows(%q) error = %v; want nil", shedrun.RecipeSampler, err)
		}
		next := map[string]string{}
		for _, row := range rows {
			next[row.Name] = row.OnDone
		}
		var got []string
		for row := rows[0].Name; row != ""; row = next[row] {
			got = append(got, row)
		}
		want := []string{
			loomshed.NamePreflight, loomshed.NameRecordWrite,
			loomshed.NameDriftBaseline, loomshed.NameDriftAwait, loomshed.NameDriftExpect,
			loomshed.NameSamplerSession, loomshed.NameDriftVerify, loomshed.NameCodeBouncer, loomshed.NameDriftRecheck,
			loomshed.NameDescribe, loomshed.NamePRReview, loomshed.NameFinalize,
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("sampler on_done path = %v; want %v", got, want)
		}
	})

	t.Run("code review perch and landing gates", func(t *testing.T) {
		t.Parallel()
		gated := map[string][]string{
			"code_review": {loomshed.NameCodeBouncer, loomshed.NameCodeBurlerReview, loomshed.NameCodeBurlerFix},
			"land":        {loomshed.NameDescribe, loomshed.NamePRReview, loomshed.NameFinalize},
		}
		for _, set := range []map[string]bool{{}, {"code_review": true}, {"land": false}, {"code_review": true, "land": false}} {
			env, paths := testEnv(t)
			env.Setting = func(module, key string) (any, error) {
				if value, ok := set[key]; ok && module == "sampler" {
					return value, nil
				}
				return envkit.TemplateSetting(module, key)
			}
			setCodeBudget(&env, 0)
			shed, err := New(shedrun.RecipeSampler, env, paths)
			if err != nil {
				t.Fatalf("New(sampler) with %v error = %v; want nil", set, err)
			}
			want := map[string]bool{"code_review": false, "land": true}
			maps.Copy(want, set)
			for key, rows := range gated {
				for _, row := range rows {
					def := producerDef(t, shed, row)
					if def.EntryGate == nil {
						t.Fatalf("%s EntryGate = nil; want a gate on sampler.%s", row, key)
					}
					if holds, _, err := def.EntryGate(); err != nil || holds != want[key] {
						t.Errorf("%s EntryGate() with %v = %v, %v; want %v, nil", row, set, holds, err, want[key])
					}
				}
			}
			if def := producerDef(t, shed, loomshed.NameFinalize); def.OnReroute != "" {
				t.Errorf("%s OnReroute = %q; want none", loomshed.NameFinalize, def.OnReroute)
			}
		}
	})

	t.Run("engine row", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			recipe  string
			wantRow string
			wantOK  bool
		}{
			{shedrun.RecipeSampler, loomshed.NameSamplerSession, true},
			{shedrun.RecipeDarn, "", false},
		}
		for _, tt := range tests {
			row, ok, err := EngineRow(tt.recipe, "SamplerSession")
			if err != nil || row != tt.wantRow || ok != tt.wantOK {
				t.Errorf("EngineRow(%q, SamplerSession) = %q, %v, %v; want %q, %v, nil", tt.recipe, row, ok, err, tt.wantRow, tt.wantOK)
			}
		}
		if _, _, err := EngineRow("no-such-recipe", "SamplerSession"); err == nil {
			t.Errorf("EngineRow(no-such-recipe) error = nil; want a refusal")
		}
	})
}
