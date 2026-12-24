// set.go implements the value-preserving key=value mutation behind `lym config <module> --set`.
// SetValues writes every pair through the template-shaped working tree,
// so a partial or stale existing file never hides a valid key behind a missing node.
// It also grafts each existing top-level key the template lacks onto the working tree whole,
// so a hand-edited or template-outgrown key survives into the merged output.

package yamlengine

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// preservedKeyComment marks a root-level key grafted from existing because
// the template no longer declares it.
// Assigning it directly keeps --set calls idempotent.
const preservedKeyComment = "# preserved (not in current template)"

// KV is a single key=value pair.
// Key is a dotted leaf key path, or the dotted path of a list-valued key.
// Value is the scalar value, or for a list key a YAML flow list such as [] or [a, b].
type KV struct {
	Key   string
	Value string
}

// SetResult is the outcome of applying key=value pairs to a YAML document.
// Merged holds the new file bytes and is only valid when Unknown is empty.
// Unknown lists requested keys absent from the template's leaf and list keys.
// Known is the sorted set of keys the template knows, open-map and per-name keys included.
// Preserved lists the pre-existing top-level keys carried through, nil when none.
type SetResult struct {
	Merged    []byte
	Unknown   []string
	Known     []string
	Preserved []string
}

// Shape is the shape a module's decode gives the value at a declared open-map path.
// It lets a set key reach below the open map's entries.
// A shape with Fields is a mapping of fixed keys;
// one with Entries is a mapping of names the user owns;
// one with neither is a single value.
type Shape struct {
	// Fields maps each key a mapping of fixed keys holds to its shape.
	Fields map[string]*Shape
	// Entries is the shape of every entry of a mapping of names.
	Entries *Shape
	// Text marks a single value decoded as a string, so a set writes it as a string whatever its text.
	Text bool
}

// nodeType is the yaml.Node type, which decodes any value and so is a single value whatever it holds.
var nodeType = reflect.TypeFor[yaml.Node]()

// ShapeOf returns the shape yaml.v3 decodes value's type into.
// A struct is a mapping of the keys its exported fields' yaml tags name;
// a field tagged `-` is left out, and an untagged field is keyed by its lower-cased name.
// A map is a mapping of names, a string a text value, and anything else, a yaml.Node included, a single value.
// A pointer takes its element's shape.
func ShapeOf(value any) *Shape {
	return shapeOfType(reflect.TypeOf(value))
}

// shapeOfType returns the shape yaml.v3 decodes a value of t into.
func shapeOfType(t reflect.Type) *Shape {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch {
	case t == nodeType:
		return &Shape{}
	case t.Kind() == reflect.Struct:
		fields := make(map[string]*Shape)
		for i := range t.NumField() {
			field := t.Field(i)
			if !field.IsExported() {
				continue
			}
			name, _, _ := strings.Cut(field.Tag.Get("yaml"), ",")
			if name == "-" {
				continue
			}
			if name == "" {
				name = strings.ToLower(field.Name)
			}
			fields[name] = shapeOfType(field.Type)
		}
		return &Shape{Fields: fields}
	case t.Kind() == reflect.Map:
		return &Shape{Entries: shapeOfType(t.Elem())}
	case t.Kind() == reflect.String:
		return &Shape{Text: true}
	}
	return &Shape{}
}

