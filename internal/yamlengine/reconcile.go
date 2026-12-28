// reconcile.go implements config reconciliation and missing-key detection.
// It merges a template with existing user configuration, preserving the template's structure and the user's values.

package yamlengine

import (
	"fmt"
	"reflect"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Reconcile merges a template with existing user configuration, preserving template comments and key order.
// Keys present in existing override template defaults;
// keys absent from existing are reported in added, keys absent from template are reported in removed.
// Reconcile is idempotent.
//
// Each `openMaps` entry is a dotted key path whose value is an open map.
// When existing holds the key, its value replaces the template's value whole, whatever its kind,
// and nothing at or under the path is reported `added` or `removed`.
// When existing lacks the key, the template's value stays and `added` reports the path itself.
//
// Each `perNameMaps` entry is a dotted key path P whose template value is a mapping of names;
// each name is one unit, carried whole.
// The mapping lists, in template order, each template name the file holds with a value other than the template's.
// Names only the file holds follow, in file order.
// A template name the file holds with the template's value is left out and reported in `dropped`, sorted, as `P.<name>`;
// equal means the two values decode to the same data, whatever their style or quoting.
// A template name the file lacks is left out and not reported.
// `added` reports P itself when the file lacks P or holds null there,
// and the merged mapping is then empty;
// `kept` reports, sorted, `P.<name>` for each name only the file holds.
// Nothing at or under P is reported `removed`.
func Reconcile(template, existing []byte, perNameMaps []string, openMaps ...string) (merged []byte, added, removed, kept, dropped []string, err error) {
	var templateNode yaml.Node
	if parseErr := yaml.Unmarshal(template, &templateNode); parseErr != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("parse template YAML: %w", parseErr)
	}

	// A blank existing is an empty document, not a parse error.
	var existingNode yaml.Node
	if len(strings.TrimSpace(string(existing))) == 0 {
		existingNode.Kind = yaml.DocumentNode
		existingNode.Content = []*yaml.Node{}
	} else {
		if parseErr := yaml.Unmarshal(existing, &existingNode); parseErr != nil {
			return nil, nil, nil, nil, nil, fmt.Errorf("parse existing YAML: %w", parseErr)
		}
	}

	// Declared open maps that existing holds are carried whole before any leaf is collected,
	// so both trees agree under them.
	absentOpenMaps := carryOpenMaps(&templateNode, &existingNode, openMaps)

	// A declared per-name map is merged into one mapping both trees then share,
	// so no leaf under it differs between them.
	perNameAdded, kept, dropped, err := mergePerNameMaps(&templateNode, &existingNode, perNameMaps)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}

	templateLeaves := make(map[string]*yaml.Node)
	collectLeafPaths(&templateNode, templateLeaves)

	existingLeaves := make(map[string]*yaml.Node)
	collectLeafPaths(&existingNode, existingLeaves)

	templateSequences := make(map[string]*yaml.Node)
	collectSequencePaths(&templateNode, "", templateSequences)
	existingSequences := make(map[string]*yaml.Node)
	collectSequencePaths(&existingNode, "", existingSequences)

	// A sequence element is neither added nor removed while its owning list key is present on both sides:
	// the list is carried whole, whatever its length.
	added = []string{}
	for path := range templateLeaves {
		if _, ok := existingLeaves[path]; ok {
			continue
		}
		if base, isElement := sequenceBasePath(path); isElement && existingSequences[base] != nil {
			continue
		}
		if underAny(path, absentOpenMaps) {
			continue
		}
		added = append(added, path)
	}
	added = append(added, absentOpenMaps...)
	added = append(added, perNameAdded...)
	sort.Strings(added)

	removed = []string{}
	for path := range existingLeaves {
		if _, ok := templateLeaves[path]; ok {
			continue
		}
		if base, isElement := sequenceBasePath(path); isElement && templateSequences[base] != nil {
			continue
		}
		removed = append(removed, path)
	}
	sort.Strings(removed)

	applyExistingOverrides(templateLeaves, existingLeaves)
	applyExistingSequences(templateSequences, existingSequences)
	liftEmptyValueComments(&templateNode)

	merged, err = yaml.Marshal(&templateNode)
	if err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("marshal merged YAML: %w", err)
	}

	return merged, added, removed, kept, dropped, nil
}

