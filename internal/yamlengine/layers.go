// layers.go implements the node-level operations over layered YAML:
// merge, strip, sparse set, prune, unit paths and unit annotation.
// Every operation works on raw unexpanded bytes.
// Merge, strip, prune, unit paths and unit annotation share one notion of a unit.

package yamlengine

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// unitRule decides which values the layer operations carry and compare whole.
// A mapping key is descended into unless its path is a declared open map or, with wholeEntries, it is a top-level key.
// A scalar or a sequence is always one unit.
// Under a declared per-name map every name is kept whole; when pruning, a name the template lacks is reported as kept.
type unitRule struct {
	openMaps     []string
	perNameMaps  []string
	wholeEntries bool
}

// whole reports whether the key at path, at the top level when topLevel, is one unit whatever its value.
func (rule unitRule) whole(path string, topLevel bool) bool {
	return slices.Contains(rule.openMaps, path) || (rule.wholeEntries && topLevel)
}

// descends reports whether the layer operations step into value, the value of the key at path.
func (rule unitRule) descends(value *yaml.Node, path string, topLevel bool) bool {
	return value.Kind == yaml.MappingNode && !rule.whole(path, topLevel)
}

// Merge lays upper over lower key by key at every mapping depth and returns the merged document.
// A unit upper holds replaces lower's, a unit only lower holds stays, and a mapping both hold merges recursively;
// no layer can delete a key from the one below.
// Each key at a declared openMaps path, and with wholeEntries each top-level key, is carried whole.
// Otherwise a scalar or a sequence is one unit.
// An empty or comment-only side yields the other side's bytes, and both empty yields empty bytes.
// Comments and key order come from lower, with upper's new keys appended in upper's order.
func Merge(lower, upper []byte, openMaps []string, wholeEntries bool) ([]byte, error) {
	lowerDoc, lowerRoot, err := parseMappingRoot(lower, "lower")
	if err != nil {
		return nil, err
	}
	_, upperRoot, err := parseMappingRoot(upper, "upper")
	if err != nil {
		return nil, err
	}
	switch {
	case upperRoot == nil && lowerRoot == nil:
		return []byte{}, nil
	case upperRoot == nil:
		return lower, nil
	case lowerRoot == nil:
		return upper, nil
	}

	unitRule{openMaps: openMaps, wholeEntries: wholeEntries}.mergeMapping(lowerRoot, upperRoot, "", true)

	merged, err := yaml.Marshal(lowerDoc)
	if err != nil {
		return nil, fmt.Errorf("marshal merged YAML: %w", err)
	}
	return merged, nil
}

// mergeMapping lays the upper mapping over the lower one in place.
func (rule unitRule) mergeMapping(lower, upper *yaml.Node, path string, topLevel bool) {
	if len(lower.Content) == 0 {
		lower.Style = 0
	}
	for i := 0; i+1 < len(upper.Content); i += 2 {
		key, value := upper.Content[i], upper.Content[i+1]
		keyPath := joinKeyPath(path, key.Value)
		at := mappingIndex(lower, key.Value)
		if at < 0 {
			lower.Content = append(lower.Content, deepCopyNode(key), deepCopyNode(value))
			continue
		}
		lowerValue := lower.Content[at+1]
		if rule.descends(value, keyPath, topLevel) && lowerValue.Kind == yaml.MappingNode {
			rule.mergeMapping(lowerValue, value, keyPath, false)
			continue
		}
		setEntry(lower, key.Value, deepCopyNode(value))
	}
}

// Strip removes from upper every unit whose node equals lower's node at the same path.
// It returns the stripped bytes and the sorted dotted paths it removed.
// A key at a declared openMaps path, and with wholeEntries every top-level key, is compared whole.
// Equality is over the unexpanded nodes: same kind, same scalar tag and value, same children, comments ignored;
// so a ${env:...} marker equals only the same marker text, in either direction.
// A mapping left empty by the strip is removed with its key,
// and an empty mapping where lower holds an empty mapping is a removed unit;
// an upper left with nothing returns empty bytes.
// When nothing is removed, upper is returned byte for byte.
func Strip(lower, upper []byte, openMaps []string, wholeEntries bool) ([]byte, []string, error) {
	_, lowerRoot, err := parseMappingRoot(lower, "lower")
	if err != nil {
		return nil, nil, err
	}
	upperDoc, upperRoot, err := parseMappingRoot(upper, "upper")
	if err != nil {
		return nil, nil, err
	}
	removed := []string{}
	if lowerRoot == nil || upperRoot == nil {
		return upper, removed, nil
	}

	unitRule{openMaps: openMaps, wholeEntries: wholeEntries}.stripMapping(lowerRoot, upperRoot, "", true, &removed)
	if len(removed) == 0 {
		return upper, removed, nil
	}
	sort.Strings(removed)
	if len(upperRoot.Content) == 0 {
		return []byte{}, removed, nil
	}

	stripped, err := yaml.Marshal(upperDoc)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal stripped YAML: %w", err)
	}
	return stripped, removed, nil
}