// SetValues applies pairs to a template-shaped YAML document, preserving comments and key order.
// If any pairs[i].Key is absent from the template's leaf and list keys, SetResult.Unknown is non-empty;
// Merged is then nil.
// Existing lists are carried whole, never merged element by element;
// a list key's value replaces its list whole, and a value that is not a YAML list is an error.
// Otherwise every pair is applied to the working tree, a later pair for a repeated key winning,
// and the mutated tree is marshalled into SetResult.Merged.
// A set scalar leaf outside a scalar-or-list open-map path keeps its tag, existing's where existing holds the key.
// A leaf holding text takes its template leaf's tag instead, so a key an earlier set wrote text on can be set back;
// under a name the template lacks that is the template entry's tag.
// A template node that is null or a list gives no such tag.
// A value spelling `~`, `null`, `Null` or `NULL` takes the tag its own text resolves to.
// So does a value over a null tag.
// A value the tag cannot decode is written as text, unless it resolves to another scalar type, when it keeps the tag.
// A YAML 1.1 boolean spelling such as `yes` or `off` over a boolean tag keeps the tag too.
//
// Each openMaps entry is a dotted key path whose value is an open map.
// Any key P.<name> is known;
// existing's value at P is carried whole;
// and a pair sets <name> to the scalar value, appending the key when absent.
// A pair under an open map that holds a list is an error naming the path;
// the list is never converted.
// A pair at P itself, when P holds a scalar or a list, replaces P whole with the shape the value spells:
// a value starting with [ is a YAML flow list of scalars or mappings of scalars, and any other value a string;
// a bracketed value that is not such a list is an error.
// A pair at P itself, when P holds a mapping, replaces P whole with the YAML flow mapping the value spells, {} included;
// a value that is not one flow mapping is an error naming P and the per-key form.
// Under a shape, a key the shape does not reach is an error naming it;
// so is a mapping or list where the shape takes a string.
// Known lists each open map as P and as P.<name>.
//
// An open map P with a shape takes a key P.<rest> for any rest the shape reaches;
// where each mapping of names on the way takes a name and each mapping of fixed keys takes one of its keys.
// The pair sets that one value at P in the tree, creating every missing mapping on the way.
// A rest the shape does not reach is an error naming the key, and nothing is merged.
// Such a rest is a key a mapping of fixed keys lacks, or a key below a single value.
// A text value is written as a string;
// a value whose first non-blank character is { or [ is written as a flow mapping or list;
// any other value is a scalar under the tag its own text resolves to, so a number decodes as a number.
// A value on the way that is neither a mapping nor null is an error naming its path.
//
// Each perNameMaps entry is a dotted key path whose template value is a mapping of names.
// P.<name> is known for any dot-free name;
// every name existing holds under P and the template lacks is carried onto the mapping;
// and the pair sets the name, appending it when absent.
// Once the pairs apply, every name under P holding the template's value for it is left out of Merged;
// this includes a name a pair set.
// Under a mapping of scalars the value is a string whatever its first character;
// under a mapping of lists it is a YAML flow list, and a value that is no list is an error;
// under a mapping of mappings it is a YAML flow mapping, and a value that is no flow mapping is an error.
// A per-name map of mappings also knows P.<name>.<rest> for any name;
// where rest is a scalar or list path some template entry holds:
// the pair sets that one key in the name's mapping, creating the mapping when absent.
// The key is written under the tag a set over the template entry's leaf takes, or as a flow list.
// A per-name map whose template holds no entry takes its entries' keys from its shape, when shapes holds one:
// a Text field is written as a string, and any other under the tag its value's text resolves to.
// A pair under P whose existing value at P is neither a mapping nor null is an error naming P and its shape.
func SetValues(template, existing []byte, pairs []KV, perNameMaps []string, shapes map[string]*Shape, openMaps ...string) (SetResult, error) {
	// Parse the template into the tree we will mutate and ultimately marshal.
	var templateNode yaml.Node
	if err := yaml.Unmarshal(template, &templateNode); err != nil {
		return SetResult{}, err
	}

	// The pristine template decides the per-name entry shapes and which names hold its value once the pairs apply;
	// templateNode itself takes existing's values and names below.
	var pristine yaml.Node
	if err := yaml.Unmarshal(template, &pristine); err != nil {
		return SetResult{}, err
	}
	scalarOrListPaths := scalarOrListOpenMapPaths(&templateNode, openMaps)
	entryKinds := perNameEntryKinds(&pristine, perNameMaps)
	entryLeaves := perNameEntryLeaves(&pristine, perNameMaps, entryKinds)
	addShapedEntries(perNameMaps, shapes, entryKinds, entryLeaves)

	var existingNode yaml.Node
	if len(existing) > 0 {
		if err := yaml.Unmarshal(existing, &existingNode); err != nil {
			return SetResult{}, err
		}
		carryOpenMaps(&templateNode, &existingNode, openMaps)
		carryPerNameEntries(&templateNode, &existingNode, perNameMaps)
	}

	templateLeaves := make(map[string]*yaml.Node)
	collectLeafPaths(&templateNode, templateLeaves)
	pristineLeaves := make(map[string]*yaml.Node)
	collectLeafPaths(&pristine, pristineLeaves)

	templateSequences := make(map[string]*yaml.Node)
	collectSequencePaths(&templateNode, "", templateSequences)

	known := knownKeys(templateLeaves, templateSequences, openMaps, perNameMaps, entryLeaves)

	// preserved holds the key names the root-key graft below carries over, reported as SetResult.Preserved.
	// It stays nil when existing is empty, since there is nothing on disk to preserve.
	var preserved []string

	// Layer existing's values onto the template working tree with applyExistingOverrides,
	// so a --set call keeps whatever the user already customized instead of resetting untouched keys to defaults.
	if len(existing) > 0 {
		existingLeaves := make(map[string]*yaml.Node)
		collectLeafPaths(&existingNode, existingLeaves)

		applyExistingOverrides(templateLeaves, existingLeaves)
		existingSequences := make(map[string]*yaml.Node)
		collectSequencePaths(&existingNode, "", existingSequences)
		applyExistingSequences(templateSequences, existingSequences)

		// Graft each of existing's top-level keys with no counterpart in the template onto templateNode's root mapping, whole.
		// A key the template has outgrown, or one the user hand-added, must never vanish;
		// SetValues always marshals from templateNode rather than existingNode.
		preserved = preserveOrphanRootKeys(&templateNode, &existingNode)
	}

	// Validate every requested key against the template's leaf set before mutating anything,
	// so a single unknown key rejects the whole call rather than silently applying a partial write.
	if unknown := unknownKeys(pairs, templateLeaves, templateSequences, openMaps, perNameMaps, entryLeaves); len(unknown) > 0 {
		return SetResult{Unknown: unknown, Known: known}, nil
	}
	if err := shapedKeyError(pairs, openMaps, shapes); err != nil {
		return SetResult{}, err
	}

	// Every key but a per-name entry key has a real node in templateNode:
	// the working tree always contains every template leaf.
	// Apply pairs in order, so a repeated key's later value wins.
	for _, pair := range pairs {
		if slices.Contains(scalarOrListPaths, pair.Key) {
			value, err := scalarOrListNode(pair)
			if err != nil {
				return SetResult{}, err
			}
			current := findValueNode(&templateNode, pair.Key)
			value.HeadComment, value.LineComment, value.FootComment = current.HeadComment, current.LineComment, current.FootComment
			*current = *value
			continue
		}
		if slices.Contains(openMaps, pair.Key) {
			if err := setWholeOpenMap(documentRoot(&templateNode), pair, shapes[pair.Key]); err != nil {
				return SetResult{}, err
			}
			continue
		}
		if shape, shaped, _ := shapedOpenMapKey(pair.Key, openMaps, shapes); shaped {
			if err := setShapedValue(documentRoot(&templateNode), pair, shape); err != nil {
				return SetResult{}, err
			}
			continue
		}
		if open, name, ok := splitOpenMapKey(pair.Key, openMaps); ok {
			if err := setOpenMapEntry(&templateNode, open, name, pair); err != nil {
				return SetResult{}, err
			}
			continue
		}
		if perName, name, ok := splitPerNameKey(pair.Key, perNameMaps); ok {
			if err := perNameShapeError(&existingNode, perName); err != nil {
				return SetResult{}, err
			}
			if err := setPerNameEntry(&templateNode, perName, name, pair, entryKinds[perName]); err != nil {
				return SetResult{}, err
			}
			continue
		}
		_, isLeaf := templateLeaves[pair.Key]
		_, isSequence := templateSequences[pair.Key]
		if perName, entryLeaf, ok := splitPerNameEntryKey(pair.Key, perNameMaps, entryLeaves); ok && !isLeaf && !isSequence {
			if err := perNameShapeError(&existingNode, perName); err != nil {
				return SetResult{}, err
			}
			if err := setPerNameEntryLeaf(documentRoot(&templateNode), pair, entryLeaf); err != nil {
				return SetResult{}, err
			}
			continue
		}
		if sequence, ok := templateSequences[pair.Key]; ok {
			if err := replaceSequence(sequence, pair); err != nil {
				return SetResult{}, err
			}
			continue
		}
		leaf := templateLeaves[pair.Key]
		leafTag := leaf.Tag
		// Text may be what an earlier set wrote over a boolean or number, so the template's tag decides again.
		// Any other tag stays: a key the template spells as an integer may hold a fraction in existing.
		if leafTag == "!!str" {
			declared := pristineLeaves[pair.Key]
			if declared == nil {
				_, declared, _ = splitPerNameEntryKey(pair.Key, perNameMaps, entryLeaves)
			}
			if declared != nil && declared.Kind == yaml.ScalarNode && declared.Tag != "!!null" {
				leafTag = declared.Tag
			}
		}
		if tag := scalarSetTag(leafTag, pair.Value); tag != leaf.Tag {
			leaf.Tag, leaf.Style = tag, 0
		}
		leaf.Value = pair.Value
	}

	dropTemplateNames(&templateNode, &pristine, perNameMaps)
	liftEmptyValueComments(&templateNode)

	merged, err := yaml.Marshal(&templateNode)
	if err != nil {
		return SetResult{}, err
	}

	return SetResult{Merged: merged, Known: known, Preserved: preserved}, nil
}

