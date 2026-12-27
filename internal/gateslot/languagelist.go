// languagelist.go moves a gate.yaml that names one main language to the list of the hub's languages.
// The rewrite is the same whether it is held in memory for one load or written to the file.

package gateslot

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// oldTier is what the move to the language list reads of one tier.
type oldTier struct {
	Scoper  string    `yaml:"scoper"`
	Build   buildFile `yaml:"build"`
	Counter string    `yaml:"counter"`
	Covers  []int     `yaml:"covers"`
}

// ListLanguages returns document, a gate.yaml, with its languages listed under gate.languages, and one line per change.
// The retired top-level scoper and build become entries of the list, and each language a tier names becomes one too.
// A build goes to the main language and to each other one that has a tier with no build of its own.
// In a hub of several languages, a tier that named no scoper names the language it had.
// Each tier therefore runs the tests and the build it ran before.
// A file that already holds the list only loses the retired keys, and any other file comes back as it is.
// So does a document that is no YAML mapping.
func ListLanguages(document []byte) (listed []byte, lines []string, err error) {
	var parsed yaml.Node
	if yaml.Unmarshal(document, &parsed) != nil || parsed.Kind != yaml.DocumentNode || len(parsed.Content) == 0 || parsed.Content[0].Kind != yaml.MappingNode {
		return document, nil, nil
	}
	root := parsed.Content[0]
	if mappingKeyIndex(root, LanguagesKey) >= 0 {
		for _, key := range []string{ScoperKey, BuildKey} {
			if at := mappingKeyIndex(root, key); at >= 0 {
				root.Content = slices.Delete(root.Content, at, at+2)
				lines = append(lines, fmt.Sprintf("dropped %s, since %s is set", keyName(key), keyName(LanguagesKey)))
			}
		}
	} else {
		lines = listMainLanguage(root)
	}
	if len(lines) == 0 {
		return document, nil, nil
	}
	// A dropped or moved key may have held the anchor of an alias that stays.
	yamlengine.InlineStrandedAliases(&parsed)
	listed, err = encodeGateDocument(&parsed)
	return listed, lines, err
}

// listMainLanguage writes the language list into root, a gate.yaml mapping that holds none, and returns its change lines.
// A root with no top-level scoper or build and no tier that names a scoper stays as it is.
func listMainLanguage(root *yaml.Node) []string {
	nodes, tiers := oldTiers(root)
	scoperAt, buildAt := mappingKeyIndex(root, ScoperKey), mappingKeyIndex(root, BuildKey)
	namesScoper := slices.ContainsFunc(slices.Collect(maps.Values(tiers)), func(tier oldTier) bool { return tier.Scoper != "" })
	if scoperAt < 0 && buildAt < 0 && !namesScoper {
		return nil
	}
	main := unlistedLanguage
	if scoperAt >= 0 {
		main = cmp.Or(resolveAlias(root.Content[scoperAt+1]).Value, main)
	}

	languages := []string{main}
	add := func(name string) {
		if !slices.Contains(languages, name) {
			languages = append(languages, name)
		}
	}
	names := slices.Sorted(maps.Keys(tiers))
	for _, name := range names {
		// A name that is no row stays off the list, so the load refuses the tier's own key, which the hub wrote.
		if _, known := langtable.Shipped().Lookup(tiers[name].Scoper); known {
			add(tiers[name].Scoper)
		}
	}
	var lines []string
	if len(languages) > 1 {
		var had []string
		had, lines = nameUnnamedTiers(nodes, tiers, main)
		for _, language := range had {
			add(language)
		}
	}

	var build *yaml.Node
	buildKey := stringNode(BuildKey)
	if buildAt >= 0 {
		copyComments(buildKey, root.Content[buildAt])
		if node := resolveAlias(root.Content[buildAt+1]); node.Kind == yaml.MappingNode && len(node.Content) > 0 {
			build = node
		}
	}
	list := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for _, language := range languages {
		entry := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Style: yaml.FlowStyle}
		takesBuild := language == main || slices.ContainsFunc(names, func(name string) bool {
			return tiers[name].Scoper == language && tiers[name].Build.Command == ""
		})
		if build != nil && takesBuild {
			entryKey := stringNode(BuildKey)
			if language == main {
				entryKey = buildKey
			}
			entry.Style = 0
			entry.Content = []*yaml.Node{entryKey, yamlengine.CopyWithoutAnchors(build)}
			lines = append(lines, fmt.Sprintf("moved %s to %s", keyName(BuildKey), LanguageBuildKeyName(language)))
		}
		list.Content = append(list.Content, stringNode(language), entry)
	}

	key := stringNode(LanguagesKey)
	if scoperAt >= 0 {
		old := root.Content[scoperAt]
		copyComments(key, old)
		key.LineComment = cmp.Or(old.LineComment, root.Content[scoperAt+1].LineComment)
		root.Content[scoperAt], root.Content[scoperAt+1] = key, list
	} else {
		root.Content = append(root.Content, key, list)
	}
	if at := mappingKeyIndex(root, BuildKey); at >= 0 {
		root.Content = slices.Delete(root.Content, at, at+2)
	}
	return append([]string{fmt.Sprintf("moved %s to %s, which lists %s", keyName(ScoperKey), keyName(LanguagesKey), strings.Join(languages, ", "))}, lines...)
}

