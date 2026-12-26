// plankind.go holds the registry of the plan-language code behind each plan kind a language row names:
// its plan checks and its seeding of card targets for test scoping.

package planparser

import "github.com/Knatte18/loomyard/internal/langtable"

// planKind is the plan-language code one plan kind turns on:
// its plan checks, beside the checks every glyph alphabet shares, and its seeding of card targets for test scoping.
type planKind struct {
	// resignsMembers turns on the rebinding of a re-signed member to its minted glyph and the batch boundary a re-sign draws.
	resignsMembers bool
	// slashFreeSelfNamesNoPath marks an alphabet whose slash-free self glyph names a unit, not a disk path.
	// It turns on rename-namespace-pair, which refuses a Rename pair whose slash-free old side names nothing on disk.
	slashFreeSelfNamesNoPath bool
	// seed maps a card target to its test-scoping seed.
	// It is nil for a kind whose plans seed no test scoping.
	seed seeder
}

// isGoRow reports whether row has the go plan kind.
// That kind turns on the checks that read Go source or the Go toolchain, the method signature check among them.
func isGoRow(row langtable.Row) bool {
	return row.Plan.Kind == langtable.PlanGo
}

// planKinds maps each plan kind to its code.
var planKinds = map[langtable.PlanKind]planKind{
	// A plan of the none kind seeds through the kind of the row that reads the seeds,
	// so this seeder serves a reader whose kind is none too.
	langtable.PlanNone: {seed: seedByPath},
	// The code of the go kind is what isGoRow turns on, since the seeders below read it too.
	langtable.PlanGo: {},
	langtable.PlanCSharp: {
		resignsMembers:           true,
		slashFreeSelfNamesNoPath: true,
		seed:                     cSharpSeed,
	},
	langtable.PlanPython: {seed: pythonSeed},
}