// scalarSetTag returns the tag a scalar holding value is written under when a set lands on a leaf tagged leafTag.
// A value that spells a null (`~`, `null`, `Null`, `NULL`) takes the tag `!!null`.
// An empty value keeps leafTag, since it is not a spelled null.
// Any other value keeps leafTag when leafTag decodes it, so a number set on a string leaf stays a string.
// A value on a leaf tagged `!!null` takes the tag its own text resolves to.
// A set over a null leaf therefore reads back as written.
// A value leafTag cannot decode takes `!!str` unless it resolves to another scalar type.
// Text set over a boolean or numeric leaf therefore reads back as written.
// A value of another scalar type keeps leafTag, so a load refuses it instead of reading a fraction as another number.
// A YAML 1.1 boolean spelling such as `yes` or `off` keeps a `!!bool` leafTag, so a load refuses it too.
func scalarSetTag(leafTag, value string) string {
	switch value {
	case "~", "null", "Null", "NULL":
		return "!!null"
	}
	if value == "" || (leafTag != "!!null" && decodesUnderTag(leafTag, value)) {
		return leafTag
	}
	// As text, a decode into a Go bool reads these as true or false while a decode into any reads a string,
	// so the readers of one file would disagree.
	if leafTag == "!!bool" {
		switch value {
		case "y", "Y", "yes", "Yes", "YES", "on", "On", "ON", "n", "N", "no", "No", "NO", "off", "Off", "OFF":
			return leafTag
		}
	}
	var parsed yaml.Node
	if err := yaml.Unmarshal([]byte(value), &parsed); err != nil || len(parsed.Content) != 1 || parsed.Content[0].Kind != yaml.ScalarNode {
		return "!!str"
	}
	tag := parsed.Content[0].ShortTag()
	if leafTag != "!!null" && tag != "!!str" {
		return leafTag
	}
	return tag
}

