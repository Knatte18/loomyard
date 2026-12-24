// coverage_guard_test.go checks the row-to-engine table of wantProducerTable (fixture_test.go)
// against New's real row list in both directions, and that each engine it names resolves in the registry.
// The closed-coverage direction over shedrecipe.Names() is not checked here.

package loomrecipe

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCoverageGuard_EveryLoomRowHasAnEngine(t *testing.T) {
	tiergate.Require(t, 0)
	env, paths := testEnv(t)
	shed, err := New(shedrun.RecipeTapestry, env, paths)
	if err != nil {
		t.Fatalf("New() error = %v, want nil", err)
	}

	engines := rowEngines()
	rowNames := make(map[string]bool, len(shed.Producers))
	for _, p := range shed.Producers {
		rowNames[p.Name] = true
		if _, ok := engines[p.Name]; !ok {
			t.Errorf("New() row %q has no entry in wantProducerTable", p.Name)
		}
	}

	for rowName, engineName := range engines {
		if !rowNames[rowName] {
			t.Errorf("wantProducerTable names row %q, which New() does not have", rowName)
		}
		if _, err := shedrecipe.Lookup(engineName); err != nil {
			t.Errorf("Lookup(%q) (engine for row %q) error = %v, want nil", engineName, rowName, err)
		}
	}
}

// TestCoverageGuard_FinalizeRowNameMatchesItsProducerIdentity asserts the row exists.
// The row is loomshed.NameFinalize in the recipe's built list.
// Do not rename the row: its producer's log lines and error text carry a fixed identity,
// which would then disagree with the row name.
func TestCoverageGuard_FinalizeRowNameMatchesItsProducerIdentity(t *testing.T) {
	tiergate.Require(t, 0)
	env, paths := testEnv(t)
	shed, err := New(shedrun.RecipeTapestry, env, paths)
	if err != nil {
		t.Fatalf("New() error = %v, want nil", err)
	}

	rowNames := make(map[string]bool, len(shed.Producers))
	for _, p := range shed.Producers {
		rowNames[p.Name] = true
	}

	if !rowNames[loomshed.NameFinalize] {
		t.Errorf("New() has no row named %q", loomshed.NameFinalize)
	}
}
