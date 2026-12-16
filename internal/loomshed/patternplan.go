// patternplan.go holds the plan gate's PATTERN checks.
// They compare the plan's fenced entry lines and declared PATTERN changes with PATTERN.md.
// The overview is read from the worktree and from the base.

package loomshed

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/patternlint"
	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// patternHeadroomCheck names the finding reported when the overview grows past the headroom line.
// The overview is projected from the plan's fenced entry lines.
const patternHeadroomCheck = "pattern-headroom"

// patternCardHeadroomCheck names the finding for a card whose step alone grows the overview past the headroom line.
const patternCardHeadroomCheck = "pattern-card-headroom"

// patternHeadroomWayForward is the fix both headroom findings name.
const patternHeadroomWayForward = "shorten the prescribed lines or move detail into the entries' background files, and when that is not enough ask the parent to record a `changes` decision that shortens other entries with `lym loom decision add --pattern-entry ... --pattern-action changes --pattern-text ...` and prescribe those lines on a card; once the plan is approved, the parent passes `--amends-plan` as well; once the task's scope is closed no decision enters the record, so only the shortening is left"

// patternRemovesPrescribedCheck names the finding reported when a card fences a line for an entry the plan removes.
const patternRemovesPrescribedCheck = "pattern-removes-prescribed"

// patternLineUnprescribedCheck names the finding for an added or changed entry that no card fences a line for.
const patternLineUnprescribedCheck = "pattern-line-unprescribed"

// patternPlanFindings returns the PATTERN checks' findings, in this order.
// First one pattern-removes-prescribed per removed entry that a card in cards fences a line for.
// Then a pattern-headroom when the overview projected from every card of plan grows past the headroom line.
// Then one pattern-card-headroom per card in cards whose own step grows the projected overview past the line.
// Last, only with pc.DecisionRecordPath set, one pattern-line-unprescribed per added or changed entry.
// No card may fence a line for the entry, and its bullet must be the same at the base and in the worktree overview.
// An entry only the worktree's local form holds is never one, since no commit carries its line.
// The worktree overview is read at pc.AnchorPath, and at worktreeRoot when the anchor holds none.
// It reads nothing more and returns nil when pc.PatternBase is nil or neither holds a PATTERN.md;
// a read error of either overview is returned.
func patternPlanFindings(plan *planparser.Plan, cards []planparser.Card, worktreeRoot string, pc PlanContext) ([]planindex.Finding, error) {
	if pc.PatternBase == nil {
		return nil, nil
	}
	overview, err := pattern.ReadOverview(pc.AnchorPath, worktreeRoot)
	if err != nil || overview == nil {
		return nil, err
	}
	base, err := pc.PatternBase()
	if err != nil {
		return nil, fmt.Errorf("read PATTERN.md at the base: %w", err)
	}

	var removed []string
	for _, change := range plan.PatternChanges {
		if change.ID != "" && change.Action == "removes" {
			removed = append(removed, change.ID)
		}
	}

	var findings []planindex.Finding
	for _, change := range plan.PatternChanges {
		if change.ID == "" || change.Action != "removes" {
			continue
		}
		for _, card := range cards {
			if !fencesEntry(card, change.ID) {
				continue
			}
			findings = append(findings, planindex.Finding{
				Check:    patternRemovesPrescribedCheck,
				Card:     card.ID(),
				Detail:   fmt.Sprintf("card %d fences a line for %s, which the plan's PATTERN changes removes; way forward: drop the fenced line from the card, since the plan both drops and rewrites the entry", card.Number, planBullet(change)),
				Severity: planindex.SeverityBlocking,
			})
			break
		}
	}

	var prescribed []string
	for _, card := range plan.Cards {
		for _, entry := range planparser.CardPatternEntries(card) {
			prescribed = append(prescribed, entry.Line)
		}
	}
	if finding, over := pattern.Headroom(base.Overview, pattern.ProjectOverview(overview, prescribed, removed), base.MergedBytes); over {
		findings = append(findings, planindex.Finding{
			Check:    patternHeadroomCheck,
			Detail:   finding.Message + "; way forward: " + patternHeadroomWayForward,
			Severity: planindex.SeverityBlocking,
		})
	}
	findings = append(findings, cardHeadroomFindings(base, overview, cards, removed)...)

	if pc.DecisionRecordPath == "" {
		return findings, nil
	}
	local, err := pattern.ReadLocalOverview(pc.AnchorPath, worktreeRoot)
	if err != nil {
		return nil, err
	}
	for _, change := range plan.PatternChanges {
		if change.ID == "" || (change.Action != "adds" && change.Action != "changes") {
			continue
		}
		if anyCardFencesEntry(plan.Cards, change.ID) {
			continue
		}
		baseBullet, inBase := pattern.EntryBullet(base.Overview, change.ID)
		worktreeBullet, inWorktree := pattern.EntryBullet(overview, change.ID)
		if inBase != inWorktree || baseBullet != worktreeBullet {
			continue
		}
		if _, inLocal := pattern.EntryBullet(local, change.ID); inLocal && !inWorktree {
			continue
		}
		findings = append(findings, planindex.Finding{
			Check:    patternLineUnprescribedCheck,
			Detail:   fmt.Sprintf("the plan declares %s and no card fences its overview line; way forward: prescribe the entry's whole overview line in a fenced block on a pending card that edits PATTERN.md, or, when that card is done, on a card inserted with `lym loom insert-card` after the last begun batch", planBullet(change)),
			Severity: planindex.SeverityBlocking,
		})
	}
	return findings, nil
}