// nameUnnamedTiers gives each tier of nodes that names no scoper the language it had.
// That is its language in a hub whose main one is main.
// It sets that scoper in tiers too.
// It returns the languages named and one change line per tier, in the tiers' name order.
func nameUnnamedTiers(nodes map[string]*yaml.Node, tiers map[string]oldTier, main string) (languages, lines []string) {
	// Every language is decided from the tiers as the file declared them, before any is named.
	had := map[string]string{}
	for name, tier := range tiers {
		if tier.Scoper == "" {
			had[name] = languageHad(name, main, tiers)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(had)) {
		tier := tiers[name]
		tier.Scoper = had[name]
		tiers[name] = tier
		if at := mappingKeyIndex(nodes[name], ScoperKey); at >= 0 {
			nodes[name].Content[at+1] = stringNode(tier.Scoper)
		} else {
			nodes[name].Content = append(nodes[name].Content, stringNode(ScoperKey), stringNode(tier.Scoper))
		}
		languages = append(languages, tier.Scoper)
		lines = append(lines, fmt.Sprintf("set %s to %s, the language the tier had", tierKeyName(name)+"."+ScoperKey, tier.Scoper))
	}
	return languages, lines
}

// copyComments sets the comments of to to those of from.
func copyComments(to, from *yaml.Node) {
	to.HeadComment, to.LineComment, to.FootComment = from.HeadComment, from.LineComment, from.FootComment
}

// oldTiers returns the mapping node of each tier of root, a gate.yaml mapping, and what the move reads of it.
// Both maps are keyed by the tier's name.
// A tier that is no mapping is left out, and a value that does not decode reads as unset.
func oldTiers(root *yaml.Node) (map[string]*yaml.Node, map[string]oldTier) {
	nodes, tiers := map[string]*yaml.Node{}, map[string]oldTier{}
	declared := mappingValue(root, tiersKey)
	if declared == nil {
		return nodes, tiers
	}
	declared = resolveAlias(declared)
	if declared.Kind != yaml.MappingNode {
		return nodes, tiers
	}
	for i := 0; i+1 < len(declared.Content); i += 2 {
		node := resolveAlias(declared.Content[i+1])
		if node.Kind != yaml.MappingNode {
			continue
		}
		var tier oldTier
		// The decoder keeps the values it could read beside its error, and the load reports the broken one.
		_ = node.Decode(&tier)
		nodes[declared.Content[i].Value], tiers[declared.Content[i].Value] = node, tier
	}
	return nodes, tiers
}

// languageHad returns the language that the tier named name, which names no scoper, had in a hub whose main one is main.
// It is main, unless the tier's counter reads another row's test runner beside a main row that narrows its tiers.
// Such a tier ran whole, as every tier of the row that names no source file does, so it gets that row.
// When covers lists tie it to a tier that names the counter's own row, it gets that row, since both must be of one.
func languageHad(name, main string, tiers map[string]oldTier) string {
	table := langtable.Shipped()
	row, known := table.Lookup(main)
	kind, declared := Tier{Counter: tiers[name].Counter}.CounterKind()
	if !known || !declared || row.Gate.Scope == langtable.ScopeWhole {
		return main
	}
	owner, owned := table.CounterOwner(kind)
	if !owned || owner.Name == main {
		return main
	}
	for _, tied := range tiedTiers(name, tiers) {
		if tiers[tied].Scoper == owner.Name {
			return owner.Name
		}
	}
	return unlistedLanguage
}

// tiedTiers returns the names of the tiers that covers lists tie to the tier named name, which names no scoper.
// A tie runs either way, and goes on through a tier that names no scoper.
func tiedTiers(name string, tiers map[string]oldTier) []string {
	reached := []string{name}
	for at := 0; at < len(reached); at++ {
		from := reached[at]
		if tiers[from].Scoper != "" {
			continue
		}
		for other, tier := range tiers {
			if !slices.Contains(reached, other) && (coversTier(tiers[from], other) || coversTier(tier, from)) {
				reached = append(reached, other)
			}
		}
	}
	return reached[1:]
}

// UnnamedTierLanguages returns the language of each tier that names none, by the tier's key.
// It takes each tier numbered taken to name the language added.
// In a hub of one language, that is the one the tier is to name once the hub lists several.
func (c Config) UnnamedTierLanguages(added string, taken []int) map[string]string {
	tiers := make(map[string]oldTier, len(c.Tiers))
	for key, tier := range c.Tiers {
		tiers[key] = oldTier{Scoper: tier.Scoper, Counter: tier.Counter, Covers: tier.Covers}
	}
	for _, number := range taken {
		if tier, declared := tiers[tierKey(number)]; declared {
			tier.Scoper = added
			tiers[tierKey(number)] = tier
		}
	}
	named := map[string]string{}
	for key, tier := range tiers {
		if tier.Scoper == "" {
			named[key] = languageHad(key, c.Scoper, tiers)
		}
	}
	return named
}

// coversTier reports whether tier's covers list holds the tier named name.
func coversTier(tier oldTier, name string) bool {
	return slices.ContainsFunc(tier.Covers, func(number int) bool { return tierKey(number) == name })
}

// stringNode returns a plain scalar node of value, which is a string.
func stringNode(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
}
