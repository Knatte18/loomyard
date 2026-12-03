// keynames.go declares the gate.yaml key paths the package's texts cite and renders a key's full name.

package gatecli

import (
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gaterun"
)

// configModule is the config module whose file is gate.yaml.
const configModule = gaterun.ConfigModule

// The gate.yaml key paths that texts cite.
const (
	busyQuitSecKey  = gaterun.BusyQuitSecKey
	memoryQuitMBKey = gaterun.MemoryQuitMBKey
	inertPathsKey   = "inert_paths"
	refuseRawKey    = "refuse_raw"
	scoperKey       = "scoper"
	gatesKey        = "gates"
	tiersKey        = gaterun.TiersKey
	// The keys of one tier's mapping that texts cite.
	tierDirLeaf         = "dir"
	tierMemoryMBLeaf    = gaterun.TierMemoryMBLeaf
	tierTimeoutMinLeaf  = "timeout_min"
	tierFilterLeaf      = "filter"
	tierDiffOnlyLeaf    = "diff_only"
	tierResultsLeaf     = "results"
	tierSharedBuildLeaf = "shared_build"
	tierFarmLeaf        = "farm"
)

// keyName returns the full name of the gate.yaml key at path.
func keyName(path string) string {
	return configengine.KeyName(configModule, path)
}

// tierKey returns the full name of the gate.yaml mapping of the tier named tier.
func tierKey(tier string) string {
	return keyName(tiersKey + "." + tier)
}

// tierKeyName returns the full name of the key leaf of the gate.yaml tier named tier.
func tierKeyName(tier, leaf string) string {
	return keyName(tiersKey + "." + tier + "." + leaf)
}
