// renameowner.go decides what a Rename pair's new side may write for the types its old side names.
// A member keeps its unit, its owner and its parameter list, save the types the plan renames.

package planglyph

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/glyph"
	"github.com/Knatte18/quarry/quarry"
)

// symbolRename is one symbol Rename pair: the glyph it renames, the glyph it writes for it and its card's place.
type symbolRename struct {
	// card is the number of the pair's card, and zero for a card that is already built.
	card int
	// renamesType reports whether the old side resolved to a type.
	renamesType bool
	from, to    glyph.Glyph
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
			renamesType := false
			if r := results[p.Old]; len(r.Symbols) > 0 {
				from = r.Symbols[0].Glyph
				renamesType = r.Symbols[0].Kind == quarry.KindType
			}
			to, err := planparser.ParseRefIn(from.Lang, resolveKeyFor(p.New))
			if err != nil || to.IsSelf() {
				continue
			}
			renames = append(renames, symbolRename{card: c.Number, renamesType: renamesType, from: from, to: to})
		}
	}
	return renames
}

// planRenames returns the symbol Rename pairs of cards and of built, the cards already built.
func planRenames(plan *planparser.Plan, cards, built []planparser.Card, results map[string]quarry.ResolveResult) []symbolRename {
	renames := symbolRenames(plan, cards, results)
	for _, r := range symbolRenames(plan, built, results) {
		r.card = 0
		renames = append(renames, r)
	}
	return renames
}

// bareName returns name without its angle-bracketed suffix.
func bareName(name string) string {
	return strings.TrimSuffix(name, typeParameters(name))
}

// ownUnitGlyph returns the glyph the symbol r renames would have, were it declared by member's own unit.
func (r symbolRename) ownUnitGlyph(member glyph.Glyph) string {
	return glyph.Glyph{Lang: member.Lang, Unit: member.Unit, Name: r.from.Name}.String()
}

// namesTypeFor reports whether a bare type name that member's glyph spells may mean the symbol r renames.
// It may when r renames a symbol of member's own unit, or when results shows no declaration of that name there.
func (r symbolRename) namesTypeFor(member glyph.Glyph, results map[string]quarry.ResolveResult) bool {
	if r.from.Unit == member.Unit {
		return true
	}
	switch results[r.ownUnitGlyph(member)].Status {
	case quarry.StatusFound, quarry.StatusMultipart, quarry.StatusAmbiguous:
		return false
	default:
		return true
	}
}

// ownUnitTypeTargets returns, sorted, the glyphs to resolve for the names that renames renames in another unit.
// Each answers whether the unit of a member that spells such a name declares a type of it.
func ownUnitTypeTargets(renames []symbolRename) []string {
	var targets []string
	for _, member := range renames {
		if codeOf(member.from.Lang).foreignOwnersFrom == nil {
			continue
		}
		spelled := make(map[string]bool)
		for _, part := range slices.Concat(member.from.Owner, member.from.Params) {
			for _, name := range strings.FieldsFunc(part, func(r rune) bool { return !isIdentifierRune(r) }) {
				spelled[name] = true
			}
		}
		for _, r := range renames {
			if r.from.Lang == member.from.Lang && r.from.Unit != member.from.Unit && spelled[bareName(r.from.Name)] {
				targets = append(targets, r.ownUnitGlyph(member.from))
			}
		}
	}
	slices.Sort(targets)
	return slices.Compact(targets)
}

// anyArity ends the key of a type name that matches whatever type argument list follows it.
const anyArity = "*"

// retypedNames maps each way member's glyph may spell a type that the card numbered card renames to its new bare name.
// A key is the old name, alone or qualified, with its arity suffix.
// Under an alphabet whose names have no arity, the key ends in anyArity.
func retypedNames(renames []symbolRename, card int, member glyph.Glyph, results map[string]quarry.ResolveResult) map[string]string {
	names := make(map[string]string)
	suffix := anyArity
	if codeOf(member.Lang).namesCarryArity {
		suffix = ""
	}
	for _, r := range renames {
		if r.card != card || !r.renamesType || r.from.Lang != member.Lang || !r.namesTypeFor(member, results) {
			continue
		}
		chain := strings.Join(append(slices.Clone(r.from.Owner), r.from.Name), ".")
		for _, spelling := range []string{r.from.Name, chain, r.from.Unit + "." + chain} {
			names[spelling+suffix] = bareName(r.to.Name)
		}
	}
	return names
}

