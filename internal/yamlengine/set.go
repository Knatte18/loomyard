// set.go sets key=value pairs in a YAML document, keeping the values it already holds,
// for `lym config <module> --set`.

package yamlengine

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// KV is a single key=value pair.
// Key is a dotted key path.
// Value is the text of a scalar, of a YAML flow list such as [] or [a, b], of a YAML flow mapping or of a JSON object.
// The key decides which of them it may be.
type KV struct {
	Key   string
	Value string
}

// SetResult is the outcome of applying key=value pairs to a YAML document.
// Merged holds the new file bytes and is only valid when Unknown is empty.
// Unknown lists the requested keys that are not known:
// neither a leaf or list key of the template, nor a declared open map or a key under one, nor a key a per-name map takes.
// Known is the sorted set of keys the template knows, open-map and per-name keys included.
type SetResult struct {
	Merged  []byte
	Unknown []string
	Known   []string
}

// Shape is the shape a decode gives the value at a declared open-map path.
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

// ShapeOf returns the shape a YAML decode into value's type gives.
// A struct is a mapping of the keys its exported fields' yaml tags name;
// a field tagged `-` is left out, and an untagged field is keyed by its lower-cased name.
// A map is a mapping of names, a string a text value, and anything else, a yaml.Node included, a single value.
// A pointer takes its element's shape.
func ShapeOf(value any) *Shape {
	return shapeOfType(reflect.TypeOf(value))
}

// shapeOfType returns the shape a YAML decode into a value of t gives.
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
// A braced or bracketed value must parse as one node of its kind, with no text after its closing bracket.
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

