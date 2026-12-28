// `move.go` implements the comment-keeping move of renamed keys in a YAML document.

package yamlengine

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// MoveOutcome says what a key move did with an old key.
type MoveOutcome string

const (
	// MoveDone put the old key's value at its new path.
	MoveDone MoveOutcome = "moved"
	// MoveDroppedNull removed an old key holding null, since an absent new path gives the same default.
	MoveDroppedNull MoveOutcome = "dropped-null"
	// MoveDroppedNewSet removed an old key whose new path the document already held, keeping the new path's value.
	MoveDroppedNewSet MoveOutcome = "dropped-new-set"
	// MoveDropped removed an old key the move maps to the empty path, which names no new place.
	MoveDropped MoveOutcome = "dropped"
)

// Move is one change a key move made: the old and new dotted paths and the outcome.
// The paths are relative to the prefix moved under, or to the root for a move without a prefix.
type Move struct {
	Old     string
	New     string
	Outcome MoveOutcome
}

// Line returns what the move did as one line that calls its keys oldName and newName.
// newName is unused for a key that has no new place.
func (m Move) Line(oldName, newName string) string {
	switch m.Outcome {
	case MoveDone:
		return fmt.Sprintf("moved %s to %s", oldName, newName)
	case MoveDroppedNull:
		return fmt.Sprintf("dropped %s, which was null", oldName)
	case MoveDroppedNewSet:
		return fmt.Sprintf("dropped %s, since %s is set", oldName, newName)
	case MoveDropped:
		return fmt.Sprintf("dropped %s, which no loader reads", oldName)
	}
	panic(fmt.Sprintf("yamlengine: unknown move outcome %q", m.Outcome))
}

// mappingUnder returns the mapping that prefix, one key per level, leads to from root.
// It returns nil when a step is absent or not a mapping.
func mappingUnder(root *yaml.Node, prefix []string) *yaml.Node {
	under := root
	for _, segment := range prefix {
		at := mappingIndex(under, segment)
		if at < 0 || under.Content[at+1].Kind != yaml.MappingNode {
			return nil
		}
		under = under.Content[at+1]
	}
	return under
}

// moveKey takes the dotted key old out of the mapping from and puts it at the dotted newPath in the mapping to.
// The two may be the same mapping.
// A mapping it leaves empty in from is removed with its key.
// The key lands nowhere when newPath is empty or held in to, or when its value is null.
// Every value already on the way to newPath must be a mapping or null.
// held reports whether from held old; when it did not, nothing changes.
func moveKey(from, to *yaml.Node, old, newPath string) (change Move, held bool, err error) {
	parentPath, name := splitLastSegment(old)
	parent := from
	if parentPath != "" {
		parent = FindValueNode(from, parentPath)
	}
	if parent == nil || parent.Kind != yaml.MappingNode {
		return Move{}, false, nil
	}
	at := mappingIndex(parent, name)
	if at < 0 {
		return Move{}, false, nil
	}
	key, value := parent.Content[at], parent.Content[at+1]

	change = Move{Old: old, New: newPath, Outcome: MoveDone}
	switch {
	case newPath == "":
		change.Outcome = MoveDropped
	case nodeShape(value) == "null":
		change.Outcome = MoveDroppedNull
	case FindValueNode(to, newPath) != nil:
		change.Outcome = MoveDroppedNewSet
	}
	removeKey(from, strings.Split(old, "."), "", nil)
	if change.Outcome != MoveDone {
		return change, true, nil
	}

	target, newName, err := parentMappingOf(to, newPath)
	if err != nil {
		return Move{}, true, fmt.Errorf("move %s to %s: %w", old, newPath, err)
	}
	// A flow mapping holding block entries and their comments marshals as invalid YAML, so it takes block style.
	target.Style &^= yaml.FlowStyle
	renamed := *key
	renamed.Value = newName
	target.Content = append(target.Content, &renamed, value)
	return change, true, nil
}