// stripMapping removes from the upper mapping, in place, every unit equal to lower's, recording each removed unit's path.
func (rule unitRule) stripMapping(lower, upper *yaml.Node, path string, topLevel bool, removed *[]string) {
	kept := make([]*yaml.Node, 0, len(upper.Content))
	for i := 0; i+1 < len(upper.Content); i += 2 {
		key, value := upper.Content[i], upper.Content[i+1]
		keyPath := joinKeyPath(path, key.Value)
		if at := mappingIndex(lower, key.Value); at >= 0 {
			lowerValue := lower.Content[at+1]
			if rule.descends(value, keyPath, topLevel) && lowerValue.Kind == yaml.MappingNode {
				if len(value.Content) == 0 && len(lowerValue.Content) == 0 {
					*removed = append(*removed, keyPath)
					continue
				}
				rule.stripMapping(lowerValue, value, keyPath, false, removed)
				if len(value.Content) == 0 {
					continue
				}
			} else if nodesEqual(lowerValue, value) {
				*removed = append(*removed, keyPath)
				continue
			}
		}
		kept = append(kept, key, value)
	}
	upper.Content = kept
}

// SetSparse applies pairs to existing, or to an empty mapping when existing is empty or comment-only.
// It writes only the set keys, creating intermediate mappings.
// It never scaffolds from the template, which only decides which keys are known and how their values are written.
// A key is known when the template holds it as a leaf or a list.
// A declared openMaps path P is known itself, and a key lying under it is known as P.<name>.
// A list key takes a YAML flow list such as [] or [a, b].
// An open-map entry is set in the mapping at P.
// Where P has no shape, its value is a YAML flow mapping or list when its first non-blank character is { or [.
// Any other such value is a string.
// A key at P itself, when P holds a scalar or a list, takes either form.
// A value starting with [ is written as a flow list of scalars or mappings of scalars, and any other value as a string.
// A bracketed value must be such a list.
// A key of such a mapping may also hold a list or mapping when the template's own list has one under that key.
// A key at P itself, when P holds a mapping, replaces P whole with the YAML flow mapping its value spells.
// Unknown lists the requested keys that are not known.
// Known is the sorted known set.
// Merged is nil when Unknown is non-empty.
// A scalar leaf outside a scalar-or-list open-map path takes its template leaf's tag.
// A value spelling a null (`~`, `null`, `Null`, `NULL`) takes the tag its own text resolves to.
// So does a value on a template leaf holding a null.
// A value that tag cannot decode is written as text, unless it resolves to another scalar type, when it keeps the tag.
// A YAML 1.1 boolean spelling such as `yes` or `off` over a boolean tag keeps the tag too.
// An open map that shapes maps to a shape takes a key at any path the shape reaches, and at no other.
// There a value is a string where the shape takes a string.
// Elsewhere a value whose first non-blank character is { or [ is a flow mapping or list.
// Any other value is a string where the shape takes a mapping.
// Where the shape takes neither a string nor a mapping, such a value is a scalar under the tag its own text resolves to.
// A whole-map value must hold no mapping or list where the shape takes a string.
// Preserved stays empty.
//
// Each perNameMaps entry is a dotted key path whose template value is a mapping of names:
// P.<name> is known for any dot-free name,
// and the pair writes the name into the mapping at P, appending it when absent.
// Under a mapping of scalars the value is a string whatever its first character;
// under a mapping of lists it is a YAML flow list;
// under a mapping of mappings it is a YAML flow mapping.
// A per-name map of mappings also knows P.<name>.<rest> for any name.
// Here rest is a scalar or list path that some template entry holds:
// the pair writes that key into the mapping at P.<name>, creating the mapping when absent.
// The key is written under the tag a set over the template entry's leaf takes, or as a flow list.
// A per-name map whose template holds no entry takes its entries' keys from its shape, when shapes holds one.
// A value existing holds at P must be a mapping or null.
func SetSparse(template, existing []byte, pairs []KV, perNameMaps []string, shapes map[string]*Shape, openMaps ...string) (SetResult, error) {
	var templateNode yaml.Node
	if err := yaml.Unmarshal(template, &templateNode); err != nil {
		return SetResult{}, err
	}
	scalarOrLists := scalarOrListOpenMaps(&templateNode, openMaps)
	entryKinds := perNameEntryKinds(&templateNode, perNameMaps)
	entryLeaves := perNameEntryLeaves(&templateNode, perNameMaps, entryKinds)
	addShapedEntries(perNameMaps, shapes, entryKinds, entryLeaves)
	existingDoc, existingRoot, err := parseMappingRoot(existing, "existing")
	if err != nil {
		return SetResult{}, err
	}
	if existingRoot != nil {
		carryOpenMaps(&templateNode, existingDoc, openMaps)
	}

	templateLeaves := make(map[string]*yaml.Node)
	collectLeafPaths(&templateNode, templateLeaves)
	templateSequences := make(map[string]*yaml.Node)
	collectSequencePaths(&templateNode, "", templateSequences)

	known := knownKeys(templateLeaves, templateSequences, openMaps, perNameMaps, entryLeaves)
	if unknown := unknownKeys(pairs, templateLeaves, templateSequences, openMaps, perNameMaps, entryLeaves); len(unknown) > 0 {
		return SetResult{Unknown: unknown, Known: known}, nil
	}
	if err := shapedKeyError(pairs, openMaps, shapes); err != nil {
		return SetResult{}, err
	}

	if existingRoot == nil {
		existingRoot = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		existingDoc = &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{existingRoot}}
	}
	for _, pair := range pairs {
		if nestedKeys, found := scalarOrLists[pair.Key]; found {
			value, err := scalarOrListNode(pair, nestedKeys)
			if err != nil {
				return SetResult{}, err
			}
			parent, name, err := parentMappingOf(existingRoot, pair.Key)
			if err != nil {
				return SetResult{}, err
			}
			setEntry(parent, name, value)
			continue
		}
		if slices.Contains(openMaps, pair.Key) {
			if err := setWholeOpenMap(existingRoot, pair, shapes[pair.Key]); err != nil {
				return SetResult{}, err
			}
			continue
		}
		if shape, shaped, _ := shapedOpenMapKey(pair.Key, openMaps, shapes); shaped {
			if err := setShapedValue(existingRoot, pair, shape); err != nil {
				return SetResult{}, err
			}
			continue
		}
		if open, name, ok := splitOpenMapKey(pair.Key, openMaps); ok {
			mapping, err := mappingAt(existingRoot, open)
			if err != nil {
				return SetResult{}, fmt.Errorf("%w: rewrite %s as a map of name to description", err, open)
			}
			entry, err := openMapEntryNode(pair)
			if err != nil {
				return SetResult{}, err
			}
			setEntry(mapping, name, entry)
			continue
		}
		if perName, name, ok := splitPerNameKey(pair.Key, perNameMaps); ok {
			mapping, err := mappingAt(existingRoot, perName)
			if err != nil {
				return SetResult{}, fmt.Errorf("%w: rewrite %s as a map of name to value", err, perName)
			}
			value, err := perNameEntryNode(pair, entryKinds[perName])
			if err != nil {
				return SetResult{}, err
			}
			setEntry(mapping, name, value)
			continue
		}
		_, isLeaf := templateLeaves[pair.Key]
		_, isSequence := templateSequences[pair.Key]
		if perName, entryLeaf, ok := splitPerNameEntryKey(pair.Key, perNameMaps, entryLeaves); ok && !isLeaf && !isSequence {
			if _, err := mappingAt(existingRoot, perName); err != nil {
				return SetResult{}, fmt.Errorf("%w: rewrite %s as a map of name to value", err, perName)
			}
			if err := setPerNameEntryLeaf(existingRoot, pair, entryLeaf); err != nil {
				return SetResult{}, err
			}
			continue
		}
		parent, name, err := parentMappingOf(existingRoot, pair.Key)
		if err != nil {
			return SetResult{}, err
		}
		if _, ok := templateSequences[pair.Key]; ok {
			sequence := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
			if err := replaceSequence(sequence, pair); err != nil {
				return SetResult{}, err
			}
			setEntry(parent, name, sequence)
			continue
		}
		setEntry(parent, name, &yaml.Node{Kind: yaml.ScalarNode, Tag: scalarSetTag(templateLeaves[pair.Key].Tag, pair.Value), Value: pair.Value})
	}

	merged, err := yaml.Marshal(existingDoc)
	if err != nil {
		return SetResult{}, err
	}
	return SetResult{Merged: merged, Known: known}, nil
}

