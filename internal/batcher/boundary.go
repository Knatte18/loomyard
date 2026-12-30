// boundary.go derives the batch boundaries three rules impose on a grouping batchifier:
// a later card renaming or deleting an earlier card's target; a later card using a member an earlier card re-signs;
// two cards of which one renames a member and the other a name that the member's glyph spells.

package batcher

import (
	"slices"
	"strings"
	"unicode"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/glyph"
)

// conflictsWithEarlier reports whether later may not share a batch with an earlier card.
// targets, resigned and renamed are the refs that card writes, its re-sign targets and the old sides of its Rename pairs.
func conflictsWithEarlier(plan *planparser.Plan, later planparser.Card, targets, resigned, renamed []string) bool {
	for _, cover := range planparser.CardCovers(later) {
		if coversAny(plan, cover, targets) {
			return true
		}
	}
	return renamesSpelledName(plan, renamed, renamedRefs(later)) || namesAny(later, resigned)
}

// renamedRefs returns the old side of each Rename pair of card.
func renamedRefs(card planparser.Card) []string {
	var refs []string
	for _, group := range card.TargetGroups {
		if group.Type != planparser.CardTypeRename {
			continue
		}
		for _, pair := range group.Pairs {
			refs = append(refs, pair.Old)
		}
	}
	return refs
}

// renamesSpelledName reports whether the glyph of a member of one list spells the name of a member of the other.
// Units are not compared, since a type that a glyph names may be declared in another unit.
func renamesSpelledName(plan *planparser.Plan, first, second []string) bool {
	for _, a := range first {
		memberA, aIsMember := parseMemberRef(plan, a)
		for _, b := range second {
			memberB, bIsMember := parseMemberRef(plan, b)
			if aIsMember && bIsMember && (spellsName(memberA, memberB) || spellsName(memberB, memberA)) {
				return true
			}
		}
	}
	return false
}

// spellsName reports whether member's owner chain or parameter list holds named's bare name as a whole identifier.
func spellsName(member, named glyph.Glyph) bool {
	name, _, _ := strings.Cut(named.Name, "<")
	return named.Lang == member.Lang && slices.ContainsFunc(slices.Concat(member.Owner, member.Params), func(part string) bool {
		return slices.Contains(strings.FieldsFunc(part, func(r rune) bool {
			return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r)
		}), name)
	})
}

// resignTargets returns the re-sign targets in card's Edit groups whose glyph the re-sign changes.
// Each target is kept as the card spells it.
func resignTargets(plan *planparser.Plan, card planparser.Card) []string {
	var targets []string
	for _, group := range card.TargetGroups {
		if group.Type != planparser.CardTypeEdit {
			continue
		}
		for _, resign := range group.Resigns {
			if plan.ResignsMember(resign.Target) {
				targets = append(targets, resign.Target)
			}
		}
	}
	return targets
}

// namesAny reports whether card lists one of targets, spelled exactly, among its Targets or Uses.
func namesAny(card planparser.Card, targets []string) bool {
	for _, target := range targets {
		if slices.Contains(card.Targets, target) || slices.Contains(card.Uses, target) {
			return true
		}
	}
	return false
}

// coversAny reports whether cover covers at least one of targets.
func coversAny(plan *planparser.Plan, cover string, targets []string) bool {
	for _, target := range targets {
		if planparser.RefCovers(plan, cover, target) {
			return true
		}
	}
	return false
}

// cardTargets returns the refs card writes:
// its Create, Edit, Extends and Delete refs and the New side of each Rename pair.
func cardTargets(card planparser.Card) []string {
	var targets []string
	for _, group := range card.TargetGroups {
		switch group.Type {
		case planparser.CardTypeCreate, planparser.CardTypeEdit, planparser.CardTypeExtends, planparser.CardTypeDelete:
			targets = append(targets, group.Refs...)
		case planparser.CardTypeRename:
			for _, pair := range group.Pairs {
				targets = append(targets, pair.New)
			}
		}
	}
	return targets
}
