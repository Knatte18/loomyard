// pythonseed.go holds the python plan kind's seeder: the files and modules a Python card target seeds for a test scoper.

package planparser

import "github.com/Knatte18/loomyard/internal/langtable"

// pythonSeed maps one target ref to its seed.
// A ref that names a file seeds that File.
// A glyph or `plan:` handle whose unit is a dotted module seeds that module as its one name.
// It does so for the module and for a member of it.
// Any other ref, such as a directory path, yields a seed with neither File nor Names.
func pythonSeed(plan *Plan, _ langtable.Row, ref string) Seed {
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
	if err != nil {
		return seed
	}
	if _, isPath := parsed.UnitPath(); !isPath {
		seed.Names = []string{parsed.Unit}
	}
	return seed
}
