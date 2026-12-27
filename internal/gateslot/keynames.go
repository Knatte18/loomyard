// keynames.go renders the full name of a gate.yaml key.

package gateslot

import (
	"cmp"

	"github.com/Knatte18/loomyard/internal/configengine"
)

// configModule is the config module whose file is gate.yaml.
const configModule = "gate"

// busyQuitSecKey is the gate.yaml key of the CPU watchdog.
const busyQuitSecKey = "busy_quit_sec"

// formatKey is the gate.yaml key that turns on or off a run's format step, the formatting of a card fixer's files,
// and the formatting of a rewritten block's source files by `lym rewrite check`.
const formatKey = "format"

// The gate.yaml keys of a run's removal of unused imports.
const (
	// unusedImportsRemoveKey turns the removal on or off.
	unusedImportsRemoveKey = "unused_imports.remove"
	// unusedImportsLeavePathsKey lists the path patterns the removal leaves alone.
	unusedImportsLeavePathsKey = "unused_imports.leave_paths"
)

// LanguagesKey is the gate.yaml key that lists the hub's languages.
// It maps the name of each language's row to what the hub declares for that language.
const LanguagesKey = "languages"

// BuildKey is the key of one language's or one tier's mapping that holds its build step.
// It is also a retired top-level gate.yaml key, which held the build step of every tier with none of its own.
const BuildKey = "build"

// tiersKey is the gate.yaml key that holds the tiers.
const tiersKey = "tiers"

// TierDiffOnlyLeaf is the key of one tier's mapping that narrows the tier to its change under a gate key of scope all.
const TierDiffOnlyLeaf = "diff_only"

// TierWatchPathsLeaf is the key of one tier's mapping that lists the paths whose change runs the tier at a task gate.
const TierWatchPathsLeaf = "watch_paths"

// TierInputPathsLeaf is the key of one tier's mapping that lists the files its tests read with no import that shows it.
const TierInputPathsLeaf = "input_paths"

// tierBilledLeaf is the key of the mapping of the tier numbered BilledTier that says whether it is billed.
const tierBilledLeaf = "billed"

// tierTmuxLeaf is the key of one tier's mapping that says whether the tier's tests drive a tmux server.
const tierTmuxLeaf = "tmux"

// tierCommandLeaf is the key of one tier's mapping that holds the tier's command.
const tierCommandLeaf = "command"

// tierAllTargetsLeaf is the key of one tier's mapping that holds the targets of a whole run.
const tierAllTargetsLeaf = "all_targets"

// GatesKey is the gate.yaml key that holds the gate keys.
const GatesKey = "gates"

// ScoperKey is the key of one tier's mapping that names the tier's language.
// It is also a retired top-level gate.yaml key, which named the hub's main language.
const ScoperKey = "scoper"

// FarmKey is the gate.yaml mapping that holds the farm's keys.
const FarmKey = "farm"

// FarmEnabledKey is the gate.yaml key that alone decides whether the hub's code may leave this machine for a farm.
const FarmEnabledKey = "farm.enabled"

// FarmPackagesKey is the gate.yaml key of the OS packages a tier run of the hub needs on the farm.
const FarmPackagesKey = "farm.packages"

// FarmToolchainsKey is the gate.yaml key of the languages no tier names whose toolchains a farm run needs on PATH.
const FarmToolchainsKey = "farm.toolchains"

// FarmStorageKey is the gate.yaml key of where a farm keeps the hub's files: on its disk or in its RAM.
const FarmStorageKey = "farm.storage"

// FarmTierParallelKey is the gate.yaml mapping of each farm machine's parallel for each tier it names.
const FarmTierParallelKey = "farm.tier_parallel"

// retiredFarmSlotsKey is the retired gate.yaml key that named the run slots a start of the farm's server offered.
// A farm machine's own pool sizes its runs, so no loader reads the key.
const retiredFarmSlotsKey = "farm.slots"

// The retired gate.yaml keys that a file keeps for a machine on an older build, which no loader reads.
const (
	// retiredFarmListenKey named a farm listener address.
	retiredFarmListenKey = "farm.listen"
	// retiredFarmSSHKey named a farm SSH destination.
	retiredFarmSSHKey = "farm.ssh"
	// retiredFarmTransportKey named a farm transport.
	retiredFarmTransportKey = "farm.transport"
	// retiredFarmPeersKey listed the peer machines the hub's code could go to.
	retiredFarmPeersKey = "farm.peers"
)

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

// LanguagesKeyName returns the full name of the gate.yaml key that lists the hub's languages.
func LanguagesKeyName() string {
	return keyName(LanguagesKey)
}

// LanguageBuildKeyName returns the full name of the gate.yaml key that holds the build step of the row named language.
// With no name it is the form the key has for any language.
func LanguageBuildKeyName(language string) string {
	return keyName(languageBuildPath(language))
}

// languageBuildPath returns the path inside gate.yaml of the build step of the row named language, or of any for no name.
func languageBuildPath(language string) string {
	return LanguagesKey + "." + cmp.Or(language, "<language>") + "." + BuildKey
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

// FarmEnabledKeyName returns the full name of the gate.yaml key that turns the hub's farm on.
func FarmEnabledKeyName() string {
	return keyName(FarmEnabledKey)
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

// TimeoutKeyName returns the full name of the gate.yaml key bounding the run named run: a tier or a build step's name.
func TimeoutKeyName(run string) string {
	mapping := tierKeyName(run)
	if build, named := buildNamed(run); named {
		mapping = build.KeyName()
	}
	return mapping + ".timeout_min"
}