// MoveKeys moves keys of the YAML document existing to their new places.
// moves maps each old dotted key to its new dotted path, both under the mapping that prefix leads to.
// prefix holds one key per level, so a key holding a dot is addressed as it is;
// an empty prefix is the root.
// A moved key keeps its value and comments,
// and missing mappings on the new path are created in block style.
// An alias that a move leaves ahead of its anchor, or without it, is written as a copy of the anchored value.
// An old key holding null is dropped,
// and so is one whose new path is already held.
// An old key mapped to the empty path is dropped whatever it holds.
// An old key that is also the area its new path lies under is left alone while it holds a mapping.
// The changes are returned sorted by old key.
// A document holding no old key, or no mapping at prefix, is returned byte for byte with no change.
func MoveKeys(existing []byte, prefix []string, moves map[string]string) ([]byte, []Move, error) {
	doc, root, err := parseMappingRoot(existing, "existing")
	if err != nil {
		return nil, nil, err
	}
	if root == nil {
		return existing, nil, nil
	}
	under := mappingUnder(root, prefix)
	if under == nil {
		return existing, nil, nil
	}

	namesOwnArea := func(old string) bool { return strings.HasPrefix(moves[old], old+".") }
	order := slices.Sorted(maps.Keys(moves))
	slices.SortStableFunc(order, func(a, b string) int {
		switch {
		case namesOwnArea(a) == namesOwnArea(b):
			return 0
		case namesOwnArea(a):
			return -1
		}
		return 1
	})

	var done []Move
	for _, old := range order {
		if namesOwnArea(old) {
			if value := FindValueNode(under, old); value != nil && value.Kind == yaml.MappingNode {
				continue
			}
		}
		change, held, err := moveKey(under, under, old, moves[old])
		if err != nil {
			return nil, nil, err
		}
		if held {
			done = append(done, change)
		}
	}

	if len(done) == 0 {
		return existing, nil, nil
	}
	slices.SortFunc(done, func(a, b Move) int { return cmp.Compare(a.Old, b.Old) })
	if len(root.Content) == 0 {
		return []byte{}, done, nil
	}
	inlineStrandedAliases(doc, map[string]*yaml.Node{})
	moved, err := yaml.Marshal(doc)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal YAML: %w", err)
	}
	return moved, done, nil
}

// AreaLeafMoves expands one area of a YAML document to a table of leaf moves.
// prefix holds one key per level and leads to the mapping the paths are relative to;
// an empty prefix is the root.
// area and newArea are dotted paths relative to that mapping,
// and an empty area names the mapping itself.
// Each leaf the document holds under area maps to the same leaf path under newArea.
// A leaf is any value that is not a mapping, a sequence included;
// a flow mapping is expanded like a block one.
// When the value at area is itself not a mapping, null included, area maps to newArea, a dot and scalarLeaf.
// When scalarLeaf is empty, area maps to newArea alone.
// An absent area, or no mapping at prefix, returns an empty table.
func AreaLeafMoves(document []byte, prefix []string, area, newArea, scalarLeaf string) (map[string]string, error) {
	_, root, err := parseMappingRoot(document, "document")
	if err != nil {
		return nil, err
	}
	table := map[string]string{}
	if root == nil {
		return table, nil
	}
	node := mappingUnder(root, prefix)
	if area != "" {
		node = FindValueNode(node, area)
	}
	switch {
	case node == nil:
	case node.Kind == yaml.MappingNode:
		collectLeafMoves(node, area, newArea, table)
	case scalarLeaf == "":
		table[area] = newArea
	default:
		table[area] = joinKeyPath(newArea, scalarLeaf)
	}
	return table, nil
}

// `collectLeafMoves` records in table, for every leaf under mapping, its old path mapped to its path under newPath.
// oldPath is the dotted path of mapping, empty at the root.
func collectLeafMoves(mapping *yaml.Node, oldPath, newPath string, table map[string]string) {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		name, value := mapping.Content[i].Value, mapping.Content[i+1]
		if value.Kind == yaml.MappingNode {
			collectLeafMoves(value, joinKeyPath(oldPath, name), joinKeyPath(newPath, name), table)
			continue
		}
		table[joinKeyPath(oldPath, name)] = joinKeyPath(newPath, name)
	}
}

