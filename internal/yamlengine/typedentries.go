// typedentries.go sets values in a document whose top-level keys are names the user owns.
// Every name holds an entry of one declared shape.

package yamlengine

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// SetTypedEntries sets each pair's key in existing and returns the new document.
// Every top-level key is a name the user owns, and entry is the shape of the value under each.
// A key with no dot names a whole entry, and a dotted key one value the shape reaches below an entry.
// Where the shape takes a mapping, the value is one YAML flow mapping that holds only keys the shape reaches.
// Where it takes a string, the value is written as a string whatever its text.
// A dotted key into an entry existing lacks starts from the entry of that name in below, when below holds one.
// The other keys keep their order and comments, and a set key keeps its comments.
// No segment of a key may be empty, and each value a dotted key passes through must be a mapping or null.
func SetTypedEntries(existing, below []byte, pairs []KV, entry *Shape) ([]byte, error) {
	doc, root, err := parseMappingRoot(existing, "existing")
	if err != nil {
		return nil, err
	}
	_, belowRoot, err := parseMappingRoot(below, "lower")
	if err != nil {
		return nil, err
	}
	if root == nil {
		root = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		doc = &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{root}}
	}
	for _, pair := range pairs {
		shape, err := shapeUnder(&Shape{Entries: entry}, "", pair.Key, pair.Key)
		if err != nil {
			return nil, err
		}
		if name, _, dotted := strings.Cut(pair.Key, "."); dotted && belowRoot != nil && mappingIndex(root, name) < 0 {
			if at := mappingIndex(belowRoot, name); at >= 0 {
				setEntry(root, name, deepCopyNode(belowRoot.Content[at+1]))
			}
		}
		if shape.Fields != nil || shape.Entries != nil {
			err = setWholeOpenMap(root, pair, shape)
		} else {
			err = setShapedValue(root, pair, shape)
		}
		if err != nil {
			return nil, err
		}
	}
	return yaml.Marshal(doc)
}

// shapeUnder returns the shape of the value at the dotted path rest below the value at path walked, whose shape is shape.
// An empty walked is the document's root.
// key is the whole key a refusal names.
// rest must have no empty segment, name no key a fixed-key mapping lacks and go below no single value.
func shapeUnder(shape *Shape, walked, rest, key string) (*Shape, error) {
	for segment := range strings.SplitSeq(rest, ".") {
		switch {
		case segment == "":
			return nil, fmt.Errorf("config key %q holds an empty segment: each name between its dots must not be empty", key)
		case shape.Fields != nil:
			next, ok := shape.Fields[segment]
			if !ok {
				return nil, fmt.Errorf("unknown config key %s: %s holds no key %s; it holds %s", key, walked, segment, strings.Join(slices.Sorted(maps.Keys(shape.Fields)), ", "))
			}
			shape = next
		case shape.Entries != nil:
			shape = shape.Entries
		default:
			return nil, fmt.Errorf("unknown config key %s: %s holds one value, so no key lies under it", key, walked)
		}
		walked = joinKeyPath(walked, segment)
	}
	return shape, nil
}
