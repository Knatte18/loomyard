// preflightgate.go holds the gate config check every loom run's Preflight row runs before any agent row.

package loomcli

import (
	"errors"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// preflightGate returns the Preflight check of the gate config under the hub's config dirs, read at each call.
// It refuses a hub that declares gate tiers but no tier0, on which every agent's lym gate test call is refused,
// so the run stops before an agent row spends tokens on work it cannot test.
// A hub that declares no tier passes, since a fresh hub with no tests yet runs its gates with lints alone.
// An absent gate.yaml passes too: every gate call refuses it with its own way forward.
// Any other load failure is returned, since every gate call of the run would meet it as well.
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
