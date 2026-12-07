// seed.go holds CardSeeds: the files and names a plan's card targets seed for a test scoper, by a plan kind's seeder.
// It also holds the seeder by path of the none plan kind.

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

	// Names are the units the target names that a scope kind maps to files, such as type names or a dotted module.
	// Empty with an empty File means the target seeds nothing.
	Names []string
}

// seeder maps one target ref of a plan's card to its seed.
// hub is the language row of the hub whose test scoper reads the seed.
type seeder func(plan *Plan, hub langtable.Row, ref string) Seed

// CardSeeds returns one seed per target ref of every target group of cards, in card and body order.
// hub is the language row of the hub whose test scoper reads the seeds.
// seeded reports whether the plan seeds that scoper at all.
// A plan whose kind is none seeds through the seeder of hub's plan kind.
// A plan of any other kind seeds through its own kind's seeder, and only on a hub whose row names the same kind.
// A kind with no seeder seeds nothing, and a plan that seeds nothing yields nil and false.
// Every group type counts, a Rename group contributing both sides of each pair.
// Uses is left out, since it is read rather than written.
// It reads no disk: existence and the file extension are the caller's to judge.
func CardSeeds(plan *Plan, cards []Card, hub langtable.Row) (seeds []Seed, seeded bool) {
	kind := langtable.PlanNone
	if row, ok := plan.Row(); ok {
		kind = row.Plan.Kind
	}
	switch kind {
	case langtable.PlanNone:
		kind = hub.Plan.Kind
	case hub.Plan.Kind:
	default:
		return nil, false
	}
	seed := planKinds[kind].seed
	if seed == nil {
		return nil, false
	}
	for _, card := range cards {
		for _, group := range card.TargetGroups {
			for _, ref := range group.Refs {
				seeds = append(seeds, seed(plan, hub, ref))
			}
		}
	}
	return seeds, true
}

// seedByPath maps one target ref to the file it names.
// A path with a file extension seeds that File.
// So does a glyph or `plan:` handle whose unit is a source file of hub's row.
// Any other ref, such as a directory path, yields a seed with neither File nor Names.
func seedByPath(plan *Plan, hub langtable.Row, ref string) Seed {
	seed := Seed{Ref: ref}
	unit, fromGlyph, ok := refUnit(plan, ref)
	if !ok || !hasFileExtension(unit) || fromGlyph && !slices.Contains(hub.Files.SourceExtensions, path.Ext(unit)) {
		return seed
	}
	seed.File = path.Clean(unit)
	return seed
}
