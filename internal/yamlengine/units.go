// units.go reads a document as its units, each with its value's text and the comment that explains it.

package yamlengine

import (
	"cmp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Unit is one unit of a document: a value that is set and compared whole.
type Unit struct {
	// Path is the unit's dotted path.
	Path string
	// Comment is the text of the unit's own comment, or of the nearest mapping around it that has one.
	Comment string
	// Text is a scalar's own text, or a list or mapping as one line of flow YAML.
	Text string
	// Boolean reports that the value is a boolean and Text spells it true or false.
	Boolean bool
	value   *yaml.Node
}

// SameValue reports whether u and other hold the same data, whatever its style or quoting.
func (u Unit) SameValue(other Unit) bool {
	return sameValue(u.value, other.value)
}

// Expand returns the unit's text with its environment markers expanded from env.
func (u Unit) Expand(env map[string]string) (string, error) {
	expanded := deepCopyNode(u.value)
	if err := walkAndExpand(expanded, env); err != nil {
		return "", err
	}
	return unitText(expanded), nil
}

// Units returns every unit in doc, in the order doc holds them.
// A key at a declared openMaps path is one unit.
// When wholeEntries is true, every top-level key is one unit.
// An empty mapping is one unit too.
func Units(doc []byte, openMaps []string, wholeEntries bool) ([]Unit, error) {
	parsed, root, err := parseMappingRoot(doc, "doc")
	if err != nil || root == nil {
		return nil, err
	}
	about := commentText(cmp.Or(root.HeadComment, parsed.HeadComment))
	return unitRule{openMaps: openMaps, wholeEntries: wholeEntries}.unitsUnder(root, "", true, about), nil
}

// unitsUnder returns the units under the mapping at path.
// about is the comment of a unit that no comment of its own, or of a mapping below path, explains.
func (rule unitRule) unitsUnder(mapping *yaml.Node, path string, topLevel bool, about string) []Unit {
	var units []Unit
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		key, value := mapping.Content[i], mapping.Content[i+1]
		keyPath := joinKeyPath(path, key.Value)
		comment := cmp.Or(commentText(cmp.Or(key.LineComment, value.LineComment, key.HeadComment)), about)
		if rule.descends(value, keyPath, topLevel) && len(value.Content) > 0 {
			units = append(units, rule.unitsUnder(value, keyPath, false, comment)...)
			continue
		}
		units = append(units, Unit{
			Path: keyPath, Comment: comment, Text: unitText(value),
			Boolean: value.Tag == "!!bool" && (value.Value == "true" || value.Value == "false"), value: value,
		})
	}
	return units
}

// unitText returns the text of a unit's value.
func unitText(value *yaml.Node) string {
	if value.Kind == yaml.ScalarNode {
		return value.Value
	}
	return inlineValue(value)
}

// commentText returns the text of a YAML comment as one line, without its comment marks.
func commentText(comment string) string {
	var words []string
	for line := range strings.Lines(comment) {
		if text := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#")); text != "" {
			words = append(words, text)
		}
	}
	return strings.Join(words, " ")
}