// aritySuffix returns the arity suffix, such as "<,>", of the type argument list that opens text, and "" when none does.
func aritySuffix(text string) string {
	if !strings.HasPrefix(text, "<") {
		return ""
	}
	depth, commas := 0, 0
	for _, r := range text {
		switch r {
		case '<', '(', '[':
			depth++
		case '>', ')', ']':
			depth--
			if depth == 0 {
				return "<" + strings.Repeat(",", commas) + ">"
			}
		case ',':
			if depth == 1 {
				commas++
			}
		}
	}
	return ""
}

// replaceIdentifiers returns text with each type name that names holds replaced by the name it maps to.
// A name is looked up with the qualifier written before it, so another qualifier's namesake stays.
func replaceIdentifiers(text string, names map[string]string) string {
	var out strings.Builder
	// qualifier is the dotted or path prefix written right before the next identifier.
	qualifier := ""
	for text != "" {
		end := strings.IndexFunc(text, func(r rune) bool { return !isIdentifierRune(r) })
		switch end {
		case 0:
			r, size := utf8.DecodeRuneInString(text)
			if r == '.' || r == ':' {
				qualifier += text[:size]
			} else {
				qualifier = ""
			}
			out.WriteString(text[:size])
			text = text[size:]
			continue
		case -1:
			end = len(text)
		}
		word := text[:end]
		text = text[end:]
		renamed, ok := names[qualifier+word+aritySuffix(text)]
		if !ok {
			renamed, ok = names[qualifier+word+anyArity]
		}
		qualifier += word
		if ok {
			word = renamed
		}
		out.WriteString(word)
	}
	return out.String()
}

// replaceTypeArguments returns name with names replaced inside its angle-bracketed suffix alone.
func replaceTypeArguments(name string, names map[string]string) string {
	return bareName(name) + replaceIdentifiers(typeParameters(name), names)
}

// replaceInEach returns a copy of list with replace applied to each entry under names.
func replaceInEach(list []string, names map[string]string, replace func(string, map[string]string) string) []string {
	replaced := make([]string, len(list))
	for i, entry := range list {
		replaced[i] = replace(entry, names)
	}
	return replaced
}

// newOwnerName returns the name r gives component i of the owner chain of member, and whether r renames that component.
// foreign tells that the component may name a type another unit declares.
// Such a component matches by its bare name and keeps its type arguments.
// A pair of another unit matches a name that member's own unit declares too only in a qualified component:
// one whose preceding components spell the pair's unit.
func (r symbolRename) newOwnerName(member glyph.Glyph, i int, foreign bool, results map[string]quarry.ResolveResult) (string, bool) {
	if r.from.Lang != member.Lang {
		return "", false
	}
	if !foreign {
		declared := append(slices.Clone(r.from.Owner), r.from.Name)
		return r.to.Name, r.from.Unit == member.Unit && slices.Equal(declared, member.Owner[:i+1])
	}
	qualified := strings.HasSuffix("."+strings.Join(member.Owner[:i], "."), "."+r.from.Unit)
	if !qualified && !r.namesTypeFor(member, results) {
		return "", false
	}
	arguments := typeParameters(member.Owner[i])
	return bareName(r.to.Name) + arguments, bareName(r.from.Name)+arguments == member.Owner[i]
}

// ownerVerdict is the judgement of the owner chain a Rename pair's new side writes.
type ownerVerdict struct {
	// wanted is the old side's owner chain once the card's own renames are made.
	wanted   []string
	accepted bool
	// unpaired reports a changed component that no pair gives its written name.
	unpaired bool
	// misplaced reports a changed component that only a pair of a later card gives its written name.
	misplaced bool
}