// MissingKeys returns the leaf key-paths present in template but absent from existing, sorted.
// A key present with an empty value counts as present.
//
// A template leaf at or under a declared `openMaps` path is satisfied when existing holds that key,
// whatever its value.
//
// A template list is a default, not a minimum length.
// A sequence element, such as `items[0]`, is satisfied when existing holds its owning key,
// whatever that key's length.
// An emptied list is therefore a valid way to say that none of its elements are wanted.
// A leaf under a sequence element, such as `items[0].name`, needs an exact match, as does every other leaf path.
func MissingKeys(template, existing []byte, openMaps ...string) ([]string, error) {
	var templateNode yaml.Node
	if parseErr := yaml.Unmarshal(template, &templateNode); parseErr != nil {
		return nil, fmt.Errorf("parse template YAML: %w", parseErr)
	}

	// A blank existing is an empty document, not a parse error.
	var existingNode yaml.Node
	if len(strings.TrimSpace(string(existing))) == 0 {
		existingNode.Kind = yaml.DocumentNode
		existingNode.Content = []*yaml.Node{}
	} else {
		if parseErr := yaml.Unmarshal(existing, &existingNode); parseErr != nil {
			return nil, fmt.Errorf("parse existing YAML: %w", parseErr)
		}
	}

	templateLeaves := make(map[string]*yaml.Node)
	collectLeafPaths(&templateNode, templateLeaves)

	existingLeaves := make(map[string]*yaml.Node)
	collectLeafPaths(&existingNode, existingLeaves)

	// A sequence-valued key has no leaf when its list is empty,
	// so the leaf map cannot answer whether the key is present.
	existingKeys := make(map[string]bool)
	collectMappingKeyPaths(&existingNode, "", existingKeys)

	missing := []string{}
	for path := range templateLeaves {
		if _, ok := existingLeaves[path]; ok {
			continue
		}
		if base, isElement := sequenceBasePath(path); isElement && existingKeys[base] {
			continue
		}
		if open, ok := openMapOf(path, openMaps); ok && existingKeys[open] {
			continue
		}
		missing = append(missing, path)
	}
	sort.Strings(missing)

	return missing, nil
}

// underPath reports whether path is p itself or lies under it as a nested key or list element.
func underPath(path, p string) bool {
	return path == p || strings.HasPrefix(path, p+".") || strings.HasPrefix(path, p+"[")
}

// underAny reports whether path is at or under any of the dotted paths.
func underAny(path string, paths []string) bool {
	_, ok := openMapOf(path, paths)
	return ok
}

// openMapOf returns the first declared open-map path that path is at or under.
func openMapOf(path string, openMaps []string) (string, bool) {
	for _, p := range openMaps {
		if underPath(path, p) {
			return p, true
		}
	}
	return "", false
}

// FindValueNode returns the value node of the mapping key at the dotted path under node, a document or a mapping.
// It returns nil when any step is absent or not a mapping, and when node is nil.
func FindValueNode(node *yaml.Node, path string) *yaml.Node {
	if node == nil {
		return nil
	}
	if node.Kind == yaml.DocumentNode {
		if len(node.Content) == 0 {
			return nil
		}
		node = node.Content[0]
	}
	for _, key := range strings.Split(path, ".") {
		if node.Kind != yaml.MappingNode {
			return nil
		}
		var next *yaml.Node
		for i := 0; i+1 < len(node.Content); i += 2 {
			if node.Content[i].Value == key {
				next = node.Content[i+1]
				break
			}
		}
		if next == nil {
			return nil
		}
		node = next
	}
	return node
}

// carryOpenMaps replaces the template's value at each declared open-map path that both trees hold,
// with existing's value, whatever its kind.
// It returns the sorted declared paths the template holds and existing lacks, which keep the template's value.
func carryOpenMaps(templateNode, existingNode *yaml.Node, openMaps []string) []string {
	var absent []string
	for _, p := range openMaps {
		templateValue := FindValueNode(templateNode, p)
		if templateValue == nil {
			continue
		}
		existingValue := FindValueNode(existingNode, p)
		if existingValue == nil {
			absent = append(absent, p)
			continue
		}
		*templateValue = *existingValue
	}
	sort.Strings(absent)
	return absent
}