// knownKeys returns the sorted key set a template makes settable.
// The set holds the template's leaf and sequence paths, and each open map path.
// It also holds P.<name> for each open map and per-name map path P.
// For a per-name map whose entries are mappings, it holds P.<name>.<rest> for each rest path an entry holds.
func knownKeys(templateLeaves, templateSequences map[string]*yaml.Node, openMaps, perNameMaps []string, entryLeaves map[string]map[string]*yaml.Node) []string {
	known := make([]string, 0, len(templateLeaves)+len(templateSequences)+len(openMaps)+len(perNameMaps))
	for path := range templateLeaves {
		known = append(known, path)
	}
	for path := range templateSequences {
		known = append(known, path)
	}
	for _, p := range openMaps {
		known = append(known, p, p+".<name>")
	}
	for _, p := range perNameMaps {
		known = append(known, p+".<name>")
		for rest := range entryLeaves[p] {
			known = append(known, p+".<name>."+rest)
		}
	}
	sort.Strings(known)
	return slices.Compact(known)
}

// unknownKeys returns the sorted, deduplicated pair keys that the template neither holds nor opens.
// A declared open map is known itself, whatever it holds.
// A key under a per-name map is open for one dot-free name only.
// Where the map's entries are mappings, it is also open for a name followed by a path that some entry holds;
// a deeper key under it is unknown.
func unknownKeys(pairs []KV, templateLeaves, templateSequences map[string]*yaml.Node, openMaps, perNameMaps []string, entryLeaves map[string]map[string]*yaml.Node) []string {
	var unknown []string
	for _, pair := range pairs {
		_, isLeaf := templateLeaves[pair.Key]
		_, isSequence := templateSequences[pair.Key]
		_, _, isOpenEntry := splitOpenMapKey(pair.Key, openMaps)
		isOpen := slices.Contains(openMaps, pair.Key)
		_, _, isPerName := splitPerNameKey(pair.Key, perNameMaps)
		_, _, isPerNameEntry := splitPerNameEntryKey(pair.Key, perNameMaps, entryLeaves)
		if !isLeaf && !isSequence && !isOpen && !isOpenEntry && !isPerName && !isPerNameEntry {
			unknown = append(unknown, pair.Key)
		}
	}
	sort.Strings(unknown)
	return slices.Compact(unknown)
}