// cardHeadroomFindings returns a finding for each card whose own step grows the overview past the headroom line.
// The bound is the one each card's gate applies in its pattern lint, the growth since base.
// A card that does not grow the overview is never flagged for what an earlier card added.
// The projection starts at overview and takes cards in order.
// A card's step applies its fenced entry lines, then drops the removed entries it is the first card to name.
// A removed entry no card names is dropped before the first card,
// so the check never flags a step its card gate would pass.
func cardHeadroomFindings(base patternlint.Base, overview []byte, cards []planparser.Card, removed []string) []planindex.Finding {
	removedByCard := make(map[int][]string)
	var removedUpfront []string
	for _, id := range removed {
		index := slices.IndexFunc(cards, func(card planparser.Card) bool { return planparser.CardNamesPatternEntry(card, id) })
		if index < 0 {
			removedUpfront = append(removedUpfront, id)
			continue
		}
		removedByCard[index] = append(removedByCard[index], id)
	}

	var findings []planindex.Finding
	running := pattern.ProjectOverview(overview, nil, removedUpfront)
	for index, card := range cards {
		var prescribed []string
		for _, entry := range planparser.CardPatternEntries(card) {
			prescribed = append(prescribed, entry.Line)
		}
		next := pattern.ProjectOverview(running, prescribed, removedByCard[index])
		if finding, over := pattern.Headroom(base.Overview, next, base.MergedBytes); over && len(next) > len(running) {
			findings = append(findings, planindex.Finding{
				Check:    patternCardHeadroomCheck,
				Card:     card.ID(),
				Detail:   fmt.Sprintf("card %d: %s, so its card gate's pattern lint fails; way forward: %s", card.Number, finding.Message, patternHeadroomWayForward),
				Severity: planindex.SeverityBlocking,
			})
		}
		running = next
	}
	return findings
}

// PatternBaseReader returns the PlanContext.PatternBase reader for worktreeRoot's repository.
// On each call it reads the base at the revision mergeBase answers, or at HEAD when mergeBase is nil;
// a nil mergeBase is the standalone run with no parent recorded.
// The overview is read at anchorPath, and at worktreeRoot when the anchor holds none.
// A mergeBase error is returned wrapped, and an empty answer is the error of reading no revision.
// Nothing is read until the reader is called.
func PatternBaseReader(worktreeRoot, anchorPath string, mergeBase func() (string, error)) func() (patternlint.Base, error) {
	return func() (patternlint.Base, error) {
		revision := "HEAD"
		if mergeBase != nil {
			var err error
			revision, err = mergeBase()
			if err != nil {
				return patternlint.Base{}, fmt.Errorf("loomshed: read the merge base for the PATTERN.md base: %w", err)
			}
		}
		return patternlint.BaseAt(worktreeRoot, anchorPath, revision)
	}
}

// fencesEntry reports whether card fences a line for the entry id.
func fencesEntry(card planparser.Card, id string) bool {
	for _, entry := range planparser.CardPatternEntries(card) {
		if entry.ID == id {
			return true
		}
	}
	return false
}

// anyCardFencesEntry reports whether any of cards fences a line for the entry id.
func anyCardFencesEntry(cards []planparser.Card, id string) bool {
	for _, card := range cards {
		if fencesEntry(card, id) {
			return true
		}
	}
	return false
}
