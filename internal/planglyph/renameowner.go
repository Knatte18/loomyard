// renameowner.go decides which owner a Rename pair's new side stands under.
// A member keeps its unit and its owner, unless the plan renames that owner too.

package planglyph

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/glyph"
	"github.com/Knatte18/quarry/quarry"
)

// symbolRename is one symbol Rename pair: the glyph it renames, the glyph it writes for it, and the ID of its card.
type symbolRename struct {
	card     string
	from, to glyph.Glyph
}

// symbolRenames returns the symbol Rename pairs of cards.
// The old side is the resolved symbol's own glyph when results holds an answer for it.
// A pair with a side that is no member glyph is left out.
func symbolRenames(plan *planparser.Plan, cards []planparser.Card, results map[string]quarry.ResolveResult) []symbolRename {
	var renames []symbolRename
	for _, c := range cards {
		for _, p := range c.Pairs {
			from, err := planparser.ParseRef(plan, p.Old)
			if err != nil || from.IsSelf() {
				continue
			}
			if r := results[p.Old]; len(r.Symbols) > 0 {
				from = r.Symbols[0].Glyph
			}
			to, err := planparser.ParseRefIn(from.Lang, resolveKeyFor(p.New))
			if err != nil || to.IsSelf() {
				continue
			}
			renames = append(renames, symbolRename{card: c.ID(), from: from, to: to})
		}
	}
	return renames
}

// newOwnerName returns the name r gives component i of the owner chain of member, and whether r renames that component.
// foreign tells that the component may name a type another unit declares.
// Such a component matches by its bare name and keeps its type arguments.
func (r symbolRename) newOwnerName(member glyph.Glyph, i int, foreign bool) (string, bool) {
	if r.from.Lang != member.Lang {
		return "", false
	}
	if !foreign {
		declared := append(slices.Clone(r.from.Owner), r.from.Name)
		return r.to.Name, r.from.Unit == member.Unit && slices.Equal(declared, member.Owner[:i+1])
	}
	arguments := typeParameters(member.Owner[i])
	bareOld := strings.TrimSuffix(r.from.Name, typeParameters(r.from.Name))
	bareNew := strings.TrimSuffix(r.to.Name, typeParameters(r.to.Name))
	return bareNew + arguments, bareOld+arguments == member.Owner[i]
}

// renamedOwner returns the owner chain of newHandle, the new side of a Rename pair on card.
// The pair's old side oldRef declares sym.
// A component of the chain may differ from sym's own only when one of renames gives it that name.
// Any other changed owner or unit is a rename-not-a-rename finding.
// An owner left as it was while the same card renames it is one too.
func renamedOwner(renames []symbolRename, card, oldRef, newHandle string, sym quarry.Symbol) ([]string, Finding, bool) {
	body, _ := planparser.HandleBody(newHandle)
	written, err := planparser.ParseRefIn(sym.Glyph.Lang, body)
	if err != nil || written.IsSelf() {
		return nil, notARename(card, fmt.Sprintf("Rename pair's new side %q is no %s member glyph; write it as its old side %q is written, with the new name",
			newHandle, codeOf(sym.Glyph.Lang).displayName, oldRef)), false
	}

	foreignFrom := len(sym.Glyph.Owner)
	if from := codeOf(sym.Glyph.Lang).foreignOwnersFrom; from != nil {
		foreignFrom = from(sym)
	}
	// wanted is the owner chain once the card's own renames are made.
	wanted := slices.Clone(sym.Glyph.Owner)
	accepted := len(written.Owner) == len(wanted)
	for i, old := range sym.Glyph.Owner {
		renamed, kept := false, true
		for _, r := range renames {
			name, ok := r.newOwnerName(sym.Glyph, i, i >= foreignFrom)
			if !ok {
				continue
			}
			if r.card == card {
				wanted[i], kept = name, false
			}
			renamed = renamed || i < len(written.Owner) && written.Owner[i] == name
		}
		if i < len(written.Owner) && !renamed && (written.Owner[i] != old || !kept) {
			accepted = false
		}
	}

	oldUnit := sym.Glyph.Unit
	if g, err := planparser.ParseRefIn(sym.Glyph.Lang, oldRef); err == nil && g.Unit == written.Unit {
		oldUnit = g.Unit
	}
	if accepted && written.Unit == oldUnit {
		return written.Owner, Finding{}, true
	}

	way := written
	way.Unit, way.Owner = sym.Glyph.Unit, wanted
	advice := fmt.Sprintf("write it as %q", planparser.NewHandle(way.String()))
	if way.String() == sym.Glyph.String() {
		advice = "give the new side a new name in the old side's unit and owner"
	}
	if !accepted {
		advice += ", add a pair that renames the owner"
	}
	return nil, notARename(card, fmt.Sprintf("Rename pair's new side %q does not stand in the unit and owner its old side %q has once this card's renames are made; "+
		"%s, or, to move the symbol, delete the old symbol and create the new one", newHandle, oldRef, advice)), false
}

// rustForeignOwners returns zero: an impl block may stand in another file than its type and its trait.
func rustForeignOwners(quarry.Symbol) int {
	return 0
}

// csharpForeignOwners returns the index in sym's owner chain of its explicit interface, which any namespace may declare.
// It is the chain's length when sym implements none.
func csharpForeignOwners(sym quarry.Symbol) int {
	return len(sym.Glyph.Owner) - explicitQualifier(sym.Glyph, sym.Signature)
}