// splitLastSegment splits the dotted path into its last segment, name, and the path before it, parent.
// parent is empty when path has one segment.
func splitLastSegment(path string) (parent, name string) {
	if at := strings.LastIndex(path, "."); at >= 0 {
		return path[:at], path[at+1:]
	}
	return "", path
}

// parentMappingOf returns the mapping under root that holds the last segment of the dotted key, and that segment.
// Missing mappings on the way are created,
// and every value already on the way must be a mapping or null.
func parentMappingOf(root *yaml.Node, key string) (*yaml.Node, string, error) {
	parentPath, name := splitLastSegment(key)
	if parentPath == "" {
		return root, name, nil
	}
	parent, err := mappingAt(root, parentPath)
	return parent, name, err
}

// mappingAt returns the mapping at the dotted path under root, creating missing mappings on the way.
// Every value already on the path must be a mapping or null, and a null becomes an empty mapping.
func mappingAt(root *yaml.Node, path string) (*yaml.Node, error) {
	node := root
	walked := ""
	for _, segment := range strings.Split(path, ".") {
		walked = joinKeyPath(walked, segment)
		at := mappingIndex(node, segment)
		if at < 0 {
			node.Content = append(node.Content, stringNode(segment), &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"})
			at = len(node.Content) - 2
		}
		value := node.Content[at+1]
		if value.Kind == yaml.ScalarNode && value.Tag == "!!null" {
			*value = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		}
		if value.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("%s holds a %s, not a map", walked, nodeShape(value))
		}
		if len(value.Content) == 0 {
			value.Style = 0
		}
		node = value
	}
	return node, nil
}

