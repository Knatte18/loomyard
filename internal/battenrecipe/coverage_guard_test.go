// coverage_guard_test.go checks battenRowEngines, this package's row-to-engine table, against the rows New builds,
// in both directions.
// It carries no closed-coverage assertion over shedrecipe.Names(): one here would fail on the other consumer's engines.

package battenrecipe

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// battenRowEngines maps each batten row name to the name of the engine that backs it.
var battenRowEngines = map[string]string{
	NameWorktreeCreate:   "WorktreeCreate",
	NameSeedChild:        "SeedChild",
	NameOpenWindow:       "Command",
	NameSeedIDE:          "Command",
	NameOpenIDE:          "Command",
	NameRunShed:          "InnerRun",
	NameCloseWindow:      "Command",
	NameLand:             "Land",
	NameWorktreeTeardown: "WorktreeTeardown",
}

func TestCoverageGuard_EveryBattenRowHasAnEngine(t *testing.T) {
	tiergate.Require(t, 0)
	env, paths := testEnv(t)
	shed, err := New(env, paths)
	if err != nil {
		t.Fatalf("New() error = %v, want nil", err)
	}

	rowNames := make(map[string]bool, len(shed.Producers))
	for _, p := range shed.Producers {
		rowNames[p.Name] = true
		// A row added to the recipe before its consuming code lands fails here.
		if _, ok := battenRowEngines[p.Name]; !ok {
			t.Errorf("New() row %q has no entry in battenRowEngines", p.Name)
		}
	}

	for rowName, engineName := range battenRowEngines {
		if !rowNames[rowName] {
			t.Errorf("battenRowEngines names row %q, which New() does not have", rowName)
		}
		if _, err := shedrecipe.Lookup(engineName); err != nil {
			t.Errorf("Lookup(%q) (engine for row %q) error = %v, want nil", engineName, rowName, err)
		}
	}
}