// decodesUnderTag reports whether a scalar holding value decodes under tag.
func decodesUnderTag(tag, value string) bool {
	var decoded any
	return (&yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: value}).Decode(&decoded) == nil
}

// splitOpenMapKey splits key into a declared open-map path and the entry name under it.
func splitOpenMapKey(key string, openMaps []string) (open, name string, ok bool) {
	for _, p := range openMaps {
		if rest, found := strings.CutPrefix(key, p+"."); found && rest != "" {
			return p, rest, true
		}
	}
	return "", "", false
}

// openMapEntryNode returns the node pair.Value spells for an entry of an open map:
// a value whose first non-blank character is { is a YAML flow mapping;
// one whose first non-blank character is [ is a YAML flow list, and any other value is a string scalar.
// The parsed node keeps its own scalar tags.
// A braced or bracketed value is an error when it does not parse as one node of its kind;
// or when text follows its closing bracket, and the error names the key and the quoting rule.
func openMapEntryNode(pair KV) (*yaml.Node, error) {
	trimmed := strings.TrimSpace(pair.Value)
	var kind yaml.Kind
	var closing string
	switch {
	case strings.HasPrefix(trimmed, "{"):
		kind, closing = yaml.MappingNode, "}"
	case strings.HasPrefix(trimmed, "["):
		kind, closing = yaml.SequenceNode, "]"
	default:
		return stringNode(pair.Value), nil
	}
	refusal := fmt.Errorf("value for %s is not one YAML flow mapping or list, got %q: inside it, double-quote a string that holds a brace, comma or bracket", pair.Key, pair.Value)
	var parsed yaml.Node
	if err := yaml.Unmarshal([]byte(trimmed), &parsed); err != nil || len(parsed.Content) != 1 || parsed.Content[0].Kind != kind || !strings.HasSuffix(trimmed, closing) {
		return nil, refusal
	}
	entry := parsed.Content[0]
	if kind == yaml.MappingNode {
		entry.Style = 0
	}
	return entry, nil
}

// setOpenMapEntry sets name under the open map at path open to the entry pair.Value spells, appending it when absent.
// A null value becomes an empty mapping first;
// a list or other shape is an error, never converted.
// The mapping is given block style,
// so an empty {} template value is written as a block.
func setOpenMapEntry(root *yaml.Node, open, name string, pair KV) error {
	entry, err := openMapEntryNode(pair)
	if err != nil {
		return err
	}
	mapping := findValueNode(root, open)
	if mapping == nil {
		return fmt.Errorf("open map %s is not in the template", open)
	}
	if mapping.Kind == yaml.ScalarNode && mapping.Tag == "!!null" {
		*mapping = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	}
	if mapping.Kind != yaml.MappingNode {
		return fmt.Errorf("%s holds a %s, not a map: rewrite %s as a map of name to description", open, nodeShape(mapping), open)
	}
	mapping.Style = 0
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == name {
			mapping.Content[i+1] = entry
			return nil
		}
	}
	mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: name}, entry)
	return nil
}

// setWholeOpenMap replaces the open map pair.Key names in the mapping tree under root.
// The new value is the YAML flow mapping pair.Value spells, keeping the old value's comments;
// a line comment on an old value replaced by a non-empty mapping moves onto the key, where it marshals.
// Every mapping on the way to it is created when missing.
// A value that is not one flow mapping is an error naming the key and the per-key form.
// Under shape, a key inside the mapping the shape does not reach is an error naming it, and nothing is set.
func setWholeOpenMap(root *yaml.Node, pair KV, shape *Shape) error {
	value, err := openMapEntryNode(pair)
	if err != nil {
		return err
	}
	if value.Kind != yaml.MappingNode {
		return fmt.Errorf("value for %s is not a YAML flow mapping, got %q: write the map whole as {key: value, ...}, or set one key as %s.<key>", pair.Key, pair.Value, pair.Key)
	}
	if shape != nil {
		if err := mappingShapeError(pair.Key, value, shape); err != nil {
			return err
		}
	}
	parent, name, err := parentMappingOf(root, pair.Key)
	if err != nil {
		return err
	}
	setEntry(parent, name, value)
	// A line comment after an empty {} sits on the value, and marshalling a block mapping drops the value's line comment,
	// so it moves onto the key.
	if key := parent.Content[mappingIndex(parent, name)]; len(value.Content) > 0 && value.LineComment != "" && key.LineComment == "" {
		key.LineComment, value.LineComment = value.LineComment, ""
	}
	return nil
}

// mappingShapeError returns an error for the first key below path in node that shape does not reach, or nil if none.
// It also returns an error for a mapping or list where shape takes a string.
// A single value that is not a string takes whatever node holds, so nothing below it is checked.
func mappingShapeError(path string, node *yaml.Node, shape *Shape) error {
	if shape.Text && node.Kind != yaml.ScalarNode {
		return fmt.Errorf("config key %s takes one string, not a %s: write it as a plain or quoted string", path, nodeShape(node))
	}
	if node.Kind != yaml.MappingNode || (shape.Fields == nil && shape.Entries == nil) {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		name := node.Content[i].Value
		next := shape.Entries
		if shape.Fields != nil {
			var ok bool
			if next, ok = shape.Fields[name]; !ok {
				return fmt.Errorf("unknown config key %s.%s: %s holds no key %s; it holds %s", path, name, path, name, strings.Join(slices.Sorted(maps.Keys(shape.Fields)), ", "))
			}
		}
		if err := mappingShapeError(path+"."+name, node.Content[i+1], next); err != nil {
			return err
		}
	}
	return nil
}