// setEntry sets name to value in the mapping.
// An existing entry's value is replaced and its comments are kept; a missing key is appended.
func setEntry(mapping *yaml.Node, name string, value *yaml.Node) {
	at := mappingIndex(mapping, name)
	if at < 0 {
		mapping.Content = append(mapping.Content, stringNode(name), value)
		return
	}
	old := mapping.Content[at+1]
	value.HeadComment, value.LineComment, value.FootComment = old.HeadComment, old.LineComment, old.FootComment
	mapping.Content[at+1] = value
}

// Prune removes from a sparse existing every unit the template does not know.
// It returns the pruned bytes, the removed paths, and the kept paths, each sorted.
// A key at a declared openMaps path is known whole, so everything under it stays.
// A name under a declared perNameMaps path is never removed:
// one the template lacks stays whole and is reported in kept as P.<name>.
// It never adds a key, so it keeps a sparse layer sparse.
// A mapping left empty is removed with its key, and an existing left with nothing returns empty bytes.
// When nothing is removed, existing is returned byte for byte.
func Prune(template, existing []byte, perNameMaps []string, openMaps ...string) (pruned []byte, removed, kept []string, err error) {
	_, templateRoot, err := parseMappingRoot(template, "template")
	if err != nil {
		return nil, nil, nil, err
	}
	existingDoc, existingRoot, err := parseMappingRoot(existing, "existing")
	if err != nil {
		return nil, nil, nil, err
	}
	removed = []string{}
	kept = []string{}
	if existingRoot == nil {
		return existing, removed, kept, nil
	}

	unitRule{openMaps: openMaps, perNameMaps: perNameMaps}.pruneMapping(templateRoot, existingRoot, "", &removed, &kept)
	sort.Strings(kept)
	if len(removed) == 0 {
		return existing, removed, kept, nil
	}
	sort.Strings(removed)
	if len(existingRoot.Content) == 0 {
		return []byte{}, removed, kept, nil
	}

	pruned, err = yaml.Marshal(existingDoc)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("marshal pruned YAML: %w", err)
	}
	return pruned, removed, kept, nil
}

// RemoveKeys removes the value at each dotted key from existing, whatever the template holds, and returns the result.
// A mapping the removal leaves empty is removed with its key, and an existing left with nothing returns empty bytes.
// A direct entry of a mapping at one of the dotted listMaps paths is the exception:
// emptied by the removal of a key below it, it stays as an empty mapping.
// existing must hold every key.
// A key named more than once is removed once.
func RemoveKeys(existing []byte, keys, listMaps []string) ([]byte, error) {
	doc, root, err := parseMappingRoot(existing, "existing")
	if err != nil {
		return nil, err
	}
	var missing []string
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		if seen[key] {
			continue
		}
		seen[key] = true
		if root == nil || !removeKey(root, strings.Split(key, "."), "", listMaps) {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("no key %s in the file", strings.Join(missing, ", "))
	}
	if len(root.Content) == 0 {
		return []byte{}, nil
	}
	removed, err := yaml.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("marshal YAML: %w", err)
	}
	return removed, nil
}

// removeKey removes the entry at the path of segments under mapping and reports whether the mapping held it.
// A mapping on the path left empty is removed with its key, unless mapping, at the dotted path, is one of listMaps.
func removeKey(mapping *yaml.Node, segments []string, path string, listMaps []string) bool {
	at := mappingIndex(mapping, segments[0])
	if at < 0 {
		return false
	}
	if len(segments) > 1 {
		child := mapping.Content[at+1]
		if child.Kind != yaml.MappingNode || !removeKey(child, segments[1:], joinKeyPath(path, segments[0]), listMaps) {
			return false
		}
		if len(child.Content) > 0 || slices.Contains(listMaps, path) {
			return true
		}
	}
	mapping.Content = slices.Delete(mapping.Content, at, at+2)
	return true
}

