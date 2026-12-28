// boundary.go derives the batch boundaries two rules impose on a grouping batchifier:
// a later card renaming or deleting an earlier card's target; a later card using a member an earlier card re-signs.

package batcher

import (
	"slices"

	"github.com/Knatte18/loomyard/internal/planparser"
)

// conflictsWithEarlier reports whether later covers one of an earlier card's targets or names a member it re-signs.
// targets and resigned are the refs the earlier card writes and its re-sign targets.
func conflictsWithEarlier(plan *planparser.Plan, later planparser.Card, targets, resigned []string) bool {
	for _, cover := range planparser.CardCovers(later) {
		if coversAny(plan, cover, targets) {
			return true
		}
	}
	return namesAny(later, resigned)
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