// setWholeOpenMap replaces the open map pair.Key names in the mapping tree under root.
// The new value is the YAML flow mapping pair.Value spells, keeping the old value's comments;
// a line comment on an old value replaced by a non-empty mapping moves onto the key, where it marshals.
// Every mapping on the way to it is created when missing.
// pair.Value must be one flow mapping;
// under shape, it holds only keys the shape reaches, and no mapping or list where the shape takes a string.
// Otherwise nothing is set.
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
// A key under a shaped open map must have no empty segment, name no key a fixed-key mapping lacks
// and go below no single value.
func shapedOpenMapKey(key string, openMaps []string, shapes map[string]*Shape) (*Shape, bool, error) {
	open, rest, ok := splitOpenMapKey(key, openMaps)
	if !ok {
		return nil, false, nil
	}
	shape, shaped := shapes[open]
	if !shaped {
		return nil, false, nil
	}
	reached, err := shapeUnder(shape, open, rest, key)
	return reached, true, err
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
// Otherwise a value whose first non-blank character is { is a flow mapping, and one starting with [ a flow list.
// Any remaining value is a string under a mapping shape,
// and elsewhere a scalar under the tag its own text resolves to.
// Each value already on the way must be a mapping or null.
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
// A per-name map holds one kind of entry, so that is its first entry's kind;
// a path the result lacks has scalar entries.
func perNameEntryKinds(template *yaml.Node, perNameMaps []string) map[string]yaml.Kind {
	kinds := make(map[string]yaml.Kind, len(perNameMaps))
	for _, path := range perNameMaps {
		value := FindValueNode(template, path)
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
		entries := FindValueNode(template, path)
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

// setValueLike writes pair at its key in the tree under root, after model, the template's node for that key:
// a YAML flow list when model is a list, else a scalar under the tag a set over model takes.
// It creates each missing mapping on the way.
// Each value already on the way must be a mapping or null.
func setValueLike(root *yaml.Node, pair KV, model *yaml.Node) error {
	parent, name, err := parentMappingOf(root, pair.Key)
	if err != nil {
		return err
	}
	if model.Kind == yaml.SequenceNode {
		sequence := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		if err := replaceSequence(sequence, pair); err != nil {
			return err
		}
		setEntry(parent, name, sequence)
		return nil
	}
	setEntry(parent, name, &yaml.Node{Kind: yaml.ScalarNode, Tag: scalarSetTag(model.Tag, pair.Value), Value: pair.Value})
	return nil
}

// perNameEntryNode returns the node pair.Value spells for an entry of a per-name map with entryKind entries:
// a YAML flow list for list entries, a YAML flow mapping for mapping entries;
// otherwise a string scalar, whatever its first character.
// For list entries pair.Value must be a YAML list, and for mapping entries a flow mapping.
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

// stringNode returns a !!str scalar node holding value.
func stringNode(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
}

// scalarOrListOpenMaps returns the open maps whose template value is a scalar or a list, not a mapping.
// Each path maps to the keys under which an entry of the template's list holds a list or mapping.
// template must be as declared: call this before the existing file's values are carried onto it,
// since they replace those at the open maps.
// A key at such a path takes whichever of the two shapes its set value spells.
func scalarOrListOpenMaps(template *yaml.Node, openMaps []string) map[string][]string {
	nestedKeys := map[string][]string{}
	for _, path := range openMaps {
		value := FindValueNode(template, path)
		if value == nil || value.Kind == yaml.MappingNode {
			continue
		}
		nestedKeys[path] = nil
		for _, entry := range value.Content {
			if entry.Kind == yaml.MappingNode {
				nestedKeys[path] = append(nestedKeys[path], keysOfNestedValues(entry)...)
			}
		}
	}
	return nestedKeys
}

// keysOfNestedValues returns the keys of mapping whose value is a list or mapping.
func keysOfNestedValues(mapping *yaml.Node) []string {
	var keys []string
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i+1].Kind != yaml.ScalarNode {
			keys = append(keys, mapping.Content[i].Value)
		}
	}
	return keys
}

// scalarOrListNode returns the node pair.Value spells for a key that takes a scalar or a list:
// a value whose first non-blank character is [ is a YAML flow list whose entries are scalars or mappings of scalars,
// and any other value is a string scalar.
// A mapping there may hold a list or mapping under one of nestedKeys.
// A bracketed value must parse as such a list, with no text after the closing bracket;
// it never falls back to a string.
func scalarOrListNode(pair KV, nestedKeys []string) (*yaml.Node, error) {
	if !strings.HasPrefix(strings.TrimSpace(pair.Value), "[") {
		return stringNode(pair.Value), nil
	}
	nesting := ""
	if len(nestedKeys) > 0 {
		named := strings.Join(slices.Compact(slices.Sorted(slices.Values(nestedKeys))), ", ")
		nesting = fmt.Sprintf(" (a mapping may nest a list or mapping under these keys only: %s)", named)
	}
	refusal := fmt.Errorf("value for %s is neither one value nor a YAML flow list of scalars or mappings of scalars%s, got %q: quote each entry that holds [ or ], e.g. [\"opus[medium]\", \"sonnet[high]\"]", pair.Key, nesting, pair.Value)
	sequence := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	if err := replaceSequence(sequence, pair); err != nil || !strings.HasSuffix(strings.TrimSpace(pair.Value), "]") {
		return nil, refusal
	}
	for _, entry := range sequence.Content {
		if !isScalarOrFlatMapping(entry, nestedKeys) {
			return nil, refusal
		}
	}
	return sequence, nil
}

// setScalarOrList sets the key of pair in the tree under root to the scalar or list pair.Value spells.
// It keeps the old value's comments and creates each missing mapping on the way.
// Each value already on the way must be a mapping or null.
// A mapping in the list may hold a list or mapping only under one of nestedKeys.
func setScalarOrList(root *yaml.Node, pair KV, nestedKeys []string) error {
	value, err := scalarOrListNode(pair, nestedKeys)
	if err != nil {
		return err
	}
	parent, name, err := parentMappingOf(root, pair.Key)
	if err != nil {
		return err
	}
	setEntry(parent, name, value)
	return nil
}

// isScalarOrFlatMapping reports whether node is a scalar, or a mapping whose values outside nestedKeys are all scalars.
func isScalarOrFlatMapping(node *yaml.Node, nestedKeys []string) bool {
	switch node.Kind {
	case yaml.ScalarNode:
		return true
	case yaml.MappingNode:
		return !slices.ContainsFunc(keysOfNestedValues(node), func(key string) bool { return !slices.Contains(nestedKeys, key) })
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

// SetEntries sets each pair's key in existing and returns the new document.
// A key with no dot names a top-level entry;
// its value must be a JSON object, which replaces the entry whole or is appended as a new one.
// A dotted key names one value below an entry and sets that value alone, creating every missing mapping on the way.
// Its value is written as a flow mapping or list when its first non-blank character is { or [.
// Any other value is a scalar under the tag its own text resolves to, so a number decodes as a number,
// and an empty value is an empty string.
// The other keys keep their order and comments, and a set key keeps its comments.
// A dot in a key always separates levels, so a top-level name holding a dot cannot be set.
// No segment of a key may be empty, and each value a dotted key passes through must be a mapping or null.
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
// Each value already on the way must be a mapping or null.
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
