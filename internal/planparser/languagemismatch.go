// languagemismatch.go words the language rows a plan-language-mismatch names.

package planparser

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// DescribeForeignRows words rows, at least one language row with a glyph alphabet, for a plan-language-mismatch.
// files names each row with its source extensions, and way says which `language:` value to set.
// A row given twice is worded once.
func DescribeForeignRows(rows []langtable.Row) (files, way string) {
	var names, alphabets []string
	for _, row := range rows {
		name := fmt.Sprintf("%s (%s)", row.Name, strings.Join(row.Files.SourceExtensions, ", "))
		if !slices.Contains(names, name) {
			names = append(names, name)
			alphabets = append(alphabets, row.Plan.GlyphAlphabet)
		}
	}
	choice := "the language of the files"
	if len(names) > 1 {
		choice = "the glyph alphabet of any one of them"
	}
	return strings.Join(names, " and ") + " files only", "set `language:` to " + strings.Join(alphabets, " or ") + ", " + choice
}