// pruneMapping removes in place, from the existing mapping, every unit the template mapping does not know.
// It records the path of each removed unit.
// A name under a per-name map stays whole, and one the template lacks is recorded in kept.
// template is nil where the template holds no mapping.
func (rule unitRule) pruneMapping(template, existing *yaml.Node, path string, removed, kept *[]string) {
	retained := make([]*yaml.Node, 0, len(existing.Content))
	for i := 0; i+1 < len(existing.Content); i += 2 {
		key, value := existing.Content[i], existing.Content[i+1]
		keyPath := joinKeyPath(path, key.Value)
		if !rule.whole(keyPath, false) {
			var templateValue *yaml.Node
			if template != nil {
				if at := mappingIndex(template, key.Value); at >= 0 {
					templateValue = template.Content[at+1]
				}
			}
			if templateValue == nil {
				*removed = append(*removed, rule.unitPaths(value, keyPath, false)...)
				continue
			}
			if value.Kind == yaml.MappingNode && templateValue.Kind == yaml.MappingNode {
				if slices.Contains(rule.perNameMaps, keyPath) {
					recordKeptNames(templateValue, value, keyPath, kept)
				} else {
					rule.pruneMapping(templateValue, value, keyPath, removed, kept)
				}
				if len(value.Content) == 0 {
					continue
				}
			}
		}
		retained = append(retained, key, value)
	}
	existing.Content = retained
}

// recordKeptNames appends P.<name> to kept for each name of the existing mapping at P that the template mapping lacks.
func recordKeptNames(template, existing *yaml.Node, path string, kept *[]string) {
	for i := 0; i+1 < len(existing.Content); i += 2 {
		if mappingIndex(template, existing.Content[i].Value) < 0 {
			*kept = append(*kept, joinKeyPath(path, existing.Content[i].Value))
		}
	}
}

// DropTemplateEqualNames removes the names under a declared perNameMaps path whose value equals the template's.
// It works on a sparse existing, and it returns the changed bytes and the removed P.<name> paths, sorted.
// Equal means the two values decode to the same data, whatever their style or quoting.
// A name the template lacks stays, and a mapping the removal leaves empty stays as an empty mapping.
// When nothing is removed, existing is returned byte for byte.
func DropTemplateEqualNames(template, existing []byte, perNameMaps []string) (out []byte, dropped []string, err error) {
	_, templateRoot, err := parseMappingRoot(template, "template")
	if err != nil {
		return nil, nil, err
	}
	existingDoc, existingRoot, err := parseMappingRoot(existing, "existing")
	if err != nil {
		return nil, nil, err
	}
	dropped = []string{}
	if templateRoot == nil || existingRoot == nil {
		return existing, dropped, nil
	}

	for _, p := range perNameMaps {
		templateValue := findValueNode(templateRoot, p)
		existingValue := findValueNode(existingRoot, p)
		if templateValue == nil || templateValue.Kind != yaml.MappingNode || existingValue == nil || existingValue.Kind != yaml.MappingNode {
			continue
		}
		before := len(dropped)
		retained := make([]*yaml.Node, 0, len(existingValue.Content))
		for i := 0; i+1 < len(existingValue.Content); i += 2 {
			key, value := existingValue.Content[i], existingValue.Content[i+1]
			if at := mappingIndex(templateValue, key.Value); at >= 0 && sameValue(value, templateValue.Content[at+1]) {
				dropped = append(dropped, joinKeyPath(p, key.Value))
				continue
			}
			retained = append(retained, key, value)
		}
		existingValue.Content = retained
		if len(retained) == 0 && len(dropped) > before {
			existingValue.Style = 0
		}
	}
	if len(dropped) == 0 {
		return existing, dropped, nil
	}
	sort.Strings(dropped)
	liftEmptyValueComments(existingDoc)

	out, err = yaml.Marshal(existingDoc)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal YAML after dropping template-equal names: %w", err)
	}
	return out, dropped, nil
}

// LeafPaths returns the sorted dotted paths of every unit in doc.
// A key at a declared openMaps path is one unit.
// When wholeEntries is true, every top-level key is one unit.
// An empty mapping is one unit too.
func LeafPaths(doc []byte, openMaps []string, wholeEntries bool) ([]string, error) {
	_, root, err := parseMappingRoot(doc, "doc")
	if err != nil {
		return nil, err
	}
	paths := []string{}
	if root != nil {
		paths = unitRule{openMaps: openMaps, wholeEntries: wholeEntries}.mappingUnitPaths(root, "", true)
	}
	sort.Strings(paths)
	return paths, nil
}

