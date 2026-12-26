// lensset.go composes the one overlay document of a lenses.lens_set that lists several language layers.
// Each layer's prose is limited there to the files of its language.

package lenses

import (
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// LensSet is the value of lenses.lens_set: the names of the picked language layers, in order.
// A YAML scalar loads as a list of one, and an empty one as none.
type LensSet []string

// UnmarshalYAML accepts a scalar or a sequence of scalars.
func (s *LensSet) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode {
		return node.Decode((*[]string)(s))
	}
	*s = nil
	if node.Tag != "!!null" && node.Value != "" {
		*s = LensSet{node.Value}
	}
	return nil
}

const (
	// partsWithRest opens a composed lens that has a part for every file.
	partsWithRest = "This lens has one part per language. Read each file by the part that names its ending.\n"
	// partsAlone opens a composed lens that only language layers define.
	partsAlone = "This lens covers the files its parts name by ending, and no others. Read each such file by its part.\n"
	// restHeading heads the part of a composed lens for the files no language part names.
	restHeading = "Every other file:"
)

// lensPart is the prose one language layer gives a lens, with the endings of the files it covers.
type lensPart struct {
	endings []string
	prose   string
}

// composeLensSets returns the overlay document of the language layers names, each a shipped layer.
// A lens a layer defines has one part per layer that defines it, for the files of that layer's language.
// The base prose, when the base defines the lens, follows for every other file.
// A fan holds the base fan's entries, then what each layer appends to it, in the order of names and each lens once.
func composeLensSets(names []string) []byte {
	base := decodeLibrary("template", []byte(configTemplate))
	sets := lensSets()
	parts := map[string][]lensPart{}
	composed := library{Lenses: map[string]string{}, Fans: map[string][]string{}}
	for _, name := range names {
		layer := decodeLibrary(name, sets[name])
		endings := layerEndings(name)
		for lens, prose := range layer.Lenses {
			parts[lens] = append(parts[lens], lensPart{endings: endings, prose: prose})
		}
		for fan, entries := range layer.Fans {
			merged, started := composed.Fans[fan]
			if !started {
				composed.Fans[fan] = slices.Clone(entries)
				continue
			}
			for _, lens := range entries[len(base.Fans[fan]):] {
				if !slices.Contains(merged, lens) {
					merged = append(merged, lens)
				}
			}
			composed.Fans[fan] = merged
		}
	}
	for lens, lensParts := range parts {
		composed.Lenses[lens] = composeLens(lensParts, base.Lenses[lens])
	}
	document, err := yaml.Marshal(composed)
	if err != nil {
		panic(fmt.Sprintf("lenses: encode the composed layers %s: %v", strings.Join(names, ", "), err))
	}
	return document
}

// composeLens returns the prose of a lens made of parts and of rest, the prose for every other file, empty for none.
func composeLens(parts []lensPart, rest string) string {
	var text strings.Builder
	if rest == "" {
		text.WriteString(partsAlone)
	} else {
		text.WriteString(partsWithRest)
	}
	for _, part := range parts {
		fmt.Fprintf(&text, "\nFiles ending in %s:\n\n%s", strings.Join(part.endings, ", "), part.prose)
	}
	if rest != "" {
		fmt.Fprintf(&text, "\n%s\n\n%s", restHeading, rest)
	}
	return text.String()
}

// layerEndings returns the endings of the files the language layer name covers:
// the source extensions of the language row it is named for, by the row's name or its glyph alphabet's.
func layerEndings(name string) []string {
	row, ok := langtable.Shipped().PlanRow(name)
	if !ok || len(row.Files.SourceExtensions) == 0 {
		panic(fmt.Sprintf("lenses: the embedded layer %s is named for no language row with source files", name))
	}
	return row.Files.SourceExtensions
}

// library is a set of lenses and fans as a template or a language layer declares them.
type library struct {
	Lenses map[string]string   `yaml:"lenses"`
	Fans   map[string][]string `yaml:"fans"`
}

// decodeLibrary decodes the lenses and fans of an embedded document, which name names in a panic.
func decodeLibrary(name string, document []byte) library {
	var decoded library
	if err := yaml.Unmarshal(document, &decoded); err != nil {
		panic(fmt.Sprintf("lenses: decode the embedded document %s: %v", name, err))
	}
	return decoded
}
