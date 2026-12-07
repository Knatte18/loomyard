// plankind.go holds the registry of the plan-language code behind each plan kind a language row names:
// its plan checks, its parse of a quarry-minted id and the card-target seeding a test scoper reads.

package planparser

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/quarry/glyph"
)

// planKind is the plan-language code one plan kind turns on:
// its plan checks, beside the checks every glyph alphabet shares, and the card-target seeding a test scoper reads.
type planKind struct {
	// goToolchain turns on the checks that read Go source or the Go toolchain, the method signature check among them.
	goToolchain bool
	// resignsMembers turns on the rebinding of a re-signed member to its minted glyph and the batch boundary a re-sign draws.
	resignsMembers bool
	// slashFreeSelfNamesNoPath marks an alphabet whose slash-free self glyph names a unit, not a disk path.
	// It turns on rename-namespace-pair, which refuses a Rename pair whose slash-free old side names nothing on disk.
	slashFreeSelfNamesNoPath bool
	// parseMintedID parses an id quarry minted for a member under the kind's alphabet.
	// It is nil for a kind whose ids need no parse of their own.
	parseMintedID func(id string) (glyph.Glyph, error)
	// seed maps a card target to the seed a test scoper starts from.
	// It is nil for a kind whose plans seed no test scoper.
	seed seeder
}

// planKinds maps each plan kind to its code.
var planKinds = map[langtable.PlanKind]planKind{
	// A plan of the none kind seeds through the hub row's kind, so this seeder serves a hub whose kind is none too.
	langtable.PlanNone: {seed: seedByPath},
	langtable.PlanGo:   {goToolchain: true},
	langtable.PlanCSharp: {
		resignsMembers:           true,
		slashFreeSelfNamesNoPath: true,
		parseMintedID:            parseMintedCSharpID,
		seed:                     cSharpSeed,
	},
	langtable.PlanPython: {seed: pythonSeed},
}

// parseMintedCSharpID parses an id quarry minted for a C# member.
// Such an id is a C# glyph whatever ref spelling the plan uses.
func parseMintedCSharpID(id string) (glyph.Glyph, error) {
	return glyph.Parse(glyph.CSharp, id)
}

// ParseMintedID parses id, an id quarry minted for a member, in the alphabet the plan's kind mints ids in.
// A caller reading a quarry answer uses it so that it never chooses an alphabet itself.
// It returns an error under a kind that parses no minted id of its own.
func (p *Plan) ParseMintedID(id string) (glyph.Glyph, error) {
	parse := p.kind().parseMintedID
	if parse == nil {
		return glyph.Glyph{}, fmt.Errorf("plan language %q parses no minted id %q", p.Language, id)
	}
	return parse(id)
}