// shapedOpenMapKey returns the shape of the value key names, and whether key lies under a shaped open map.
// A key is an error when it has an empty segment, names a key a fixed-key mapping lacks, or goes below a single value.
// The error names the key and where it leaves the shape.
func shapedOpenMapKey(key string, openMaps []string, shapes map[string]*Shape) (*Shape, bool, error) {
	open, rest, ok := splitOpenMapKey(key, openMaps)
	if !ok {
		return nil, false, nil
	}
	shape, shaped := shapes[open]
	if !shaped {
		return nil, false, nil
	}
	walked := open
	for segment := range strings.SplitSeq(rest, ".") {
		switch {
		case segment == "":
			return nil, true, fmt.Errorf("config key %s holds an empty segment after %s", key, walked)
		case shape.Fields != nil:
			next, ok := shape.Fields[segment]
			if !ok {
				return nil, true, fmt.Errorf("unknown config key %s: %s holds no key %s; it holds %s", key, walked, segment, strings.Join(slices.Sorted(maps.Keys(shape.Fields)), ", "))
			}
			shape = next
		case shape.Entries != nil:
			shape = shape.Entries
		default:
			return nil, true, fmt.Errorf("unknown config key %s: %s holds one value, so no key lies under it", key, walked)
		}
		walked += "." + segment
	}
	return shape, true, nil
}

// shapedKeyError returns the error for the first pair key that a shaped open map refuses, or nil when none is refused.
func shapedKeyError(pairs []KV, openMaps []string, shapes map[string]*Shape) error {
	for _, pair := range pairs {
		if _, _, err := shapedOpenMapKey(pair.Key, openMaps, shapes); err != nil {
			return err
		}
	}
	return nil
}

// setShapedValue writes pair's value, of shape, at pair's key in the tree under root.
// It creates missing mappings on the way.
// A text value is a string.
// A mapping, or a value whose first non-blank character is { or [, takes the node an open-map entry takes,
// and any other value is a scalar under the tag its own text resolves to.
// A value on the way that is neither a mapping nor null is an error naming its path.
func setShapedValue(root *yaml.Node, pair KV, shape *Shape) error {
	var value *yaml.Node
	trimmed := strings.TrimSpace(pair.Value)
	switch {
	case shape.Text:
		value = stringNode(pair.Value)
	case shape.Fields != nil, shape.Entries != nil, strings.HasPrefix(trimmed, "{"), strings.HasPrefix(trimmed, "["):
		entry, err := openMapEntryNode(pair)
		if err != nil {
			return err
		}
		value = entry
	default:
		// A null leaf tag makes scalarSetTag resolve the tag from the value's own text.
		value = &yaml.Node{Kind: yaml.ScalarNode, Tag: scalarSetTag("!!null", pair.Value), Value: pair.Value}
	}
	parentPath, name := splitLastSegment(pair.Key)
	parent, err := mappingAt(root, parentPath)
	if err != nil {
		return fmt.Errorf("%w: rewrite it as a map to set %s", err, pair.Key)
	}
	setEntry(parent, name, value)
	return nil
}

// splitPerNameKey splits key into a declared per-name map path and the one dot-free name under it.
func splitPerNameKey(key string, perNameMaps []string) (perName, name string, ok bool) {
	for _, p := range perNameMaps {
		if rest, found := strings.CutPrefix(key, p+"."); found && rest != "" && !strings.Contains(rest, ".") {
			return p, rest, true
		}
	}
	return "", "", false
}

// perNameEntryKinds returns the kind of the template's entries at each declared per-name map path that holds one.
// It reads the first entry, since a per-name map holds one kind of entry;
// a path the result lacks has scalar entries.
func perNameEntryKinds(template *yaml.Node, perNameMaps []string) map[string]yaml.Kind {
	kinds := make(map[string]yaml.Kind, len(perNameMaps))
	for _, path := range perNameMaps {
		value := findValueNode(template, path)
		if value != nil && value.Kind == yaml.MappingNode && len(value.Content) > 1 {
			kinds[path] = value.Content[1].Kind
		}
	}
	return kinds
}

// perNameEntryLeaves returns the scalar and list paths that the entries of a declared per-name map hold.
// It covers only maps whose template entries are mappings.
// Each path is relative to an entry and maps to the node of the first entry holding it.
// A key P.<name>.<rest> is written after the node at rest, whatever the name.
func perNameEntryLeaves(template *yaml.Node, perNameMaps []string, entryKinds map[string]yaml.Kind) map[string]map[string]*yaml.Node {
	leaves := make(map[string]map[string]*yaml.Node)
	for _, path := range perNameMaps {
		if entryKinds[path] != yaml.MappingNode {
			continue
		}
		entries := findValueNode(template, path)
		leaves[path] = make(map[string]*yaml.Node)
		for i := 1; i < len(entries.Content); i += 2 {
			entryLeaves := make(map[string]*yaml.Node)
			collectLeafPaths(entries.Content[i], entryLeaves)
			collectSequencePaths(entries.Content[i], "", entryLeaves)
			for rest, node := range entryLeaves {
				if _, seen := leaves[path][rest]; !seen && !strings.Contains(rest, "[") {
					leaves[path][rest] = node
				}
			}
		}
	}
	return leaves
}

