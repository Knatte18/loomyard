// plankind.go holds the registry of the plan-check code behind each plan kind a language row names.

package planparser

import "github.com/Knatte18/loomyard/internal/langtable"

// planKind is the plan-check code one plan kind turns on, beside the checks every glyph alphabet shares.
type planKind struct {
	// goToolchain turns on the checks that read Go source or the Go toolchain, the method signature check among them.
	goToolchain bool
	// resignsMembers turns on the rebinding of a re-signed member to its minted glyph and the batch boundary a re-sign draws.
	resignsMembers bool
}

// planKinds maps each plan kind to its code.
var planKinds = map[langtable.PlanKind]planKind{
	langtable.PlanNone:   {},
	langtable.PlanGo:     {goToolchain: true},
	langtable.PlanCSharp: {resignsMembers: true},
}
