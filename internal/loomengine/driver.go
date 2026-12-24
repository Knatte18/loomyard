// driver.go resolves the driver role's model-spec into the model choice of the loom driver session.
// The choice carries no timeout: nothing waits on the driver session, so a timeout key would configure nothing.
// It also pins the role names of the strands a loom bootstrap adds: the driver's and the status strand's.

package loomengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// LoomDriverStrandName is the stable role the hub addresses as "<slug>:driver" for the loom driver session's strand.
// It is pinned because an add has no upsert semantics,
// and an add whose explicit role another strand already holds is refused.
// Every add and every lookup must use this exact constant,
// or a re-entrant bootstrap misses the driver already running and its add is refused.
const LoomDriverStrandName = agentname.RoleDriver

// LoomStatusStrandName is the role of the strand `lym loom start` adds to draw a run's gate checklist.
// Every add and lookup must use this constant,
// because an add is refused when another strand already holds its explicit role.
const LoomStatusStrandName = "loom-status"

// IsDriverStrand reports whether a strand recorded under name is the run's driver, by the driver role.
func IsDriverStrand(name string) bool {
	return agentname.Matches(name, LoomDriverStrandName)
}

// ResolveDriver returns the ModelChoice of the driver role's model-spec in cfg, resolved through reg.
// An empty cfg.Driver gives the zero ModelChoice (default engine, provider defaults) with a nil error:
// it means "defer to the engine default".
func ResolveDriver(cfg Config, reg modelspec.Registry) (shuttleengine.ModelChoice, error) {
	if cfg.Driver == "" {
		return shuttleengine.ModelChoice{}, nil
	}

	spec, err := modelspec.Parse(cfg.Driver)
	if err != nil {
		return shuttleengine.ModelChoice{}, fmt.Errorf("loom: ResolveDriver: driver role model-spec: %w", err)
	}
	resolved, err := reg.Resolve(spec)
	if err != nil {
		return shuttleengine.ModelChoice{}, fmt.Errorf("loom: ResolveDriver: driver role model-spec: %w", err)
	}

	return shuttleengine.NewModelChoice(resolved), nil
}