// splitPerNameEntryKey splits a key P.<name>.<rest> into map P and the template node the key is written after.
// It reports ok only when P's entries are mappings and some template entry holds rest as a scalar or a list.
func splitPerNameEntryKey(key string, perNameMaps []string, entryLeaves map[string]map[string]*yaml.Node) (perName string, leaf *yaml.Node, ok bool) {
	for _, path := range perNameMaps {
		rest, found := strings.CutPrefix(key, path+".")
		if !found {
			continue
		}
		if _, rest, found = strings.Cut(rest, "."); !found {
			continue
		}
		if leaf, ok := entryLeaves[path][rest]; ok {
			return path, leaf, true
		}
	}
	return "", nil, false
}

// setPerNameEntryLeaf writes pair, a key P.<name>.<rest>, after leaf, the template entry's node at rest:
// a YAML flow list when leaf is a list, else a scalar under the tag a set over leaf takes.
// It writes into the mapping at P.<name> under root, creating each missing mapping on the way.
// A non-mapping value on the way is an error naming its path.
func setPerNameEntryLeaf(root *yaml.Node, pair KV, leaf *yaml.Node) error {
	parentPath, name := splitLastSegment(pair.Key)
	parent, err := mappingAt(root, parentPath)
	if err != nil {
		return err
	}
	if leaf.Kind == yaml.SequenceNode {
		sequence := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		if err := replaceSequence(sequence, pair); err != nil {
			return err
		}
		setEntry(parent, name, sequence)
		return nil
	}
	setEntry(parent, name, &yaml.Node{Kind: yaml.ScalarNode, Tag: scalarSetTag(leaf.Tag, pair.Value), Value: pair.Value})
	return nil
}

// perNameShapeError returns an error naming path and its shape when root holds neither a mapping nor null at path.
// Otherwise it returns nil.
func perNameShapeError(root *yaml.Node, path string) error {
	value := findValueNode(root, path)
	if value == nil || value.Kind == yaml.MappingNode || nodeShape(value) == "null" {
		return nil
	}
	return fmt.Errorf("%s holds a %s, not a map: rewrite %s as a map of name to value", path, nodeShape(value), path)
}

// perNameEntryNode returns the node pair.Value spells for an entry of a per-name map with entryKind entries:
// a YAML flow list for list entries, a YAML flow mapping for mapping entries;
// otherwise a string scalar, whatever its first character.
// A value that is not a flow mapping, for mapping entries, is an error naming the key.
func perNameEntryNode(pair KV, entryKind yaml.Kind) (*yaml.Node, error) {
	switch entryKind {
	case yaml.SequenceNode:
		sequence := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		if err := replaceSequence(sequence, pair); err != nil {
			return nil, err
		}
		return sequence, nil
	case yaml.MappingNode:
		entry, err := openMapEntryNode(pair)
		if err != nil {
			return nil, err
		}
		if entry.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("value for %s is not a YAML flow mapping, got %q: write the entry as {key: value, ...}, or set one of its keys as %s.<key>", pair.Key, pair.Value, pair.Key)
		}
		return entry, nil
	default:
		return stringNode(pair.Value), nil
	}
}

// setPerNameEntry sets name in the per-name map at path perName to the entry pair spells, appending it when absent.
// A null value at the path becomes an empty mapping first.
// The mapping is given block style, so an empty {} template value is written as a block.
func setPerNameEntry(root *yaml.Node, perName, name string, pair KV, entryKind yaml.Kind) error {
	mapping := findValueNode(root, perName)
	if mapping == nil {
		return fmt.Errorf("per-name map %s is not in the template", perName)
	}
	if mapping.Kind == yaml.ScalarNode && mapping.Tag == "!!null" {
		*mapping = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	}
	if mapping.Kind != yaml.MappingNode {
		return fmt.Errorf("%s holds a %s, not a map: rewrite %s as a map of name to value", perName, nodeShape(mapping), perName)
	}
	value, err := perNameEntryNode(pair, entryKind)
	if err != nil {
		return err
	}
	mapping.Style = 0
	setEntry(mapping, name, value)
	return nil
}

// carryPerNameEntries appends each name existing holds and the template lacks to the template's mapping at each path.
// A path where either tree holds no mapping is skipped.
func carryPerNameEntries(templateNode, existingNode *yaml.Node, perNameMaps []string) {
	for _, p := range perNameMaps {
		templateValue := findValueNode(templateNode, p)
		existingValue := findValueNode(existingNode, p)
		if templateValue == nil || existingValue == nil || templateValue.Kind != yaml.MappingNode || existingValue.Kind != yaml.MappingNode {
			continue
		}
		for i := 0; i+1 < len(existingValue.Content); i += 2 {
			if mappingIndex(templateValue, existingValue.Content[i].Value) < 0 {
				templateValue.Style = 0
				templateValue.Content = append(templateValue.Content, existingValue.Content[i], existingValue.Content[i+1])
			}
		}
	}
}

