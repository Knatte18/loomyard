// reinterpret.go carries a hub's gate.yaml across the retirement of the harden-live-copies gate key.
// It also carries the file across the move of the darn-write and code-burler-fix keys to scope own.
// It also carries the file across the widening of the risk profile keys from the bounce budget to every loom.code key.
// It also flags a farm tier_parallel entry left in the shape that keyed counts by tier alone.
// It also flags the risk paths and gate.tiers.<tier>.diff_only tiers whose narrowing of a gate key of scope all grew.
// It also flags the tiers of a hub under the rust scoper, which began to narrow to the crates a change reaches.
// It also carries the file across the code-burler-fix key's gain of the comments lint.
// It also flags a farm.enabled that is or may resolve to true, since true sends the hub's code to every serving farm.

package gateslot

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/langtable"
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
	gates := mappingValue(document.Content[0], GatesKey)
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
	out, err := encodeGateDocument(&document)
	if err != nil {
		return nil, nil, nil, err
	}
	if matches {
		return out, []string{fmt.Sprintf("removed gates.harden-live-copies, which names the tier harden-live already names, tier %d", liveTiers[0])}, nil, nil
	}
	copiesNamed := fmt.Sprintf("named the tiers %v", copies.Tiers)
	if !copiesDecode {
		copiesNamed = "did not decode"
	}
	return out,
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
	gates := mappingValue(document.Content[0], GatesKey)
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
			rewrote = append(rewrote, fmt.Sprintf("set gates.%s.scope from %s to %s: the key's call runs the changed packages and those whose tests name a changed embedded file's variable, and finalize runs the packages that depend on them", key, scopeDiff, ScopeOwn))
		}
	}
	if len(rewrote) == 0 {
		return existing, nil, nil, nil
	}
	out, err := encodeGateDocument(&document)
	if err != nil {
		return nil, nil, nil, err
	}
	return out, rewrote, nil, nil
}

// BurlerFixCommentsLintReinterpretationID names the change that gave the code-burler-fix key the comments lint.
const BurlerFixCommentsLintReinterpretationID = "gate-code-burler-fix-lints-comments"

// burlerFixGateKey is the gate key of a Code-Review fixer's own gate call.
const burlerFixGateKey = "code-burler-fix"

// gateLintsLeaf is the key of one gate key's mapping that lists its lint steps.
const gateLintsLeaf = "lints"

// AddCommentsLintToBurlerFix adds the comments lint to a hub gate.yaml's code-burler-fix entry.
// The row that key gates lints the change's comment lines once the fixer hands off,
// so a fixer whose own call skipped that lint met each comment finding only after another gate run.
// A hub that set the entry's lints holds the whole list, so the template's comments lint never reaches it.
// An entry whose lints list lacks comments, a null value included, gets it appended, keeping every other value.
// Such a list written through a YAML anchor or alias could be shared with another key.
// It is therefore flagged and left as it is.
// An entry with no lints key takes the template's list at load and is left as it is, as is a file with no such entry.
// The worktrees argument is unused, as the rewrite judges the file alone.
func AddCommentsLintToBurlerFix(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	var document yaml.Node
	if err := yaml.Unmarshal(existing, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the gate config: %w", err)
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		return existing, nil, nil, nil
	}
	gates := mappingValue(document.Content[0], GatesKey)
	if gates == nil || gates.Kind != yaml.MappingNode {
		return existing, nil, nil, nil
	}
	entry := mappingValue(gates, burlerFixGateKey)
	if entry == nil {
		return existing, nil, nil, nil
	}
	shared := entry.Kind == yaml.AliasNode || entry.Anchor != ""
	entry = resolveAlias(entry)
	if entry.Kind != yaml.MappingNode {
		return existing, nil, nil, nil
	}
	lints := mappingValue(entry, gateLintsLeaf)
	if lints == nil {
		return existing, nil, nil, nil
	}
	shared = shared || lints.Kind == yaml.AliasNode || lints.Anchor != ""
	lints = resolveAlias(lints)
	null := lints.Kind == yaml.ScalarNode && lints.Tag == "!!null"
	if !null && lints.Kind != yaml.SequenceNode {
		return existing, nil, nil, nil
	}
	for _, lint := range lints.Content {
		if lint.Value == LintComments {
			return existing, nil, nil, nil
		}
	}
	key := keyName(GatesKey + "." + burlerFixGateKey + "." + gateLintsLeaf)
	if shared {
		return existing, nil, []string{fmt.Sprintf(
			"%s lacks %s and is written through a YAML anchor or alias that another key may share, so the file is left as it is; "+
				"way forward: add %s to that key alone with `lym config gate` from the prime",
			key, LintComments, LintComments)}, nil
	}
	if null {
		lints.Kind, lints.Tag, lints.Value = yaml.SequenceNode, "!!seq", ""
	}
	lints.Content = append(lints.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: LintComments})
	out, err := encodeGateDocument(&document)
	if err != nil {
		return nil, nil, nil, err
	}
	return out, []string{fmt.Sprintf(
		"added %s to %s: the key's call now lints the comment lines the fix row's verify gate checks once the fixer hands off",
		LintComments, key)}, nil, nil
}

