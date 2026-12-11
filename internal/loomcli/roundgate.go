// roundgate.go builds the told sources of the hub's gate keys and of the other gate config facts the wiring hands on.
// The loom and darn wiring hands them to the verify gate and the landing producers.

package loomcli

import (
	"errors"
	"maps"
	"slices"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
)

// gateTierTags returns the sorted tier keys of cfg.
// They are the build tags the plan gates' `test-tier-unstated` check accepts.
func gateTierTags(cfg gateslot.Config) []string {
	return slices.Sorted(maps.Keys(cfg.Tiers))
}

// commentLintExtensionsSource returns a function that reads the extensions of the source files the comment lint reads.
// It loads the config over dirs at each call.
// A hub with no gate config names no language, so it answers none; any other refusal is returned.
func commentLintExtensionsSource(dirs configengine.Dirs) func() ([]string, error) {
	return func() ([]string, error) {
		cfg, err := gateslot.LoadConfig(dirs)
		if errors.Is(err, gateslot.ErrConfigAbsent) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return cfg.CommentLintExtensions(), nil
	}
}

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

// guardCallSource returns a function that reads the call of a guard pass's gate key.
// It answers "" for a key the hub's gate.yaml does not declare, and for a hub with no gate config.
// So a hub opts into a guard pass by declaring its key.
// It loads the config over dirs at each call.
// Any other config or gate-key refusal is returned with its own way forward.
func guardCallSource(dirs configengine.Dirs) func(key string) (string, error) {
	return func(key string) (string, error) {
		cfg, err := gateslot.LoadConfig(dirs)
		if errors.Is(err, gateslot.ErrConfigAbsent) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		if _, declared := cfg.Gates[key]; !declared {
			return "", nil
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
// A change the config ranks high risk is never trusted to one.
// The lookup loads the config over dirs at each call.
func gateNarrowingTrustedLookup(dirs configengine.Dirs) func(paths []string) (bool, error) {
	return func(paths []string) (bool, error) {
		cfg, err := gateslot.LoadConfig(dirs)
		if err != nil {
			return false, err
		}
		return cfg.NarrowingTrusted(paths) && cfg.RiskOf(paths) != gateslot.RiskHigh, nil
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
