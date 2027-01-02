// keynames.go declares the gate.yaml key paths the package's texts cite and renders a key's full name.

package gatecli

import (
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
)

// configModule is the config module whose file is gate.yaml.
const configModule = gaterun.ConfigModule

// The gate.yaml key paths that texts cite.
const (
	busyQuitSecKey  = gaterun.BusyQuitSecKey
	memoryQuitMBKey = gaterun.MemoryQuitMBKey
	inertPathsKey   = "inert_paths"
	refuseRawKey    = "refuse_raw"
	gatesKey        = gateslot.GatesKey
	tiersKey        = gaterun.TiersKey
	// The keys of one tier's mapping that texts cite.
	scoperKey          = gateslot.ScoperKey
	tierDirLeaf        = "dir"
	tierCommandLeaf    = "command"
	tierAllTargetsLeaf = "all_targets"
	tierMemoryMBLeaf   = gaterun.TierMemoryMBLeaf
	tierTimeoutMinLeaf = "timeout_min"
	tierFilterLeaf     = "filter"
	tierDiffOnlyLeaf   = gateslot.TierDiffOnlyLeaf
	tierWatchPathsLeaf = gateslot.TierWatchPathsLeaf
	tierInputPathsLeaf = gateslot.TierInputPathsLeaf
	tierResultsLeaf    = "results"
	tierEnvLeaf        = "env"
	tierFarmLeaf       = "farm"
	tierFarmDataLeaf   = gateslot.TierFarmDataLeaf
	tierSlotsLeaf      = "slots"
	tierManualLeaf     = "manual"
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
