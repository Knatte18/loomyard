// pernameshape.go reads the entry keys of a per-name map from a declared shape.

package yamlengine

import "gopkg.in/yaml.v3"

// addShapedEntries fills in kinds and leaves for each per-name map that kinds lacks and shapes gives an entry.
// Such a map's entries are mappings, and each scalar field of an entry gets the leaf a set writes it after.
func addShapedEntries(perNameMaps []string, shapes map[string]*Shape, kinds map[string]yaml.Kind, leaves map[string]map[string]*yaml.Node) {
	for _, path := range perNameMaps {
		shape := shapes[path]
		if _, held := kinds[path]; held || shape == nil || shape.Entries == nil {
			continue
		}
		kinds[path] = yaml.MappingNode
		leaves[path] = make(map[string]*yaml.Node, len(shape.Entries.Fields))
		for name, field := range shape.Entries.Fields {
			// A null tag makes a set resolve the tag from the value's own text.
			tag := "!!null"
			if field.Text {
				tag = "!!str"
			}
			leaves[path][name] = &yaml.Node{Kind: yaml.ScalarNode, Tag: tag}
		}
	}
}