// judgeOwners judges written, the owner chain a new side of the card numbered card writes for member.
// Components from foreignFrom on may name a type another unit declares.
func judgeOwners(renames []symbolRename, card int, written []string, member glyph.Glyph, foreignFrom int, results map[string]quarry.ResolveResult) ownerVerdict {
	retyped := retypedNames(renames, card, member, results)
	verdict := ownerVerdict{wanted: slices.Clone(member.Owner), accepted: len(written) == len(member.Owner)}
	for i, old := range member.Owner {
		foreign := i >= foreignFrom
		respell := func(name string) string {
			if !foreign {
				return name
			}
			return replaceTypeArguments(name, retyped)
		}
		verdict.wanted[i] = respell(old)
		paired, renamed, kept := false, false, true
		for _, r := range renames {
			name, ok := r.newOwnerName(member, i, foreign, results)
			if !ok {
				continue
			}
			if r.card == card {
				verdict.wanted[i], kept = respell(name), false
			}
			if i < len(written) && (written[i] == name || written[i] == respell(name)) {
				paired = true
				renamed = renamed || r.card <= card
			}
		}
		if i >= len(written) || renamed {
			continue
		}
		asOld := written[i] == old || written[i] == respell(old)
		if asOld && kept {
			continue
		}
		verdict.accepted = false
		if !asOld {
			verdict.unpaired = verdict.unpaired || !paired
			verdict.misplaced = verdict.misplaced || paired
		}
	}
	return verdict
}

// renamedOwner returns the owner chain of newHandle, the new side of a Rename pair on card.
// The pair's old side oldRef declares sym.
// A component of the chain may differ from sym's own only in two cases.
// A pair of renames on the same card or an earlier one gives it that name.
// Or it is a type argument naming a type the same card renames.
// Any other changed owner or unit is a rename-not-a-rename finding.
// An owner left as it was while the same card renames it is one too.
func renamedOwner(renames []symbolRename, card planparser.Card, oldRef, newHandle string, sym quarry.Symbol, results map[string]quarry.ResolveResult) ([]string, Finding, bool) {
	body, _ := planparser.HandleBody(newHandle)
	written, err := planparser.ParseRefIn(sym.Glyph.Lang, body)
	if err != nil || written.IsSelf() {
		return nil, notARename(card.ID(), fmt.Sprintf("Rename pair's new side %q is no %s member glyph; write it as its old side %q is written, with the new name",
			newHandle, codeOf(sym.Glyph.Lang).displayName, oldRef)), false
	}

	foreignFrom := len(sym.Glyph.Owner)
	if from := codeOf(sym.Glyph.Lang).foreignOwnersFrom; from != nil {
		foreignFrom = from(sym)
	}
	verdict := judgeOwners(renames, card.Number, written.Owner, sym.Glyph, foreignFrom, results)

	oldUnit := sym.Glyph.Unit
	if g, err := planparser.ParseRefIn(sym.Glyph.Lang, oldRef); err == nil && g.Unit == written.Unit {
		oldUnit = g.Unit
	}
	if verdict.accepted && written.Unit == oldUnit {
		return written.Owner, Finding{}, true
	}

	way := written
	way.Unit, way.Owner = sym.Glyph.Unit, verdict.wanted
	advice := fmt.Sprintf("write it as %q", planparser.NewHandle(way.String()))
	if way.String() == sym.Glyph.String() {
		advice = "give the new side a new name in the old side's unit and owner"
	}
	switch {
	case verdict.unpaired:
		advice += ", add a pair that renames the owner"
	case verdict.misplaced:
		advice += ", or put the pair that renames the owner on this card or an earlier one"
	}
	return nil, notARename(card.ID(), fmt.Sprintf("Rename pair's new side %q does not stand in the unit and owner its old side %q has once this card's renames are made; "+
		"%s, or, to move the symbol, delete the old symbol and create the new one", newHandle, oldRef, advice)), false
}

// renamedParams returns the parameter list of a Rename pair's new side newHandle, whose old side is old:
// the one the handle writes, or old's with each type that retyped holds under its new name.
// It returns nil when old has no parameter list.
func renamedParams(newHandle string, old glyph.Glyph, retyped map[string]string) []string {
	if old.Params == nil {
		return nil
	}
	body, _ := planparser.HandleBody(newHandle)
	if g, err := planparser.ParseRefIn(old.Lang, body); err == nil && g.Params != nil {
		return g.Params
	}
	return replaceInEach(old.Params, retyped, replaceIdentifiers)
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
