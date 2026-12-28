// pairs.go decides which keys a set into a sparse layer may name and writes each pair into the layer's document.

package yamlengine

import (
	"fmt"
	"slices"
	"sort"

	"gopkg.in/yaml.v3"
)

// settableKeys says which keys a set may name and how the value of each is written.
type settableKeys struct {
	openMaps    []string
	perNameMaps []string
	shapes      map[string]*Shape
	// scalarOrLists maps each open map that takes a scalar or a list to the keys its entries may nest a value under.
	scalarOrLists map[string][]string
	// entryKinds maps each per-name map to the kind of its entries.
	entryKinds map[string]yaml.Kind
	// entryLeaves maps each per-name map of mappings to the scalars and lists its entries hold, by their path in an entry.
	entryLeaves map[string]map[string]*yaml.Node
	// leaves and sequences map each dotted path to the scalar or list that readValues found there.
	leaves    map[string]*yaml.Node
	sequences map[string]*yaml.Node
}

// newSettableKeys returns what the declared open maps, per-name maps and shapes settle about keys.
// template must be as declared, with no file's values carried onto it.
// The result knows no other key until readValues.
func newSettableKeys(template *yaml.Node, perNameMaps []string, shapes map[string]*Shape, openMaps []string) settableKeys {
	kinds := perNameEntryKinds(template, perNameMaps)
	leaves := perNameEntryLeaves(template, perNameMaps, kinds)
	addShapedEntries(perNameMaps, shapes, kinds, leaves)
	return settableKeys{
		openMaps:      openMaps,
		perNameMaps:   perNameMaps,
		shapes:        shapes,
		scalarOrLists: scalarOrListOpenMaps(template, openMaps),
		entryKinds:    kinds,
		entryLeaves:   leaves,
	}
}

// readValues makes the path of every scalar and list in tree a key that a set may name.
func (k *settableKeys) readValues(tree *yaml.Node) {
	k.leaves = make(map[string]*yaml.Node)
	collectLeafPaths(tree, k.leaves)
	k.sequences = make(map[string]*yaml.Node)
	collectSequencePaths(tree, "", k.sequences)
}

// known returns the sorted keys a set may name.
// It lists each open map P as P and as P.<name>, and each per-name map P as P.<name>.
// For a per-name map whose entries are mappings, it also lists P.<name>.<rest> for each rest path an entry holds.
func (k settableKeys) known() []string {
	known := make([]string, 0, len(k.leaves)+len(k.sequences)+len(k.openMaps)+len(k.perNameMaps))
	for path := range k.leaves {
		known = append(known, path)
	}
	for path := range k.sequences {
		known = append(known, path)
	}
	for _, p := range k.openMaps {
		known = append(known, p, p+".<name>")
	}
	for _, p := range k.perNameMaps {
		known = append(known, p+".<name>")
		for rest := range k.entryLeaves[p] {
			known = append(known, p+".<name>."+rest)
		}
	}
	sort.Strings(known)
	return slices.Compact(known)
}

// unknown returns the sorted, deduplicated keys of pairs that a set may not name.
// A key under a per-name map is open for one dot-free name only.
// Where the map's entries are mappings, it is also open for a name followed by a path that some entry holds.
func (k settableKeys) unknown(pairs []KV) []string {
	var unknown []string
	for _, pair := range pairs {
		_, _, isOpenEntry := splitOpenMapKey(pair.Key, k.openMaps)
		_, _, isPerName := splitPerNameKey(pair.Key, k.perNameMaps)
		_, _, isPerNameEntry := splitPerNameEntryKey(pair.Key, k.perNameMaps, k.entryLeaves)
		if !k.holds(pair.Key) && !slices.Contains(k.openMaps, pair.Key) && !isOpenEntry && !isPerName && !isPerNameEntry {
			unknown = append(unknown, pair.Key)
		}
	}
	sort.Strings(unknown)
	return slices.Compact(unknown)
}

// holds reports whether the tree that readValues read holds a scalar or a list at key.
func (k settableKeys) holds(key string) bool {
	_, isLeaf := k.leaves[key]
	_, isSequence := k.sequences[key]
	return isLeaf || isSequence
}

// namedMap returns the mapping at the open map or per-name map path under root, creating it when it is missing or null.
// The value at path must be a mapping or null.
// holding says what such a map gives each name.
func namedMap(root *yaml.Node, path, holding string) (*yaml.Node, error) {
	mapping, err := mappingAt(root, path)
	if err != nil {
		return nil, fmt.Errorf("%w: rewrite %s as a map of name to %s", err, path, holding)
	}
	return mapping, nil
}

// setPairs writes pairs into the tree under root in order, so a repeated key's later value wins.
// Every key must be one that a set may name.
func (k settableKeys) setPairs(root *yaml.Node, pairs []KV) error {
	for _, pair := range pairs {
		if err := k.setPair(root, pair); err != nil {
			return err
		}
	}
	return nil
}

// setPair writes pair into the tree under root, by the kind of its key.
func (k settableKeys) setPair(root *yaml.Node, pair KV) error {
	if nestedKeys, found := k.scalarOrLists[pair.Key]; found {
		return setScalarOrList(root, pair, nestedKeys)
	}
	if slices.Contains(k.openMaps, pair.Key) {
		return setWholeOpenMap(root, pair, k.shapes[pair.Key])
	}
	if shape, shaped, err := shapedOpenMapKey(pair.Key, k.openMaps, k.shapes); shaped {
		if err != nil {
			return err
		}
		return setShapedValue(root, pair, shape)
	}
	if open, name, ok := splitOpenMapKey(pair.Key, k.openMaps); ok {
		mapping, err := namedMap(root, open, "description")
		if err != nil {
			return err
		}
		entry, err := openMapEntryNode(pair)
		if err != nil {
			return err
		}
		setEntry(mapping, name, entry)
		return nil
	}
	if perName, name, ok := splitPerNameKey(pair.Key, k.perNameMaps); ok {
		mapping, err := namedMap(root, perName, "value")
		if err != nil {
			return err
		}
		value, err := perNameEntryNode(pair, k.entryKinds[perName])
		if err != nil {
			return err
		}
		setEntry(mapping, name, value)
		return nil
	}
	if perName, leaf, ok := splitPerNameEntryKey(pair.Key, k.perNameMaps, k.entryLeaves); ok && !k.holds(pair.Key) {
		if _, err := namedMap(root, perName, "value"); err != nil {
			return err
		}
		return setValueLike(root, pair, leaf)
	}
	if sequence, ok := k.sequences[pair.Key]; ok {
		return setValueLike(root, pair, sequence)
	}
	return setValueLike(root, pair, k.leaves[pair.Key])
}
