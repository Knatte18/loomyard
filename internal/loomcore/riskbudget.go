// riskbudget.go decides the refusals and the hard cap's way forward of the Code-Review settings.
// A run takes those settings from the run profile its risk level names.

package loomcore

import (
	"fmt"
	"slices"
	"strings"
)

// UnknownRiskProfile returns the refusal of the config key key, which names profile for a risk level.
// It returns nil when known, the run profiles the hub defines, lists profile.
func UnknownRiskProfile(key, profile string, known []string) error {
	if slices.Contains(known, profile) {
		return nil
	}
	return fmt.Errorf("config key %q names unknown run profile %q (known: %s); way forward: name a known profile in it, or set it to \"\", with \"lym config gate\" from the hub's prime worktree", key, profile, strings.Join(known, ", "))
}

// RiskCapsRefusal returns the refusal of the run profile block at the config key block.
// The block is refused when its settings leave the Code-Review hard cap hard below the budget soft.
// It returns nil when hard is at least soft.
func RiskCapsRefusal(block string, soft, hard int) error {
	if hard >= soft {
		return nil
	}
	return fmt.Errorf("config key %s: leaves the Code-Review hard cap %d below its budget %d; way forward: set both caps in that block with \"lym config profiles\" from the hub's prime worktree, then re-run the verb", block, hard, soft)
}

// RiskHardCapRaise returns the way forward that raises the Code-Review hard cap of a run whose risk level takes profile.
// own is the hard cap the profile's block for recipe sets itself, and hardKey is the loom config key of that cap.
// levelKey is the config key that names profile for the run's risk level.
// It is empty when own is 0, since the cap then comes from the run's own config.
func RiskHardCapRaise(profile, recipe, hardKey, levelKey string, own int) string {
	if own <= 0 {
		return ""
	}
	return fmt.Sprintf(`run "lym config profiles --set %s.%s.%s=<n>" from the hub's prime worktree, since the run profile %s names sets the cap`, profile, recipe, hardKey, levelKey)
}
