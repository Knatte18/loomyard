// pairs.go decides which keys a set may name and writes each pair into the document that the set returns.
// It holds what a set into a whole document and a set into a sparse layer have in common.

package yamlengine

import (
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

// pairTarget is the document that pairs are written into, with what differs between the kinds of set.
type pairTarget struct {
	root *yaml.Node
	// checkMap returns an error when the value at the open map or per-name map path is neither a map nor null.
	// holding says what such a map gives each name.
	checkMap func(path, holding string) error
	// blockMaps gives each map that a name is set in block style, also when it holds other names in flow style.
	blockMaps bool
	// setOpenMapEntry sets name to entry in the mapping of an open map.
	setOpenMapEntry func(mapping *yaml.Node, name string, entry *yaml.Node)
	// setValue sets the scalar or list at the key of pair.
	setValue func(pair KV) error
}

// namedMap returns the mapping at path to set a name in, creating it when it is missing or null.
func (target pairTarget) namedMap(path, holding string) (*yaml.Node, error) {
	if err := target.checkMap(path, holding); err != nil {
		return nil, err
	}
	mapping, err := mappingAt(target.root, path)
	if err == nil && target.blockMaps {
		mapping.Style = 0
	}
	return mapping, err
}

// setPairs writes pairs into target in order, so a repeated key's later value wins.
// Every key must be one that a set may name.
func (k settableKeys) setPairs(target pairTarget, pairs []KV) error {
	for _, pair := range pairs {
		if err := k.setPair(target, pair); err != nil {
			return err
		}
	}
	return nil
}

// setPair writes pair into target, by the kind of its key.
func (k settableKeys) setPair(target pairTarget, pair KV) error {
	if nestedKeys, found := k.scalarOrLists[pair.Key]; found {
		return setScalarOrList(target.root, pair, nestedKeys)
	}
	if slices.Contains(k.openMaps, pair.Key) {
		return setWholeOpenMap(target.root, pair, k.shapes[pair.Key])
	}
	if shape, shaped, err := shapedOpenMapKey(pair.Key, k.openMaps, k.shapes); shaped {
		if err != nil {
			return err
		}
		return setShapedValue(target.root, pair, shape)
	}
	if open, name, ok := splitOpenMapKey(pair.Key, k.openMaps); ok {
		mapping, err := target.namedMap(open, "description")
		if err != nil {
			return err
		}
		entry, err := openMapEntryNode(pair)
		if err != nil {
			return err
		}
		target.setOpenMapEntry(mapping, name, entry)
		return nil
	}
	if perName, name, ok := splitPerNameKey(pair.Key, k.perNameMaps); ok {
		mapping, err := target.namedMap(perName, "value")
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
		if err := target.checkMap(perName, "value"); err != nil {
			return err
		}
		return setValueLike(target.root, pair, leaf)
	}
	return target.setValue(pair)
}

// setSparseValue writes pair into the tree under root, after the scalar or list the template holds at its key.
func (k settableKeys) setSparseValue(root *yaml.Node, pair KV) error {
	if sequence, ok := k.sequences[pair.Key]; ok {
		return setValueLike(root, pair, sequence)
	}
	return setValueLike(root, pair, k.leaves[pair.Key])
}

// overwriteValue replaces the content of the scalar or list at pair's key in the tree that readValues read.
// declared holds the scalars of the template by their path.
func (k settableKeys) overwriteValue(pair KV, declared map[string]*yaml.Node) error {
	if sequence, ok := k.sequences[pair.Key]; ok {
		return replaceSequence(sequence, pair)
	}
	leaf := k.leaves[pair.Key]
	leafTag := leaf.Tag
	// Text may be what an earlier set wrote over a boolean or number, so the template's tag decides again.
	// Any other tag stays: a key the template spells as an integer may hold a fraction in existing.
	if leafTag == "!!str" {
		model := declared[pair.Key]
		if model == nil {
			_, model, _ = splitPerNameEntryKey(pair.Key, k.perNameMaps, k.entryLeaves)
		}
		if model != nil && model.Kind == yaml.ScalarNode && model.Tag != "!!null" {
			leafTag = model.Tag
		}
	}
	if tag := scalarSetTag(leafTag, pair.Value); tag != leaf.Tag {
		leaf.Tag, leaf.Style = tag, 0
	}
	leaf.Value = pair.Value
	return nil
}
