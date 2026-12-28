// entries_simple.go implements the constructors of registry rows that take no Config key.

package shedrecipe

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/preflightshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// preflightEntry is the Constructor for the "Preflight" registry row.
// It takes no Config key and returns the row's producer over Env.Cwd, which must be absolute.
// The producer's checks are the Env fields named Preflight<check>.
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

// landingRowDeps returns a copy of env.Landing whose GateKey is the row name in lower case.
func landingRowDeps(row RowIdentity, env Env) landingshed.Deps {
	deps := env.Landing
	deps.GateKey = strings.ToLower(row.Name)
	return deps
}

// finalizeEntry builds the producer of the "Finalize" registry row over env.Landing.
// The gate it runs after its merge-in is the key of the hub's gate.yaml that is the row name in lower case.
//
// The registry key "Finalize" must match the producer's own identity, which a coverage-guard test pins.
func finalizeEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	if err := configRejectUnknown(cfg); err != nil {
		return nil, err
	}
	fz, err := landingshed.NewFinalize(landingRowDeps(row, env))
	if err != nil {
		return nil, fmt.Errorf("shedrecipe: Finalize: %w", err)
	}
	return fz, nil
}

// stubEntry is the Constructor for the "Stub" registry row.
// It takes no Config key, needs no Env field and returns a stub producer under the row's name.
func stubEntry(row RowIdentity, cfg Config, _ Env) (shedengine.ShedProducer, error) {
	if err := configRejectUnknown(cfg); err != nil {
		return nil, err
	}
	return loomshed.NewStub(row.Name), nil
}