// dropTemplateNames removes, from the per-name maps of tree, each name whose value equals the template's,
// so the written file keeps only the names that differ and the load resolves the rest from the template.
// A path where either tree holds no mapping is skipped.
func dropTemplateNames(tree, template *yaml.Node, perNameMaps []string) {
	for _, p := range perNameMaps {
		mapping := findValueNode(tree, p)
		templateValue := findValueNode(template, p)
		if mapping == nil || templateValue == nil || mapping.Kind != yaml.MappingNode || templateValue.Kind != yaml.MappingNode {
			continue
		}
		var content []*yaml.Node
		for i := 0; i+1 < len(mapping.Content); i += 2 {
			at := mappingIndex(templateValue, mapping.Content[i].Value)
			if at >= 0 && sameValue(mapping.Content[i+1], templateValue.Content[at+1]) {
				continue
			}
			content = append(content, mapping.Content[i], mapping.Content[i+1])
		}
		mapping.Content = content
	}
}

// stringNode returns a !!str scalar node holding value.
func stringNode(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
}

// scalarOrListOpenMapPaths returns the open-map paths whose template value is a scalar or a list, not a mapping.
// It reads the template as declared, so it must run before carryOpenMaps replaces those values with the file's.
// A key at such a path takes whichever of the two shapes its set value spells.
func scalarOrListOpenMapPaths(template *yaml.Node, openMaps []string) []string {
	var paths []string
	for _, path := range openMaps {
		if value := findValueNode(template, path); value != nil && value.Kind != yaml.MappingNode {
			paths = append(paths, path)
		}
	}
	return paths
}

// scalarOrListNode returns the node pair.Value spells for a key that takes a scalar or a list:
// a value whose first non-blank character is [ is a YAML flow list whose entries are scalars or mappings of scalars,
// and any other value is a string scalar.
// A bracketed value that does not parse as such a list, or carries text after the closing bracket, is an error.
// The error names the key and the quoted-entry form, and it never falls back to a string.
func scalarOrListNode(pair KV) (*yaml.Node, error) {
	if !strings.HasPrefix(strings.TrimSpace(pair.Value), "[") {
		return stringNode(pair.Value), nil
	}
	refusal := fmt.Errorf("value for %s is neither one value nor a YAML flow list of scalars or mappings of scalars, got %q: quote each entry that holds [ or ], e.g. [\"opus[medium]\", \"sonnet[high]\"]", pair.Key, pair.Value)
	sequence := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	if err := replaceSequence(sequence, pair); err != nil || !strings.HasSuffix(strings.TrimSpace(pair.Value), "]") {
		return nil, refusal
	}
	for _, entry := range sequence.Content {
		if !isScalarOrScalarMapping(entry) {
			return nil, refusal
		}
	}
	return sequence, nil
}

// isScalarOrScalarMapping reports whether node is a scalar or a mapping whose values are all scalars.
func isScalarOrScalarMapping(node *yaml.Node) bool {
	switch node.Kind {
	case yaml.ScalarNode:
		return true
	case yaml.MappingNode:
		for i := 1; i < len(node.Content); i += 2 {
			if node.Content[i].Kind != yaml.ScalarNode {
				return false
			}
		}
		return true
	}
	return false
}

// replaceSequence replaces sequence's elements with pair.Value parsed as a YAML list,
// so a list key can be set whole, including to the empty list.
func replaceSequence(sequence *yaml.Node, pair KV) error {
	var parsed yaml.Node
	if err := yaml.Unmarshal([]byte(pair.Value), &parsed); err != nil {
		return fmt.Errorf("value for list key %s: %w", pair.Key, err)
	}
	if len(parsed.Content) != 1 || parsed.Content[0].Kind != yaml.SequenceNode {
		return fmt.Errorf("value for list key %s must be a YAML list such as [] or [a, b], got %q", pair.Key, pair.Value)
	}
	sequence.Content = parsed.Content[0].Content
	sequence.Style = yaml.FlowStyle
	return nil
}

