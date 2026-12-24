// csharpseed.go holds the csharp plan kind's seeder: the files and type names a C# card target seeds.
// The seeds are the starting points of a type-closure test scope.
// It lives here so every ref-shape and glyph decision stays inside this package, per the Planparser Sole-Parser invariant.

package planparser

import (
	"strings"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// cSharpSeed maps one target ref to its seed.
// A ref that names a file seeds that File.
// A member glyph or `plan:` handle seeds each name of its owner chain as Names, outermost first.
// A glyph with no owner seeds its own name as a type, since C# has no namespace-level members.
// A seeded name drops its generic or arity suffix from the first `<` and a leading `@`.
// Any other ref, such as a directory path or a namespace-only self glyph, yields a seed with neither File nor Names.
func cSharpSeed(plan *Plan, _ langtable.Row, ref string) Seed {
	seed := Seed{Ref: ref}
	if file, ok := RefFile(plan, ref); ok {
		seed.File = file
		return seed
	}
	body := ref
	if stripped, isHandle := HandleBody(ref); isHandle {
		body = stripped
	}
	parsed, err := ParseRef(plan, body)
	if err != nil || parsed.IsSelf() {
		return seed
	}
	names := parsed.Owner
	if len(names) == 0 {
		names = []string{parsed.Name}
	}
	for _, name := range names {
		name, _, _ = strings.Cut(strings.TrimPrefix(name, "@"), "<")
		if name != "" {
			seed.Names = append(seed.Names, name)
		}
	}
	return seed
}
