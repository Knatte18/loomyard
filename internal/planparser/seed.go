// seed.go holds CardSeeds: the files and names a plan's card targets seed for a test scoper.
// It also holds the seeder by path of the none plan kind, and the seeder of a plan of another language.

package planparser

import (
	"path"
	"slices"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// Seed is one card target as a test scoper reads it.
type Seed struct {
	// Ref is the target as the card spells it.
	Ref string

	// File is the worktree-relative slash path the target names, empty when it names none.
	File string

	// Names are the units the target names, still to be mapped to files, such as type names or a dotted module.
	// Empty with an empty File means the target seeds nothing.
	Names []string

	// Language is the name of the language row whose code the target names by a member symbol that gives no file.
	// It is set only when that row is another than the one the seeds are read for.
	Language string
}

// seeder maps one target ref of a plan's card to its seed.
// reader is the language row whose test scoper reads the seed.
type seeder func(plan *Plan, reader langtable.Row, ref string) Seed

// CardSeeds returns one seed per target ref of every target group of cards, in card and body order.
// reader is the language row whose test scoper reads the seeds.
// seeded reports whether the plan seeds that scoper at all.
// A plan of reader's own language, or of one with no glyph alphabet, seeds by the rules of reader's plan kind.
// A kind with no seeding rules yields nil and false.
// A plan of another language seeds the files its refs name, and names its language for a member symbol that gives none.
// Every group type counts, a Rename group contributing both sides of each pair.
// Uses is left out, since it is read rather than written.
// It reads no disk: existence and the file extension are the caller's to judge.
func CardSeeds(plan *Plan, cards []Card, reader langtable.Row) (seeds []Seed, seeded bool) {
	seed := planKinds[reader.Plan.Kind].seed
	if row, ok := plan.Row(); ok && row.Name != reader.Name && row.Plan.GlyphAlphabet != "" {
		seed = seedOfOtherLanguage
	}
	if seed == nil {
		return nil, false
	}
	for _, card := range cards {
		for _, group := range card.TargetGroups {
			for _, ref := range group.Refs {
				seeds = append(seeds, seed(plan, reader, ref))
			}
		}
	}
	return seeds, true
}

// seedByPath maps one target ref to the file it names.
// A path with a file extension seeds that File.
// So does a glyph or `plan:` handle whose unit is a source file of reader's row.
// Any other ref, such as a directory path, yields a seed with neither File nor Names.
func seedByPath(plan *Plan, reader langtable.Row, ref string) Seed {
	seed := Seed{Ref: ref}
	unit, fromGlyph, ok := refUnit(plan, ref)
	if !ok || !hasFileExtension(unit) || fromGlyph && !slices.Contains(reader.Files.SourceExtensions, path.Ext(unit)) {
		return seed
	}
	seed.File = path.Clean(unit)
	return seed
}

// seedOfOtherLanguage maps one target ref of a plan whose language is not the reader's.
// A ref that names a file seeds that File, whatever its language.
// A member glyph or `plan:` handle that gives no file seeds the plan's Language, since it names a symbol of it.
// Any other ref, such as a directory path or a self glyph, yields a seed with none of the three.
// A self glyph may spell a file with no extension.
func seedOfOtherLanguage(plan *Plan, _ langtable.Row, ref string) Seed {
	seed := Seed{Ref: ref}
	if file, ok := RefFile(plan, ref); ok {
		seed.File = file
		return seed
	}
	body := ref
	if stripped, isHandle := HandleBody(ref); isHandle {
		body = stripped
	}
	if parsed, err := ParseRef(plan, body); err == nil && !parsed.IsSelf() {
		row, _ := plan.Row()
		seed.Language = row.Name
	}
	return seed
}