// mergePerNameMaps replaces both trees' value at each declared per-name map path with one merged mapping.
// The mapping lists, in template order, each template name existing holds with a value other than the template's.
// Names only existing holds follow, in existing's order.
// It returns the paths existing lacks or holds null at, whose merged mapping is empty.
// It also returns two sorted lists of P.<name> paths:
// one for each name only existing holds, one for each template name existing holds with the template's value.
// Any other non-mapping value in existing is an error naming the path and its shape.
func mergePerNameMaps(templateNode, existingNode *yaml.Node, perNameMaps []string) (added, kept, dropped []string, err error) {
	kept, dropped = []string{}, []string{}
	for _, p := range perNameMaps {
		templateValue := FindValueNode(templateNode, p)
		if templateValue == nil || templateValue.Kind != yaml.MappingNode {
			continue
		}
		existingValue := FindValueNode(existingNode, p)
		if existingValue != nil && existingValue.Kind != yaml.MappingNode && (existingValue.Kind != yaml.ScalarNode || existingValue.Tag != "!!null") {
			return nil, nil, nil, fmt.Errorf("%s holds a %s, not a map: rewrite %s as a map of name to value", p, nodeShape(existingValue), p)
		}

		merged := &yaml.Node{
			Kind:        yaml.MappingNode,
			Tag:         "!!map",
			HeadComment: templateValue.HeadComment,
			LineComment: templateValue.LineComment,
			FootComment: templateValue.FootComment,
		}
		if existingValue == nil || existingValue.Kind != yaml.MappingNode {
			added = append(added, p)
		} else {
			for i := 0; i+1 < len(templateValue.Content); i += 2 {
				key := templateValue.Content[i]
				at := mappingIndex(existingValue, key.Value)
				if at < 0 {
					continue
				}
				value := existingValue.Content[at+1]
				if sameValue(value, templateValue.Content[i+1]) {
					dropped = append(dropped, joinKeyPath(p, key.Value))
					continue
				}
				merged.Content = append(merged.Content, key, value)
			}
			for i := 0; i+1 < len(existingValue.Content); i += 2 {
				key := existingValue.Content[i]
				if mappingIndex(templateValue, key.Value) < 0 {
					merged.Content = append(merged.Content, key, existingValue.Content[i+1])
					kept = append(kept, joinKeyPath(p, key.Value))
				}
			}
		}
		*templateValue = *merged
		if existingValue != nil {
			*existingValue = *merged
		}
	}
	sort.Strings(kept)
	sort.Strings(dropped)
	return added, kept, dropped, nil
}

// liftEmptyValueComments moves the line comment of each key under node onto its empty mapping or list value,
// when the value has none.
// The value is then written in flow style.
// A key's line comment over an empty block collection marshals as invalid YAML.
func liftEmptyValueComments(node *yaml.Node) {
	if node.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(node.Content); i += 2 {
			key, value := node.Content[i], node.Content[i+1]
			if key.LineComment == "" || value.LineComment != "" || len(value.Content) > 0 || (value.Kind != yaml.MappingNode && value.Kind != yaml.SequenceNode) {
				continue
			}
			value.LineComment, key.LineComment = key.LineComment, ""
			value.Style = yaml.FlowStyle
		}
	}
	for _, child := range node.Content {
		liftEmptyValueComments(child)
	}
}

// sameValue reports whether two nodes decode to the same data, whatever their style, quoting or comments.
// A node that does not decode is never the same as another.
func sameValue(a, b *yaml.Node) bool {
	var aValue, bValue any
	if a.Decode(&aValue) != nil || b.Decode(&bValue) != nil {
		return false
	}
	return reflect.DeepEqual(aValue, bValue)
}

