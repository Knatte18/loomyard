// preflightgate.go holds the Preflight check of every loom run's gate config, which comes before any agent row.

package loomcli

import (
	"errors"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// preflightGate returns the Preflight check of the gate config under the hub's config dirs, read at each call.
// It refuses a hub that declares gate tiers but no tier0,
// so the run stops before an agent row spends tokens on work it cannot test.
// A hub that declares no tier, such as a fresh hub with no tests yet, passes.
// An absent gate.yaml passes too.
func preflightGate(location *lymcwd.Location) func() error {
	return func() error {
		cfg, err := gateslot.LoadConfig(fabricengine.ConfigDirs(location))
		if errors.Is(err, gateslot.ErrConfigAbsent) {
			return nil
		}
		if err != nil {
			return err
		}
		return cfg.RequireTier0()
	}
}
