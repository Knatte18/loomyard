// roundgate.go builds the told sources of the hub's gate keys.
// The loom and darn wiring hands them to the verify gate and the landing producers.

package loomcli

import (
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
)

// gateCallSource returns a function that reads the call of a gate key.
// It loads the config over dirs at each call, so a gate.yaml edit between two calls is seen.
// A config or gate-key refusal is returned with its own way forward.
func gateCallSource(dirs configengine.Dirs) func(key string) (string, error) {
	return func(key string) (string, error) {
		cfg, err := gateslot.LoadConfig(dirs)
		if err != nil {
			return "", err
		}
		return cfg.GateCall(key)
	}
}

// gateRunsWholeLookup returns a lookup of whether a named gate has scope all.
// The lookup loads the config over dirs at each call.
func gateRunsWholeLookup(dirs configengine.Dirs) func(gate string) (bool, error) {
	return func(gate string) (bool, error) {
		cfg, err := gateslot.LoadConfig(dirs)
		if err != nil {
			return false, err
		}
		key, err := cfg.Gate(gate)
		return key.RunsWhole(), err
	}
}

// gateNarrowingTrustedLookup returns a lookup of whether a gate narrowed to the import graph may judge a change of paths.
// The lookup loads the config over dirs at each call.
func gateNarrowingTrustedLookup(dirs configengine.Dirs) func(paths []string) (bool, error) {
	return func(paths []string) (bool, error) {
		cfg, err := gateslot.LoadConfig(dirs)
		if err != nil {
			return false, err
		}
		return cfg.NarrowingTrusted(paths), nil
	}
}

// gateTiersLookup returns a lookup of a named gate's tier list that loads the config over dirs at each call.
func gateTiersLookup(dirs configengine.Dirs) func(gate string) ([]int, error) {
	return func(gate string) ([]int, error) {
		cfg, err := gateslot.LoadConfig(dirs)
		if err != nil {
			return nil, err
		}
		return cfg.TierList(gate)
	}
}