// MoveBetween moves keys of the YAML document from into the YAML document to.
// moves maps each old dotted key in from to its new dotted path in to, both from the root.
// A moved key keeps its value and comments,
// and missing mappings on the new path are created in block style.
// An old key holding null is dropped,
// and so is one whose new path to already holds.
// An old key mapped to the empty path is dropped whatever it holds.
// A mapping that a move leaves empty in from is removed with its key.
// An alias that a move leaves without its anchor in the document it lands in is written as a copy of the anchored value.
// An absent or empty to starts as an empty mapping.
// The changes are returned sorted by old key.
// A from holding no old key is returned byte for byte with to unchanged and no change.
// A from that a move leaves with no key is returned as zero bytes.
func MoveBetween(from, to []byte, moves map[string]string) (movedFrom, movedTo []byte, changes []Move, err error) {
	fromDoc, fromRoot, err := parseMappingRoot(from, "from")
	if err != nil {
		return nil, nil, nil, err
	}
	toDoc, toRoot, err := parseMappingRoot(to, "to")
	if err != nil {
		return nil, nil, nil, err
	}
	if fromRoot == nil {
		return from, to, nil, nil
	}
	if toRoot == nil {
		toRoot = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		toDoc = &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{toRoot}}
	}

	landed := false
	for _, old := range slices.Sorted(maps.Keys(moves)) {
		change, held, err := moveKey(fromRoot, toRoot, old, moves[old])
		if err != nil {
			return nil, nil, nil, err
		}
		if held {
			changes = append(changes, change)
			landed = landed || change.Outcome == MoveDone
		}
	}

	if len(changes) == 0 {
		return from, to, nil, nil
	}
	movedFrom, movedTo = []byte{}, to
	if len(fromRoot.Content) > 0 {
		inlineStrandedAliases(fromDoc, map[string]*yaml.Node{})
		if movedFrom, err = yaml.Marshal(fromDoc); err != nil {
			return nil, nil, nil, fmt.Errorf("marshal YAML: %w", err)
		}
	}
	if landed {
		inlineStrandedAliases(toDoc, map[string]*yaml.Node{})
		if movedTo, err = yaml.Marshal(toDoc); err != nil {
			return nil, nil, nil, fmt.Errorf("marshal YAML: %w", err)
		}
	}
	return movedFrom, movedTo, changes, nil
}

// InlineStrandedAliases replaces every alias under document whose anchor is not written before it.
// Each one becomes a copy of the anchored value.
// A replaced alias keeps its own comments.
func InlineStrandedAliases(document *yaml.Node) {
	inlineStrandedAliases(document, map[string]*yaml.Node{})
}

// `inlineStrandedAliases` replaces, in document order under node, every alias whose anchored node is not yet written.
// anchors maps each anchor name written so far to the node it names.
// A replaced alias keeps its own comments and holds a copy of the anchored value.
func inlineStrandedAliases(node *yaml.Node, anchors map[string]*yaml.Node) {
	if node.Kind == yaml.AliasNode {
		if anchors[node.Value] != node.Alias {
			copied := CopyWithoutAnchors(node.Alias)
			copied.HeadComment, copied.LineComment, copied.FootComment = node.HeadComment, node.LineComment, node.FootComment
			*node = *copied
		}
		return
	}
	if node.Anchor != "" {
		anchors[node.Anchor] = node
	}
	for _, child := range node.Content {
		inlineStrandedAliases(child, anchors)
	}
}

// CopyWithoutAnchors returns a deep copy of node that declares no anchor and holds no alias.
func CopyWithoutAnchors(node *yaml.Node) *yaml.Node {
	if node.Kind == yaml.AliasNode {
		return CopyWithoutAnchors(node.Alias)
	}
	copied := *node
	copied.Anchor = ""
	copied.Content = nil
	for _, child := range node.Content {
		copied.Content = append(copied.Content, CopyWithoutAnchors(child))
	}
	return &copied
}