// resolveAlias returns the node an alias node names, and any other node itself.
func resolveAlias(node *yaml.Node) *yaml.Node {
	if node.Kind == yaml.AliasNode {
		return node.Alias
	}
	return node
}

// encodeGateDocument renders a rewritten gate.yaml document at the two-space indent the hub file uses.
func encodeGateDocument(document *yaml.Node) ([]byte, error) {
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(document); err != nil {
		return nil, fmt.Errorf("write the gate config: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return nil, fmt.Errorf("write the gate config: %w", err)
	}
	return out.Bytes(), nil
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

// FarmEnabledEveryFarmReinterpretationID names the change that made gate.farm.enabled the hub's one farm switch.
const FarmEnabledEveryFarmReinterpretationID = "gate-farm-enabled-names-every-farm"

// FlagFarmEnabledEveryFarm flags a gate.farm.enabled of a hub gate.yaml that is true, or that may resolve to true.
// The key used to send runs only to the machines another key listed.
// It now lets the hub's code go to every farm that serves this machine.
// A value that is no bool, such as an environment marker, may resolve to true, and its flagged line quotes it.
// The file is never rewritten, and the flagged line names the set that stops it.
// A file whose value is false or null, or that holds none, is returned unchanged with nothing flagged.
// The worktrees argument is unused, as the rewrite judges the file alone.
func FlagFarmEnabledEveryFarm(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	var file struct {
		Farm yaml.Node `yaml:"farm"`
	}
	if err := yaml.Unmarshal(existing, &file); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the gate config: %w", err)
	}
	var farm struct {
		Enabled yaml.Node `yaml:"enabled"`
	}
	if file.Farm.Kind != yaml.MappingNode || file.Farm.Decode(&farm) != nil || farm.Enabled.Kind == 0 || farm.Enabled.Tag == "!!null" {
		return existing, nil, nil, nil
	}
	found := "is true and now decides alone: the hub's code may"
	var enabled bool
	switch {
	case farm.Enabled.Decode(&enabled) != nil:
		found = fmt.Sprintf("holds %q and now decides alone: when it resolves to true the hub's code may", farm.Enabled.Value)
	case !enabled:
		return existing, nil, nil, nil
	}
	return existing, nil, []string{fmt.Sprintf(
		"%s %s go to every farm that serves this machine, whatever %s lists; "+
			"way forward: to stop it, run `lym config %s --set %s=false` from the prime",
		FarmEnabledKeyName(), found, keyName(retiredFarmPeersKey), configModule, FarmEnabledKey)}, nil
}

// DiffOnlyNarrowingReinterpretationID names a change to what moves a gate.tiers.<tier>.diff_only tier.
// That change let gate.risk and every scoper move one.
const DiffOnlyNarrowingReinterpretationID = "gate-diff-only-narrows-by-risk-and-scoper"

// FlagDiffOnlyNarrowing flags the values of a hub gate.yaml whose meaning grew with the narrowing to the diff.
// That narrowing runs a tier of a gate key of scope all over the tests its change reaches.
// A non-empty gate.risk.low_paths used to narrow only a gate key of scope diff;
// a change inside it now also runs every tier of the finalize key over the diff from the merge base.
// A non-empty gate.risk.high_paths now also runs a gate.tiers.<tier>.diff_only tier whole for a change it ranks high.
// It also keeps the landing from narrowing its gate call for such a change.
// Neither risk key is flagged under a scoper that derives no share of a diff, where no landing moves.
// A gate.tiers.<tier>.diff_only tier used to narrow only under the go scoper.
// It now narrows under every scoper that derives the tests a diff reaches.
// The file is never rewritten, since each value is a valid choice under the new meaning.
// Each flagged line names the way forward.
// A file with no such value is returned unchanged with nothing flagged.
// The worktrees argument is unused, as the rewrite judges the file alone.
func FlagDiffOnlyNarrowing(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	var document yaml.Node
	if err := yaml.Unmarshal(existing, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the gate config: %w", err)
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		return existing, nil, nil, nil
	}
	root := document.Content[0]
	diffOnlyKey := keyName(tiersKey + ".<tier>." + TierDiffOnlyLeaf)
	scoper := mappingValue(root, ScoperKey)
	if scoper == nil {
		return existing, nil, nil, nil
	}
	row, known := langtable.Shipped().Lookup(scoper.Value)
	if !known || row.Gate.Scope == langtable.ScopeWhole {
		return existing, nil, nil, nil
	}
	if risk := mappingValue(root, RiskKey); risk != nil && risk.Kind == yaml.MappingNode {
		if holdsItems(mappingValue(risk, strings.TrimPrefix(RiskLowPathsKey, RiskKey+"."))) {
			flagged = append(flagged, fmt.Sprintf(
				"%s now also makes %s run every tier over the diff from the merge base for a change inside it, as %s does; "+
					"way forward: drop each pattern whose change should run the landing tiers whole with `lym config gate` from the prime",
				RiskLowPathsKeyName(), keyName(GatesKey+"."+FinalizeGateKey), diffOnlyKey))
		}
		if holdsItems(mappingValue(risk, strings.TrimPrefix(RiskHighPathsKey, RiskKey+"."))) {
			flagged = append(flagged, fmt.Sprintf(
				"%s now also runs a tier that sets %s whole, and keeps the landing from narrowing its gate call, for a change it ranks high; "+
					"way forward: drop each pattern whose change may be judged over its diff with `lym config gate` from the prime",
				RiskHighPathsKeyName(), diffOnlyKey))
		}
	}
	tiers := mappingValue(root, tiersKey)
	if tiers == nil || tiers.Kind != yaml.MappingNode || row.Gate.Scope == langtable.ScopeGoPackages {
		return existing, nil, flagged, nil
	}
	reached := "tests"
	if row.Gate.Scope == langtable.ScopeRustCrates {
		reached = "crates"
	}
	for i := 0; i+1 < len(tiers.Content); i += 2 {
		name, tier := tiers.Content[i].Value, tiers.Content[i+1]
		var diffOnly bool
		if tier.Kind != yaml.MappingNode || mappingValue(tier, TierDiffOnlyLeaf) == nil || mappingValue(tier, TierDiffOnlyLeaf).Decode(&diffOnly) != nil || !diffOnly {
			continue
		}
		path := tiersKey + "." + name + "." + TierDiffOnlyLeaf
		flagged = append(flagged, fmt.Sprintf(
			"%s is true, and under the %s scoper a gate key of scope all now runs the tier over the %s the diff from the merge base reaches, no longer whole; "+
				"way forward: when the tier should run whole, unset it with `lym config gate --unset %s` from the prime",
			keyName(path), row.Name, reached, path))
	}
	return existing, nil, flagged, nil
}

// RustCratesNarrowingReinterpretationID names the change that made the rust scoper narrow a tier to crates.
const RustCratesNarrowingReinterpretationID = "gate-rust-scoper-narrows-to-crates"

// FlagRustCratesNarrowing flags the values of a hub gate.yaml whose meaning changed when its scoper began to narrow.
// It acts under a scoper whose row names the rust-crates scope kind, which used to run every tier whole.
// That scoper now narrows a computed, --base or --card call to the crates the change reaches;
// a tier whose command takes no targets still runs whole.
// It flags each tier with a command: a tier that takes targets as now narrowed, any other as still whole.
// It also flags the risk paths and the gate.tiers.<tier>.diff_only tiers.
// Their narrowing of a gate key of scope all now reaches the scoper's tiers too.
// The file is never rewritten, since each value is a valid choice under the new meaning.
// A file under any other scoper is returned unchanged with nothing flagged.
func FlagRustCratesNarrowing(existing []byte, worktrees []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	var document yaml.Node
	if err := yaml.Unmarshal(existing, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the gate config: %w", err)
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		return existing, nil, nil, nil
	}
	root := document.Content[0]
	scoper := mappingValue(root, ScoperKey)
	if scoper == nil {
		return existing, nil, nil, nil
	}
	row, known := langtable.Shipped().Lookup(scoper.Value)
	if !known || row.Gate.Scope != langtable.ScopeRustCrates {
		return existing, nil, nil, nil
	}
	if _, _, flagged, err = FlagDiffOnlyNarrowing(existing, worktrees); err != nil {
		return nil, nil, nil, err
	}
	tiers := mappingValue(root, tiersKey)
	if tiers == nil || tiers.Kind != yaml.MappingNode {
		return existing, nil, flagged, nil
	}
	for i := 0; i+1 < len(tiers.Content); i += 2 {
		name, tier := tiers.Content[i].Value, tiers.Content[i+1]
		var command string
		if tier.Kind != yaml.MappingNode || mappingValue(tier, tierCommandLeaf) == nil || mappingValue(tier, tierCommandLeaf).Decode(&command) != nil {
			continue
		}
		commandKey := keyName(tiersKey + "." + name + "." + tierCommandLeaf)
		if HoldsTargets(command) {
			flagged = append(flagged, fmt.Sprintf(
				"%s takes targets, and under the %s scoper a computed, --base or --card call now runs the tier over the crates the change reaches, no longer whole; "+
					"way forward: when the tier should run whole, put the value of %s in place of its targets placeholder with `lym config gate` from the prime",
				commandKey, row.Name, keyName(tiersKey+"."+name+"."+tierAllTargetsLeaf)))
			continue
		}
		flagged = append(flagged, fmt.Sprintf(
			"%s takes no targets, so under the %s scoper the tier still runs whole where a computed, --base or --card call now narrows to the crates the change reaches; "+
				"way forward: to narrow it, put {targets} in place of --workspace in the command and set %s to --workspace with `lym config gate` from the prime",
			commandKey, row.Name, keyName(tiersKey+"."+name+"."+tierAllTargetsLeaf)))
	}
	return existing, nil, flagged, nil
}

// holdsItems reports whether node is a sequence with at least one item.
func holdsItems(node *yaml.Node) bool {
	return node != nil && node.Kind == yaml.SequenceNode && len(node.Content) > 0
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
