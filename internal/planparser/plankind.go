// plankind.go holds the registry of the plan-language code behind each plan kind a language row names:
// its plan checks and the card-target seeding a test scoper reads.

package planparser

import "github.com/Knatte18/loomyard/internal/langtable"

// planKind is the plan-language code one plan kind turns on:
// its plan checks, beside the checks every glyph alphabet shares, and the card-target seeding a test scoper reads.
type planKind struct {
	// goToolchain turns on the checks that read Go source or the Go toolchain, the method signature check among them.
	goToolchain bool
	// resignsMembers turns on the rebinding of a re-signed member to its minted glyph and the batch boundary a re-sign draws.
	resignsMembers bool
	// seedsCSharp turns on the mapping of card targets to the C# files and type names a test scoper starts from.
	seedsCSharp bool
	// seedsPython turns on the mapping of card targets to the Python files and modules a test scoper starts from.
	seedsPython bool
}

// planKinds maps each plan kind to its code.
var planKinds = map[langtable.PlanKind]planKind{
	// A plan of the none kind names files by path alone, and those files seed a C# or Python test scoper.
	langtable.PlanNone:   {seedsCSharp: true, seedsPython: true},
	langtable.PlanGo:     {goToolchain: true},
	langtable.PlanCSharp: {resignsMembers: true, seedsCSharp: true},
	langtable.PlanPython: {seedsPython: true},
}
