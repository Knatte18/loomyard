// entries_simple.go implements the constructors of the registry rows that take at most one Config key:
// preflightEntry, finalizeEntry and stubEntry.

package shedrecipe

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/preflightshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// preflightEntry is the Constructor for the "Preflight" registry row.
// It validates Env.Cwd and returns preflightshed.NewPreflightWithChecks(name, env.Cwd, checks);
// its checks are the Env fields named Preflight<check>, one per field of preflightshed.Checks.
func preflightEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	if err := configRejectUnknown(cfg); err != nil {
		return nil, err
	}
	if err := requireAbsRoot("Preflight", "Cwd", env.Cwd); err != nil {
		return nil, err
	}
	checks := preflightshed.Checks{Batcher: env.PreflightBatcher, Stencils: env.PreflightStencils, Drift: env.PreflightDrift, Gate: env.PreflightGate, Harden: env.PreflightHarden}
	return preflightshed.NewPreflightWithChecks(row.Name, env.Cwd, checks), nil
}

// landingRowDeps returns a copy of env.Landing whose GateKey is the key the row's optional "gate_key" string names.
// When the row names no key, or an empty one, GateKey is the row name in lower case.
// The copy keeps Env run-wide: each landing row sets its own key on its own Deps.
// A non-string "gate_key" is refused naming the entry, the row, the key and the way forward.
// "gate_key" selects only which key of the hub's gate.yaml the row runs,
// and the key's tiers and scope stay hub-file only.
func landingRowDeps(entry string, row RowIdentity, cfg Config, env Env) (landingshed.Deps, error) {
	gateKey := strings.ToLower(row.Name)
	if raw, ok := cfg["gate_key"]; ok {
		named, isString := raw.(string)
		if !isString {
			return landingshed.Deps{}, fmt.Errorf("shedrecipe: %s: row %q config key %q must be a string, got %T; way forward: set %q to the name of a key of %s, a string, or remove it to run the key named for the row", entry, row.Name, "gate_key", raw, "gate_key", configengine.KeyName("gate", "gates"))
		}
		if named != "" {
			gateKey = named
		}
	}
	deps := env.Landing
	deps.GateKey = gateKey
	return deps, nil
}

// finalizeEntry is the Constructor for the "Finalize" registry row.
// It returns landingshed.NewFinalize over a copy of env.Landing whose GateKey is the row's,
// and it wraps that constructor's own error with this package's error-text prefix rather than surfacing it raw.
//
// The optional "gate_key" string names the key of the hub's gate.yaml the row runs after its merge-in.
// Without it, or with an empty one, the key is the row name in lower case.
// Finalize's own identity is the constant finalizeName in internal/landingshed.
// The coverage-guard test in internal/loomrecipe/coverage_guard_test.go pins the registry key of this row:
// the registry key "Finalize" must match that constant.
//
// It validates no Env field of its own:
// landingshed.NewFinalize already rejects the nil closures in landingshed.Deps.
func finalizeEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	if err := configRejectUnknown(cfg, "gate_key"); err != nil {
		return nil, err
	}
	deps, err := landingRowDeps("Finalize", row, cfg, env)
	if err != nil {
		return nil, err
	}
	fz, err := landingshed.NewFinalize(deps)
	if err != nil {
		return nil, fmt.Errorf("shedrecipe: Finalize: %w", err)
	}
	return fz, nil
}

// stubEntry is the Constructor for the "Stub" registry row.
// It validates no Env field and returns loomshed.NewStub(name).
func stubEntry(row RowIdentity, cfg Config, _ Env) (shedengine.ShedProducer, error) {
	if err := configRejectUnknown(cfg); err != nil {
		return nil, err
	}
	return loomshed.NewStub(row.Name), nil
}
