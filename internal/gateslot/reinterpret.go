// reinterpret.go carries a hub's gate.yaml across the retirement of the harden-live-copies gate key.
// It also carries the file across the move of the darn-write and code-burler-fix keys to scope own.
// It also carries the file across the widening of the risk profile keys from the bounce budget to every loom.code key.
// It also flags a farm tier_parallel entry left in the shape that keyed counts by tier alone.

package gateslot

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
)

// RetiredCopiesReinterpretationID names the change that retired the harden-live-copies gate key.
const RetiredCopiesReinterpretationID = "gate-harden-live-copies-retired"

// RetireHardenLiveCopies carries a hub gate.yaml across the retirement of its gates.harden-live-copies entry.
// The hardener's concurrent copies now run under gates.harden-live, which must name one tier below BilledTier.
// An entry that equals that one tier is removed, since harden-live already says the same.
// An entry that stops the whole gate config loading is removed whatever its tiers.
// It does so when the gate config's own entry check refuses it, a scope-less entry included;
// when its tiers differ from harden-live's one tier, the removal is also flagged with the way forward for harden-live.
// Any other entry that differs is left in place, as harden-live keeps its own value, and is flagged with the way forward.
// A file with no such entry is returned unchanged.
// The worktrees argument is unused, as the rewrite judges the file alone.
func RetireHardenLiveCopies(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	var document yaml.Node
	if err := yaml.Unmarshal(existing, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the gate config: %w", err)
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		return existing, nil, nil, nil
	}
	gates := mappingValue(document.Content[0], "gates")
	if gates == nil || gates.Kind != yaml.MappingNode {
		return existing, nil, nil, nil
	}
	at := mappingKeyIndex(gates, "harden-live-copies")
	if at < 0 {
		return existing, nil, nil, nil
	}

	copies, copiesDecode := decodeGateKey(gates.Content[at+1])
	liveTiers := []int{0}
	if live := mappingValue(gates, "harden-live"); live != nil {
		liveKey, _ := decodeGateKey(live)
		liveTiers = liveKey.Tiers
	}
	setLive := fmt.Sprintf("the hardener's copies now run under gates.harden-live, "+
		"which must name one tier below tier%d: set it with `lym config gate --set 'gates.harden-live={tiers: [<live tier>], scope: diff}'` from the prime",
		BilledTier)
	matches := len(liveTiers) == 1 && liveTiers[0] < BilledTier && slices.Equal(liveTiers, copies.Tiers)
	_, loadErr := decodeGates(map[string]yaml.Node{"harden-live-copies": *gates.Content[at+1]})
	if !matches && loadErr == nil {
		return existing, nil, []string{fmt.Sprintf(
			"gates.harden-live-copies is retired and gates.harden-live names the tiers %v, but %s, "+
				"then remove the entry, which nothing reads now, with `lym config gate --unset gates.harden-live-copies` from the prime",
			liveTiers, setLive)}, nil
	}

	gates.Content = slices.Delete(gates.Content, at, at+2)
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(&document); err != nil {
		return nil, nil, nil, fmt.Errorf("write the gate config: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return nil, nil, nil, fmt.Errorf("write the gate config: %w", err)
	}
	if matches {
		return out.Bytes(), []string{fmt.Sprintf("removed gates.harden-live-copies, which names the tier harden-live already names, tier %d", liveTiers[0])}, nil, nil
	}
	copiesNamed := fmt.Sprintf("named the tiers %v", copies.Tiers)
	if !copiesDecode {
		copiesNamed = "did not decode"
	}
	return out.Bytes(),
		[]string{"removed gates.harden-live-copies, which stopped the gate config loading"},
		[]string{fmt.Sprintf("the removed gates.harden-live-copies %s and gates.harden-live names the tiers %v; %s",
			copiesNamed, liveTiers, setLive)},
		nil
}

// OwnScopeReinterpretationID names the change that moved the darn-write and code-burler-fix keys to ScopeOwn.
const OwnScopeReinterpretationID = "gate-writer-keys-scope-own"

// ownScopeKeys are the gate keys whose template scope moved from diff to ScopeOwn.
var ownScopeKeys = []string{"darn-write", "code-burler-fix"}

// MoveWriterKeysToOwnScope moves a hub gate.yaml's darn-write and code-burler-fix keys to the template's ScopeOwn.
// A hub that tuned such a key's tiers holds the whole entry, scope diff included.
// The template's new scope therefore never reaches it.
// Each of those entries whose scope is diff gets scope own, keeping every other value.
// An entry of any other scope is the hub's own choice and is left as it is.
// A file with no such entry is returned unchanged.
// The worktrees argument is unused, as the rewrite judges the file alone.
func MoveWriterKeysToOwnScope(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	var document yaml.Node
	if err := yaml.Unmarshal(existing, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the gate config: %w", err)
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		return existing, nil, nil, nil
	}
	gates := mappingValue(document.Content[0], "gates")
	if gates == nil || gates.Kind != yaml.MappingNode {
		return existing, nil, nil, nil
	}
	for _, key := range ownScopeKeys {
		entry := mappingValue(gates, key)
		if entry == nil || entry.Kind != yaml.MappingNode {
			continue
		}
		if scope := mappingValue(entry, "scope"); scope != nil && scope.Value == scopeDiff {
			scope.Value = ScopeOwn
			rewrote = append(rewrote, fmt.Sprintf("set gates.%s.scope from %s to %s: the key's call runs the changed packages alone, and finalize runs the packages that depend on them", key, scopeDiff, ScopeOwn))
		}
	}
	if len(rewrote) == 0 {
		return existing, nil, nil, nil
	}
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(&document); err != nil {
		return nil, nil, nil, fmt.Errorf("write the gate config: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return nil, nil, nil, fmt.Errorf("write the gate config: %w", err)
	}
	return out.Bytes(), rewrote, nil, nil
}

// RiskProfileSettingsReinterpretationID names the change that made a risk level's profile lay every loom.code key.
const RiskProfileSettingsReinterpretationID = "gate-risk-profile-lays-code-settings"

// FlagRiskProfileSettings flags each non-empty gate.risk.high_profile and gate.risk.low_profile of a hub gate.yaml.
// Such a key used to give a run only the profile's Code-Review bounce budget.
// It now gives every loom.code key of the profile's block for the run's recipe, models and fans included.
// The file is never rewritten, since the hub's value is a valid choice under the new meaning.
// Each flagged line names the way forward.
// A file with no such value is returned unchanged with nothing flagged.
// The worktrees argument is unused, as the rewrite judges the file alone.
func FlagRiskProfileSettings(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	var document yaml.Node
	if err := yaml.Unmarshal(existing, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the gate config: %w", err)
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		return existing, nil, nil, nil
	}
	risk := mappingValue(document.Content[0], RiskKey)
	if risk == nil || risk.Kind != yaml.MappingNode {
		return existing, nil, nil, nil
	}
	profileKeys := []struct {
		level RiskLevel
		path  string
	}{{RiskHigh, RiskHighProfileKey}, {RiskLow, RiskLowProfileKey}}
	for _, profileKey := range profileKeys {
		level := profileKey.level
		profile := mappingValue(risk, strings.TrimPrefix(profileKey.path, RiskKey+"."))
		if profile == nil || profile.Kind != yaml.ScalarNode || profile.Tag == "!!null" || profile.Value == "" {
			continue
		}
		flagged = append(flagged, fmt.Sprintf(
			"%s names the profile %q, and a run of that level now takes every loom.code key of that profile's block for the run's recipe, "+
				"such as %s and %s, in place of its own, not only %s and %s; "+
				"way forward: drop the keys the level should not change from that profile's block with `lym config profiles` from the prime, "+
				"or point the key at another profile",
			RiskProfileKeyName(level), profile.Value,
			configengine.KeyName("loom", "code.reviewer_model"), configengine.KeyName("loom", "code.reviewer_fan"),
			configengine.KeyName("loom", "code.max_bounces"), configengine.KeyName("loom", "code.hard_max_bounces")))
	}
	return existing, nil, flagged, nil
}

// FarmTierParallelPerFarmReinterpretationID names the change that keyed gate.farm.tier_parallel by farm machine.
const FarmTierParallelPerFarmReinterpretationID = "gate-farm-tier-parallel-per-farm"

// FlagFarmTierParallelPerTier flags each gate.farm.tier_parallel entry of a hub gate.yaml that is no mapping.
// Such an entry is a count for a tier alone.
// The key used to map a tier name to a count for every farm.
// It now maps a farm machine's name to a mapping of tier name to count, and a file in the old shape fails to load.
// The file is never rewritten, since the hub's file does not know the farm machine's name.
// Each flagged line names the per-farm form as the way forward.
// A file with no such entry is returned unchanged with nothing flagged.
// The worktrees argument is unused, as the rewrite judges the file alone.
func FlagFarmTierParallelPerTier(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	var document yaml.Node
	if err := yaml.Unmarshal(existing, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the gate config: %w", err)
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		return existing, nil, nil, nil
	}
	farmKey, tierParallelKey, _ := strings.Cut(FarmTierParallelKey, ".")
	farm := mappingValue(document.Content[0], farmKey)
	if farm == nil || farm.Kind != yaml.MappingNode {
		return existing, nil, nil, nil
	}
	tierParallel := mappingValue(farm, tierParallelKey)
	if tierParallel == nil || tierParallel.Kind != yaml.MappingNode {
		return existing, nil, nil, nil
	}
	for i := 0; i+1 < len(tierParallel.Content); i += 2 {
		name, entry := tierParallel.Content[i].Value, tierParallel.Content[i+1]
		if entry.Kind == yaml.MappingNode {
			continue
		}
		flagged = append(flagged, fmt.Sprintf(
			"%s holds %q, which is no mapping of tier name to count, and the key now names a farm machine whose value is one; "+
				"way forward: when it is a count for the tier %q, move it under the farm machine's name, as %s, with `lym config gate` from the prime; "+
				"otherwise remove the entry",
			keyName(FarmTierParallelKey+"."+name), entry.Value, name, keyName(FarmTierParallelKey+".<farm machine>."+name)))
	}
	return existing, nil, flagged, nil
}

// decodeGateKey returns the gates entry decoded and whether it decoded.
// When the entry does not decode it returns the zero GateKey, which names no tiers and no scope, and false.
func decodeGateKey(entry *yaml.Node) (GateKey, bool) {
	var key GateKey
	if err := entry.Decode(&key); err != nil {
		return GateKey{}, false
	}
	return key, true
}
