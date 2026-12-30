// csharp_formerspelling.go gives the spellings under which a C# member's glyph was written before quarry v0.8.2.
// A plan written then still holds them.

package planglyph

import (
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/quarry/glyph"
)

// csharpDottedName matches one dotted name in the text of a C# glyph.
var csharpDottedName = regexp.MustCompile(`[\p{L}\p{N}_@]+(?:\.[\p{L}\p{N}_@]+)*`)

// isOperatorName reports whether name, the name of a member glyph, is that of an operator.
func isOperatorName(name string) bool {
	return strings.Contains(" "+name, " operator ")
}

// csharpFormerSpellings returns the spellings a plan may hold for the member g beside g's own, none when it had no other.
// In them a type whose name is a built-in type's alias is written as the keyword, also where it is no such type.
// An explicit-interface operator lacks its interface, and a compound assignment operator its `=`.
func csharpFormerSpellings(g glyph.Glyph) []string {
	members := []glyph.Glyph{g}
	if isOperatorName(g.Name) {
		for length := 1; length < len(g.Owner); length++ {
			withoutInterface := g
			withoutInterface.Owner = g.Owner[:length]
			members = append(members, withoutInterface)
		}
		if operator, compound := strings.CutSuffix(g.Name, "="); compound && len(g.Params) == 1 {
			for _, member := range slices.Clone(members) {
				member.Name = operator
				members = append(members, member)
			}
		}
	}

	var spellings []string
	for _, member := range members {
		unit, text, _ := strings.Cut(member.String(), "#")
		aliased := csharpDottedName.ReplaceAllStringFunc(text, glyph.CanonicalCSharpType)
		spellings = append(spellings, unit+"#"+text, unit+"#"+aliased)
	}
	return slices.DeleteFunc(spellings, func(spelling string) bool { return spelling == g.String() })
}