// sequenceBasePath splits a sequence-element leaf path into its owning key path.
// It reports whether path is a sequence element at all.
// "deploy_branches[0]" yields ("deploy_branches", true); "squash" yields ("", false).
// Only a trailing index is recognised, so a nested element's owning path is the whole prefix before that index.
func sequenceBasePath(path string) (base string, isElement bool) {
	if !strings.HasSuffix(path, "]") {
		return "", false
	}
	open := strings.LastIndex(path, "[")
	if open <= 0 {
		return "", false
	}
	index := path[open+1 : len(path)-1]
	if index == "" {
		return "", false
	}
	for _, r := range index {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	return path[:open], true
}

// collectMappingKeyPaths records the dotted path of each mapping key under node in keys, whatever its value is.
// Keys inside a sequence are never recorded,
// and the map answers only whether a key is present.
func collectMappingKeyPaths(node *yaml.Node, prefix string, keys map[string]bool) {
	if node == nil {
		return
	}

	switch node.Kind {
	case yaml.DocumentNode:
		for _, child := range node.Content {
			collectMappingKeyPaths(child, prefix, keys)
		}

	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			key := node.Content[i].Value
			if key == "" {
				continue
			}
			path := key
			if prefix != "" {
				path = prefix + "." + key
			}
			keys[path] = true
			collectMappingKeyPaths(node.Content[i+1], path, keys)
		}
	}
}

// applyExistingOverrides copies each existing leaf's value, tag, and style onto the matching template leaf.
// Template-only leaves are left untouched.
func applyExistingOverrides(templateLeaves, existingLeaves map[string]*yaml.Node) {
	for path, existingLeaf := range existingLeaves {
		if templateLeaf, ok := templateLeaves[path]; ok {
			templateLeaf.Value = existingLeaf.Value
			templateLeaf.Tag = existingLeaf.Tag
			templateLeaf.Style = existingLeaf.Style
		}
	}
}

// collectSequencePaths records the dotted path of each sequence-valued mapping key under node,
// with its sequence node, in sequences.
// Nothing inside a sequence is recorded.
func collectSequencePaths(node *yaml.Node, prefix string, sequences map[string]*yaml.Node) {
	if node == nil {
		return
	}
	switch node.Kind {
	case yaml.DocumentNode:
		for _, child := range node.Content {
			collectSequencePaths(child, prefix, sequences)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			key := node.Content[i].Value
			if key == "" {
				continue
			}
			path := key
			if prefix != "" {
				path = prefix + "." + key
			}
			value := node.Content[i+1]
			if value.Kind == yaml.SequenceNode {
				sequences[path] = value
				continue
			}
			collectSequencePaths(value, path, sequences)
		}
	}
}

// applyExistingSequences replaces each template list's elements with the same-path existing list's, whole.
// A list the file shortened or emptied is not refilled from the template.
func applyExistingSequences(templateSequences, existingSequences map[string]*yaml.Node) {
	for path, existingSequence := range existingSequences {
		if templateSequence, ok := templateSequences[path]; ok {
			templateSequence.Content = existingSequence.Content
			templateSequence.Style = existingSequence.Style
		}
	}
}

// collectLeafPaths records the dotted path of each leaf under node in leaves.
func collectLeafPaths(node *yaml.Node, leaves map[string]*yaml.Node) {
	var paths []string
	collectLeafPathsHelper(node, "", leaves, &paths)
}

// collectLeafPathsHelper records the dotted path of each leaf under node in leaves and paths.
func collectLeafPathsHelper(node *yaml.Node, prefix string, leaves map[string]*yaml.Node, paths *[]string) {
	if node == nil {
		return
	}

	switch node.Kind {
	case yaml.DocumentNode:
		// A document usually holds one root node.
		for _, child := range node.Content {
			collectLeafPathsHelper(child, "", leaves, paths)
		}

	case yaml.MappingNode:
		for i := 0; i < len(node.Content); i += 2 {
			if i+1 >= len(node.Content) {
				break
			}
			keyNode := node.Content[i]
			valNode := node.Content[i+1]

			// A mapping key should be a scalar: its text is the key.
			key := keyNode.Value
			if key == "" {
				continue
			}

			var path string
			if prefix == "" {
				path = key
			} else {
				path = prefix + "." + key
			}

			collectLeafPathsHelper(valNode, path, leaves, paths)
		}

	case yaml.SequenceNode:
		for i, elem := range node.Content {
			// A list element's path ends in its index, such as "items[0]".
			indexPath := fmt.Sprintf("%s[%d]", prefix, i)
			collectLeafPathsHelper(elem, indexPath, leaves, paths)
		}

	case yaml.ScalarNode:
		if prefix != "" {
			leaves[prefix] = node
			*paths = append(*paths, prefix)
		}

	case yaml.AliasNode:
		// An alias repeats a node already collected, so it adds no leaf.
	}
}
