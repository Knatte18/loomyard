// pythonseed.go holds CardPythonSeeds: the files and modules a Python plan's card targets seed for a test scoper.

package planparser

// PythonSeed is one card target as a Python test scoper reads it.
type PythonSeed struct {
	// Ref is the target as the card spells it.
	Ref string

	// File is the worktree-relative slash path the target names, empty when it names none.
	File string

	// Module is the dotted module the target's glyph or `plan:` handle names, empty when it names none.
	Module string
}

// CardPythonSeeds returns one seed per target ref of every target group of cards, in card and body order.
// seeded reports whether the plan's language seeds Python targets at all.
// A plan whose language row's plan kind seeds none yields nil and false, since its refs name no Python file or module.
// A plan with no glyph alphabet seeds the files its paths name.
// Every group type counts, a Rename group contributing both sides of each pair.
// Uses is left out, since it is read rather than written.
// A ref that names a file seeds that File.
// A glyph or `plan:` handle whose unit is a dotted module seeds that Module, for the module or a member of it.
// Any other ref, such as a directory path, yields a seed with neither File nor Module.
// It reads no disk: existence and the file extension are the caller's to judge.
func CardPythonSeeds(plan *Plan, cards []Card) (seeds []PythonSeed, seeded bool) {
	if !plan.kind().seedsPython {
		return nil, false
	}
	for _, card := range cards {
		for _, group := range card.TargetGroups {
			for _, ref := range group.Refs {
				seeds = append(seeds, pythonSeed(plan, ref))
			}
		}
	}
	return seeds, true
}

// pythonSeed maps one target ref to its seed.
func pythonSeed(plan *Plan, ref string) PythonSeed {
	seed := PythonSeed{Ref: ref}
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
		seed.Module = parsed.Unit
	}
	return seed
}
