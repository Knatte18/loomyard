// keynames.go renders the full name of a gate.yaml key.

package gateslot

import "github.com/Knatte18/loomyard/internal/configengine"

// configModule is the config module whose file is gate.yaml.
const configModule = "gate"

// busyQuitSecKey is the gate.yaml key the CPU watchdog reads.
const busyQuitSecKey = "busy_quit_sec"

// formatKey is the gate.yaml key that turns a run's format step, and the formatting of a card fixer's files, on or off.
const formatKey = "format"

// The gate.yaml keys of a run's removal of unused imports.
const (
	// unusedImportsRemoveKey turns the removal on or off.
	unusedImportsRemoveKey = "unused_imports.remove"
	// unusedImportsLeavePathsKey lists the path patterns the removal leaves alone.
	unusedImportsLeavePathsKey = "unused_imports.leave_paths"
)

// BuildKey is the gate.yaml key that holds the hub's build step.
const BuildKey = "build"

// tiersKey is the gate.yaml key that holds the tiers.
const tiersKey = "tiers"

// TierDiffOnlyLeaf is the key of one tier's mapping that narrows the tier to its change under a gate key of scope all.
const TierDiffOnlyLeaf = "diff_only"

// TierWatchPathsLeaf is the key of one tier's mapping that lists the paths whose change runs the tier at a task gate.
const TierWatchPathsLeaf = "watch_paths"

// tierCommandLeaf is the key of one tier's mapping that holds the tier's command.
const tierCommandLeaf = "command"

// tierAllTargetsLeaf is the key of one tier's mapping that holds the targets of a whole run.
const tierAllTargetsLeaf = "all_targets"

// GatesKey is the gate.yaml key that holds the gate keys.
const GatesKey = "gates"

// ScoperKey is the gate.yaml key that names the hub's language row.
const ScoperKey = "scoper"

// FarmKey is the gate.yaml mapping that holds the farm's keys.
const FarmKey = "farm"

// FarmEnabledKey is the gate.yaml key that lets the hub send tier runs to a farm.
const FarmEnabledKey = "farm.enabled"

// FarmListenKey is the gate.yaml key of this machine's farm listener address.
const FarmListenKey = "farm.listen"

// FarmSSHKey is the gate.yaml key of the SSH destination this machine starts the farm's server at.
const FarmSSHKey = "farm.ssh"

// FarmPeersKey is the gate.yaml key of the peer machine names the hub's code may go to, in preference order.
const FarmPeersKey = "farm.peers"

// FarmTransportKey is the gate.yaml key of how a farm reaches this machine's farm listener.
const FarmTransportKey = "farm.transport"

// FarmPackagesKey is the gate.yaml key of the OS packages a tier run of the hub needs on the farm.
const FarmPackagesKey = "farm.packages"

// FarmToolchainsKey is the gate.yaml key of the languages besides the hub's own.
// A farm run needs their toolchains on PATH.
const FarmToolchainsKey = "farm.toolchains"

// FarmTierParallelKey is the gate.yaml mapping of each farm machine's parallel for each tier it names.
const FarmTierParallelKey = "farm.tier_parallel"

// retiredFarmSlotsKey is the retired gate.yaml key that named the run slots a start of the farm's server offered.
// The caps a farm machine approves its peers with size its pool, so no loader reads the key.
const retiredFarmSlotsKey = "farm.slots"

// The gate.yaml keys of the path risk ranking.
const (
	// RiskKey is the gate.yaml mapping that holds the path risk ranking.
	RiskKey = "risk"
	// RiskHighPathsKey lists the path patterns whose change makes a task's change high risk.
	RiskHighPathsKey = "risk.high_paths"
	// RiskLowPathsKey lists the path patterns a low-risk change stays inside.
	RiskLowPathsKey = "risk.low_paths"
	// RiskHighProfileKey names the run profile a high-risk run takes its Code-Review settings from.
	RiskHighProfileKey = "risk.high_profile"
	// RiskLowProfileKey names the run profile a low-risk run takes its Code-Review settings from.
	RiskLowProfileKey = "risk.low_profile"
)

// keyName returns the full name of the gate.yaml key at path.
func keyName(path string) string {
	return configengine.KeyName(configModule, path)
}

// BuildKeyName returns the full name of the gate.yaml key that holds the hub's build step.
func BuildKeyName() string {
	return keyName(BuildKey)
}

// RiskProfileKeyName returns the full name of the gate.yaml key that names level's run profile, empty for RiskNone.
func RiskProfileKeyName(level RiskLevel) string {
	switch level {
	case RiskHigh:
		return keyName(RiskHighProfileKey)
	case RiskLow:
		return keyName(RiskLowProfileKey)
	}
	return ""
}

// RiskHighPathsKeyName returns the full name of the gate.yaml key that lists the high-risk path patterns.
func RiskHighPathsKeyName() string {
	return keyName(RiskHighPathsKey)
}

// RiskLowPathsKeyName returns the full name of the gate.yaml key that lists the low-risk path patterns.
func RiskLowPathsKeyName() string {
	return keyName(RiskLowPathsKey)
}

// FarmPeersKeyName returns the full name of the gate.yaml key of the peer machines the hub's runs may go to.
func FarmPeersKeyName() string {
	return keyName(FarmPeersKey)
}

// FarmEnabledKeyName returns the full name of the gate.yaml key that lets the hub send tier runs to a farm.
func FarmEnabledKeyName() string {
	return keyName(FarmEnabledKey)
}

// FarmListenKeyName returns the full name of the gate.yaml key of the address the hub's farm listener binds.
func FarmListenKeyName() string {
	return keyName(FarmListenKey)
}

// FarmSSHKeyName returns the full name of the gate.yaml key of the SSH destination of the hub's farm machine.
func FarmSSHKeyName() string {
	return keyName(FarmSSHKey)
}

// ReleaseGateKeyName returns the full name of the gate.yaml key a signing production deploy runs before any install.
func ReleaseGateKeyName() string {
	return keyName(GatesKey + "." + ReleaseGateKey)
}

// RiskKeyName returns the full name of the gate.yaml mapping that holds the path risk ranking.
func RiskKeyName() string {
	return keyName(RiskKey)
}

// tierKeyName returns the full name of the gate.yaml mapping of the tier named tier.
func tierKeyName(tier string) string {
	return keyName(tiersKey + "." + tier)
}

// TimeoutKeyName returns the full name of the gate.yaml key bounding the run named tier, a tier or the build.
func TimeoutKeyName(tier string) string {
	if tier == buildTierName {
		return keyName("build.timeout_min")
	}
	return keyName("tiers." + tier + ".timeout_min")
}
