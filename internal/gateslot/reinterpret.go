// reinterpret.go flags the values of a hub's gate.yaml whose meaning changed.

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

// listedGate returns the mapping of a hub gate.yaml with its languages listed.
// The config beside it names those languages and each tier's.
// The mapping is nil for a file that holds none.
func listedGate(existing []byte) (*yaml.Node, Config, error) {
	var document yaml.Node
	if err := yaml.Unmarshal(existing, &document); err != nil {
		return nil, Config{}, fmt.Errorf("parse the gate config: %w", err)
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		return nil, Config{}, nil
	}
	listed, _, err := ListLanguages(existing)
	if err != nil {
		return nil, Config{}, err
	}
	var upgraded yaml.Node
	if err := yaml.Unmarshal(listed, &upgraded); err != nil {
		return nil, Config{}, fmt.Errorf("parse the gate config: %w", err)
	}
	root := upgraded.Content[0]
	var languages, tiers yaml.Node
	if node := mappingValue(root, LanguagesKey); node != nil {
		languages = *node
	}
	if node := mappingValue(root, tiersKey); node != nil {
		tiers = *node
	}
	return root, namedLanguages(languages, tiers), nil
}

// setsDiffOnly reports whether tier, the node of one tier's mapping, sets its diff_only key true.
func setsDiffOnly(tier *yaml.Node) bool {
	if tier.Kind != yaml.MappingNode {
		return false
	}
	value := mappingValue(tier, TierDiffOnlyLeaf)
	var diffOnly bool
	return value != nil && value.Decode(&diffOnly) == nil && diffOnly
}

// EveryLanguageNarrowingReinterpretationID names the change that let scope all narrow the tiers of every language.
const EveryLanguageNarrowingReinterpretationID = "gate-narrowing-acts-on-every-language"

// FlagEveryLanguageNarrowing flags the values of a hub gate.yaml whose meaning grew to every language the hub lists.
// They are a non-empty gate.risk.low_paths and each diff_only tier whose language derives a share of a diff.
// Both used to narrow only tiers of the hub's main language, and every other tier ran whole.
// The file is never rewritten, since each value is a valid choice under the new meaning.
// Each flagged line names the way forward.
// A file of one language is returned unchanged with nothing flagged.
// The worktrees argument is unused, as the rewrite judges the file alone.
func FlagEveryLanguageNarrowing(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	root, languages, err := listedGate(existing)
	if err != nil {
		return nil, nil, nil, err
	}
	narrows := func(row langtable.Row) bool { return row.Gate.Scope != langtable.ScopeWhole }
	if root == nil || len(languages.HubLanguages()) < 2 || !slices.ContainsFunc(languages.HubLanguageRows(), narrows) {
		return existing, nil, nil, nil
	}
	if risk := mappingValue(root, RiskKey); risk != nil && risk.Kind == yaml.MappingNode &&
		holdsItems(mappingValue(risk, strings.TrimPrefix(RiskLowPathsKey, RiskKey+"."))) {
		flagged = append(flagged, fmt.Sprintf(
			"%s now makes %s narrow the tiers of every language %s lists for a change inside it, where only those of the hub's main language narrowed; "+
				"way forward: drop each pattern whose change should run the landing tiers whole with `lym config gate` from the prime",
			RiskLowPathsKeyName(), keyName(GatesKey+"."+FinalizeGateKey), LanguagesKeyName()))
	}
	tiers := mappingValue(root, tiersKey)
	if tiers == nil || tiers.Kind != yaml.MappingNode {
		return existing, nil, flagged, nil
	}
	for i := 0; i+1 < len(tiers.Content); i += 2 {
		name := tiers.Content[i].Value
		row := languages.LanguageOf(languages.Tiers[name])
		if !narrows(row) || !setsDiffOnly(tiers.Content[i+1]) {
			continue
		}
		path := tiersKey + "." + name + "." + TierDiffOnlyLeaf
		flagged = append(flagged, fmt.Sprintf(
			"%s is true, and a gate key of scope all now runs such a tier of any language over what the diff from the merge base reaches, "+
				"where one of another language than the hub's main one ran whole; "+
				"way forward: when the %s tier should run whole, unset it with `lym config gate --unset %s` from the prime",
			keyName(path), row.Name, path))
	}
	return existing, nil, flagged, nil
}

// TmuxTierNamedReinterpretationID names the change that let a hub say itself which tier runs tmux tests.
const TmuxTierNamedReinterpretationID = "gate-hub-names-its-tmux-tier"

// formerTmuxTier is the key of the tier that every hub's Go tests once had as their tmux tier.
const formerTmuxTier = "tier2"

// FlagUnnamedTmuxTier flags a tier2 of a hub gate.yaml that was a tmux tier by its number alone.
// That is a tier of Go tests whose command takes targets and that does not set gate.tiers.<tier>.tmux.
// A run's agent used to be refused a call of it that names no package, and now is not.
// The file is never rewritten, since only the hub knows whether the tier runs tmux tests.
// The flagged line names the set that brings the refusal back.
// A file with no such tier is returned unchanged with nothing flagged.
// The worktrees argument is unused, as the rewrite judges the file alone.
func FlagUnnamedTmuxTier(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	root, languages, err := listedGate(existing)
	if err != nil {
		return nil, nil, nil, err
	}
	if root == nil {
		return existing, nil, nil, nil
	}
	tiers := mappingValue(root, tiersKey)
	if tiers == nil || tiers.Kind != yaml.MappingNode {
		return existing, nil, nil, nil
	}
	var tier struct {
		Scoper  string    `yaml:"scoper"`
		Command string    `yaml:"command"`
		Counter string    `yaml:"counter"`
		Tmux    yaml.Node `yaml:"tmux"`
	}
	node := mappingValue(tiers, formerTmuxTier)
	if node == nil || node.Decode(&tier) != nil || tier.Tmux.Kind != 0 || !HoldsTargets(tier.Command) ||
		!languages.TakesGoExtras(Tier{Scoper: tier.Scoper, Counter: tier.Counter}) {
		return existing, nil, nil, nil
	}
	path := tiersKey + "." + formerTmuxTier + "." + tierTmuxLeaf
	return existing, nil, []string{fmt.Sprintf(
		"%s is not set, so the tier is now an ordinary one, where its number alone used to refuse a run's agent a call of it that names no package; "+
			"way forward: when the tier runs tmux tests, run `lym config %s --set %s=true` from the prime",
		keyName(path), configModule, path)}, nil
}

// holdsItems reports whether node is a sequence with at least one item.
func holdsItems(node *yaml.Node) bool {
	return node != nil && node.Kind == yaml.SequenceNode && len(node.Content) > 0
}