// unitPaths returns the paths of the units in value, the value of the key at path.
func (rule unitRule) unitPaths(value *yaml.Node, path string, topLevel bool) []string {
	if rule.descends(value, path, topLevel) && len(value.Content) > 0 {
		return rule.mappingUnitPaths(value, path, false)
	}
	return []string{path}
}

// mappingUnitPaths returns the paths of the units under the mapping at path.
func (rule unitRule) mappingUnitPaths(mapping *yaml.Node, path string, topLevel bool) []string {
	var paths []string
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		keyPath := joinKeyPath(path, mapping.Content[i].Value)
		paths = append(paths, rule.unitPaths(mapping.Content[i+1], keyPath, topLevel)...)
	}
	return paths
}

// AnnotateLeaves writes each notes[path] as the line comment of the unit at path and returns the annotated document.
// Units are as openMaps and wholeEntries define them.
// A path the document lacks, or that is not a unit, is ignored.
// A note without a leading # gets "# " in front.
// An empty or comment-only doc is returned as it is.
func AnnotateLeaves(doc []byte, notes map[string]string, openMaps []string, wholeEntries bool) ([]byte, error) {
	parsed, root, err := parseMappingRoot(doc, "doc")
	if err != nil {
		return nil, err
	}
	if root == nil {
		return doc, nil
	}

	unitRule{openMaps: openMaps, wholeEntries: wholeEntries}.annotateMapping(root, "", true, notes)

	annotated, err := yaml.Marshal(parsed)
	if err != nil {
		return nil, fmt.Errorf("marshal annotated YAML: %w", err)
	}
	return annotated, nil
}

// annotateMapping sets the line comment of every unit of the mapping that notes names.
// A mapping unit carries its comment on the key, a scalar or sequence unit on its value.
func (rule unitRule) annotateMapping(mapping *yaml.Node, path string, topLevel bool, notes map[string]string) {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		key, value := mapping.Content[i], mapping.Content[i+1]
		keyPath := joinKeyPath(path, key.Value)
		if rule.descends(value, keyPath, topLevel) && len(value.Content) > 0 {
			rule.annotateMapping(value, keyPath, false, notes)
			continue
		}
		note, ok := notes[keyPath]
		if !ok {
			continue
		}
		if !strings.HasPrefix(note, "#") {
			note = "# " + note
		}
		if value.Kind == yaml.MappingNode {
			key.LineComment = note
		} else {
			value.LineComment = note
		}
	}
}

// parseMappingRoot parses data and returns the document and its root mapping.
// The root is nil for empty or comment-only data.
// The top level of data must be a mapping, and what names data in an error.
func parseMappingRoot(data []byte, what string) (doc, root *yaml.Node, err error) {
	doc = &yaml.Node{}
	if len(strings.TrimSpace(string(data))) == 0 {
		return doc, nil, nil
	}
	if err := yaml.Unmarshal(data, doc); err != nil {
		return nil, nil, fmt.Errorf("parse %s YAML: %w", what, err)
	}
	root = documentRoot(doc)
	if root != nil && root.Kind != yaml.MappingNode {
		return nil, nil, fmt.Errorf("%s YAML: top level is a %s, not a mapping", what, nodeShape(root))
	}
	return doc, root, nil
}

// mappingIndex returns the index of key's key node in the mapping's content, or -1.
func mappingIndex(mapping *yaml.Node, key string) int {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return i
		}
	}
	return -1
}

// nodesEqual reports whether two unexpanded nodes have the same kind, scalar tag and value, and children.
// Comments and mapping key order are ignored.
func nodesEqual(a, b *yaml.Node) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Kind != b.Kind {
		return false
	}
	switch a.Kind {
	case yaml.ScalarNode:
		return a.ShortTag() == b.ShortTag() && a.Value == b.Value
	case yaml.SequenceNode:
		return slices.EqualFunc(a.Content, b.Content, nodesEqual)
	case yaml.MappingNode:
		if len(a.Content) != len(b.Content) {
			return false
		}
		for i := 0; i+1 < len(a.Content); i += 2 {
			at := mappingIndex(b, a.Content[i].Value)
			if at < 0 || !nodesEqual(a.Content[i+1], b.Content[at+1]) {
				return false
			}
		}
		return true
	case yaml.AliasNode:
		return nodesEqual(a.Alias, b.Alias)
	}
	return false
}