// preserveOrphanRootKeys grafts onto templateNode each top-level key of existingNode that the template lacks.
// Grafted keys are appended in sorted key order, each marked with preservedKeyComment.
// It returns the sorted list of grafted key names, or nil when there are none.
func preserveOrphanRootKeys(templateNode, existingNode *yaml.Node) []string {
	templateRoot := rootMappingNode(templateNode)
	existingRoot := rootMappingNode(existingNode)
	if templateRoot == nil || existingRoot == nil {
		return nil
	}

	templateKeys := make(map[string]bool)
	for i := 0; i+1 < len(templateRoot.Content); i += 2 {
		templateKeys[templateRoot.Content[i].Value] = true
	}

	// orphan pairs a top-level key name with its key and value nodes, so the pair is sorted and appended whole.
	type orphan struct {
		name    string
		keyNode *yaml.Node
		valNode *yaml.Node
	}
	var orphans []orphan
	for i := 0; i+1 < len(existingRoot.Content); i += 2 {
		keyNode := existingRoot.Content[i]
		valNode := existingRoot.Content[i+1]
		if templateKeys[keyNode.Value] {
			continue
		}
		orphans = append(orphans, orphan{name: keyNode.Value, keyNode: keyNode, valNode: valNode})
	}
	if len(orphans) == 0 {
		return nil
	}

	sort.Slice(orphans, func(i, j int) bool { return orphans[i].name < orphans[j].name })

	preserved := make([]string, 0, len(orphans))
	for _, o := range orphans {
		// Assign, never concatenate: the assignment replaces any HeadComment the key already carries.
		// That covers a preservedKeyComment from a prior --set run, so repeat calls stay idempotent.
		o.keyNode.HeadComment = preservedKeyComment
		templateRoot.Content = append(templateRoot.Content, o.keyNode, o.valNode)
		preserved = append(preserved, o.name)
	}
	return preserved
}

// rootMappingNode unwraps a parsed yaml.Node down to its root MappingNode.
func rootMappingNode(node *yaml.Node) *yaml.Node {
	if node.Kind == yaml.DocumentNode {
		if len(node.Content) == 0 {
			return nil
		}
		node = node.Content[0]
	}
	if node.Kind != yaml.MappingNode {
		return nil
	}
	return node
}

// SetEntries sets each pair's key in existing and returns the new document.
// A key with no dot names a top-level entry;
// its value must be a JSON object, which replaces the entry whole or is appended as a new one.
// A dotted key names one value below an entry and sets that value alone, creating every missing mapping on the way.
// Its value is written as a flow mapping or list when its first non-blank character is { or [.
// Any other value is a scalar under the tag its own text resolves to, so a number decodes as a number,
// and an empty value is an empty string.
// The other keys keep their order and comments, and a set key keeps its comments.
// A dot in a key always separates levels, so a top-level name holding a dot cannot be set.
// A top-level value that is not a JSON object is an error naming the dotted form;
// so is a key with an empty segment, or a dotted key through a value that is neither a mapping nor null.
// On an error nothing is returned.
func SetEntries(existing []byte, pairs []KV) ([]byte, error) {
	doc, root, err := parseMappingRoot(existing, "existing")
	if err != nil {
		return nil, err
	}
	if root == nil {
		root = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		doc = &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{root}}
	}
	for _, pair := range pairs {
		if slices.Contains(strings.Split(pair.Key, "."), "") {
			return nil, fmt.Errorf("config key %q holds an empty segment: an entry name and each key below it must not be empty", pair.Key)
		}
		if strings.Contains(pair.Key, ".") {
			if err := setEntryValue(root, pair); err != nil {
				return nil, err
			}
			continue
		}
		var object map[string]any
		if err := json.Unmarshal([]byte(pair.Value), &object); err != nil || object == nil {
			return nil, fmt.Errorf("value for %s must be a JSON object, since %s names a whole entry, got %q: set one value below it with a dotted key instead, such as %s.<key>.<key>=1", pair.Key, pair.Key, pair.Value, pair.Key)
		}
		var parsed yaml.Node
		if err := yaml.Unmarshal([]byte(pair.Value), &parsed); err != nil {
			return nil, fmt.Errorf("value for %s: %w", pair.Key, err)
		}
		value := parsed.Content[0]
		plainScalars(value)
		value.Style = 0
		setEntry(root, pair.Key, value)
	}
	return yaml.Marshal(doc)
}

// setEntryValue sets the one value that pair's dotted key names in the mapping tree under root.
// It creates every missing mapping on the way.
// A value whose first non-blank character is { or [ is a flow mapping or list.
// An empty value is an empty string, and any other value a scalar under the tag its own text resolves to.
// A value on the way that is neither a mapping nor null is an error naming its path and the key.
func setEntryValue(root *yaml.Node, pair KV) error {
	var value *yaml.Node
	trimmed := strings.TrimSpace(pair.Value)
	switch {
	case strings.HasPrefix(trimmed, "{"), strings.HasPrefix(trimmed, "["):
		entry, err := openMapEntryNode(pair)
		if err != nil {
			return err
		}
		plainScalars(entry)
		value = entry
	case pair.Value == "":
		value = stringNode("")
	default:
		// A null leaf tag makes scalarSetTag resolve the tag from the value's own text.
		value = &yaml.Node{Kind: yaml.ScalarNode, Tag: scalarSetTag("!!null", pair.Value), Value: pair.Value}
	}
	parent, name, err := parentMappingOf(root, pair.Key)
	if err != nil {
		return fmt.Errorf("%w: set it whole, or rewrite it as a map, to set %s", err, pair.Key)
	}
	setEntry(parent, name, value)
	return nil
}

// plainScalars clears the quoting style of every scalar under node,
// so a JSON-spelled value is written in plain YAML and quoted only where its text needs it.
func plainScalars(node *yaml.Node) {
	if node.Kind == yaml.ScalarNode {
		node.Style = 0
	}
	for _, child := range node.Content {
		plainScalars(child)
	}
}
