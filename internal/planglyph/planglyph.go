// planglyph.go validates a plan's format and resolves its glyph refs against the worktree,
// for the whole plan or for the cards still pending.

package planglyph

import (
	"fmt"
	"slices"
	"sort"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/glyph"
	"github.com/Knatte18/quarry/quarry"
)

// validateFormat returns the format, resolve-backed and plan-gate findings on the whole plan
// against the tree at worktreeRoot.
// loader loads the types for the caller-uncovered check.
// It is the form for a plan before execution starts; once execution is under way, use ValidateDispatch.
// When quarry cannot answer, the error wraps ErrQuarryUnavailable and comes with the findings already collected.
// That error is an infrastructure failure, not a plan finding:
// the plan could not be checked against the code, which does not make it wrong.
func validateFormat(plan *planparser.Plan, worktreeRoot string, loader typesLoader) ([]Finding, error) {
	findings := convertAll(planparser.ValidateFormat(plan, worktreeRoot))
	resolveFindings, err := resolvePass(plan, worktreeRoot, nil, nil)
	findings = append(findings, resolveFindings...)
	if err != nil {
		return findings, err
	}
	gateFindings, err := planGatePass(plan, worktreeRoot, loader)
	return append(findings, gateFindings...), err
}

// validateFormatAfter returns the format, resolve-backed and plan-gate findings on a plan
// some of whose cards have already run, against the tree at worktreeRoot.
// done names the cards of the batches the plan's run record holds done; with none, the whole plan is checked.
// Otherwise the resolve-backed and plan-gate checks cover only the cards not in done,
// findings on a done card are dropped,
// and delete-before-reference is reported only in its typed form.
// A done card must not be resolved again: its work is in the tree,
// so it would read as create-already-exists, glyph-not-found, path-missing or caller-uncovered,
// defects no fixer can repair.
// loader loads the types for the caller-uncovered check.
// When quarry cannot answer, the error wraps ErrQuarryUnavailable and comes with the findings already collected.
func validateFormatAfter(plan *planparser.Plan, worktreeRoot string, done []planparser.Card, loader typesLoader) ([]Finding, error) {
	if len(done) == 0 {
		return validateFormat(plan, worktreeRoot, loader)
	}
	findings, err := dispatchFindings(plan, worktreeRoot, done, nil)
	if err != nil {
		return findings, err
	}
	gateFindings, err := planGatePass(PendingPlan(plan, done), worktreeRoot, loader)
	return append(findings, gateFindings...), err
}

// validate returns the pure and resolve-backed findings on plan against the tree at worktreeRoot,
// including those of the plan-unapproved approval gate.
// loader loads the types for the caller-uncovered check.
func validate(plan *planparser.Plan, worktreeRoot string, loader typesLoader) ([]Finding, error) {
	findings := convertAll(planparser.Validate(plan, worktreeRoot))
	resolveFindings, err := resolvePass(plan, worktreeRoot, nil, nil)
	findings = append(findings, resolveFindings...)
	if err != nil {
		return findings, err
	}
	gateFindings, err := planGatePass(plan, worktreeRoot, loader)
	return append(findings, gateFindings...), err
}

// ValidateDispatch returns the format and resolve-backed findings on a plan under execution,
// against the tree at worktreeRoot, scoped to the cards whose work has not landed yet.
//
// completed names every card already built; with none, the whole plan is checked.
// A built card left out of it reads as a blocking defect:
// its Delete target or Rename old side as glyph-not-found, or its Create target as create-already-exists.
// Findings on a completed card are dropped, but plan-level checks still judge the whole plan.
//
// forthcoming names the subset of completed whose work may not have landed,
// such as a begun card whose session committed nothing.
// Its Create targets and Rename New sides still count as forthcoming:
// a pending card's Uses or target of one is excluded from the status check,
// because the destination may legitimately not exist on disk yet.
// Its Delete and Edit targets add nothing.
//
// No types are loaded: caller-uncovered and the other plan-gate findings are left out,
// and for delete-before-reference a method call in a later card's Edit code is only informational.
//
// Once completed is non-empty, a Delete target of a pending card that is already gone
// is reported as the informational delete-target-gone finding, naming the target and the card,
// instead of the blocking path-missing or glyph-not-found one: the wanted end state is already the tree's state.
// The same target under the card's own Edit, Uses or Rename old side keeps its blocking finding.
// The downgrade does not check why the target is gone:
// it lets through a target removed by a card that edited the wrong file, or one only a mid-run plan edit added.
// The plan gate saw every target exist before the run started,
// so only a target the run removed or a mid-run edit added reaches it.
//
// When quarry cannot answer, the error wraps ErrQuarryUnavailable and comes with the findings already collected.
func ValidateDispatch(plan *planparser.Plan, worktreeRoot string, completed, forthcoming []planparser.Card) ([]Finding, error) {
	findings, err := dispatchFindings(plan, worktreeRoot, completed, forthcoming)
	if err != nil {
		return findings, err
	}
	pending := pendingCardsByID(plan, cardIDSet(completed)).Cards
	deleteOrder, err := LaterDeleteReferences(plan, pending, worktreeRoot)
	return append(findings, deleteOrder...), err
}

// dispatchFindings returns the mid-execution findings on plan, without those of the delete-before-reference check.
// completed names the cards already built, and forthcoming those among them whose work may not have landed.
func dispatchFindings(plan *planparser.Plan, worktreeRoot string, completed, forthcoming []planparser.Card) ([]Finding, error) {
	done := cardIDSet(completed)

	var findings []Finding
	for _, f := range convertAll(planparser.ValidateFormat(plan, worktreeRoot)) {
		if f.Card != "" && done[f.Card] {
			continue
		}
		findings = append(findings, f)
	}

	resolveFindings, err := resolvePass(plan, worktreeRoot, done, cardIDSet(forthcoming))
	findings = append(findings, resolveFindings...)
	if len(done) > 0 {
		findings = downgradeGoneDeleteTargets(pendingCardsByID(plan, done), findings)
	}
	return findings, err
}

// downgradeGoneDeleteTargets replaces, in findings, every blocking path-missing or glyph-not-found finding whose ref is a Delete target of its pending card, and not that card's Edit, Move, Prosa, Uses or Rename old side too, with one informational delete-target-gone finding per card and ref, at the position of the first replaced finding.
func downgradeGoneDeleteTargets(pending *planparser.Plan, findings []Finding) []Finding {
	// cardRef identifies one ref as one card carries it.
	type cardRef struct{ card, ref string }
	deleteOnly := make(map[cardRef]bool)
	for _, c := range pending.Cards {
		otherwise := make(map[string]bool)
		for _, u := range c.Uses {
			otherwise[u] = true
		}
		for _, g := range c.TargetGroups {
			switch g.Type {
			case planparser.CardTypeDelete:
			case planparser.CardTypeRename:
				for _, p := range g.Pairs {
					otherwise[p.Old] = true
				}
			default:
				for _, ref := range g.Refs {
					otherwise[ref] = true
				}
			}
		}
		for _, g := range c.TargetGroups {
			if g.Type != planparser.CardTypeDelete {
				continue
			}
			for _, ref := range g.Refs {
				if !otherwise[ref] {
					deleteOnly[cardRef{c.ID(), ref}] = true
				}
			}
		}
	}

	reported := make(map[cardRef]bool)
	kept := make([]Finding, 0, len(findings))
	for _, f := range findings {
		key := cardRef{f.Card, f.Ref}
		if (f.Check != "path-missing" && f.Check != "glyph-not-found") || f.Ref == "" || !deleteOnly[key] {
			kept = append(kept, f)
			continue
		}
		if reported[key] {
			continue
		}
		reported[key] = true
		kept = append(kept, Finding{
			Check:    "delete-target-gone",
			Card:     f.Card,
			Detail:   fmt.Sprintf("Delete target %q of card %s is already deleted", f.Ref, f.Card),
			Severity: SeverityInformational,
			Ref:      f.Ref,
		})
	}
	return kept
}

// cardIDSet indexes cards by their own ID.
func cardIDSet(cards []planparser.Card) map[string]bool {
	set := make(map[string]bool, len(cards))
	for _, c := range cards {
		set[c.ID()] = true
	}
	return set
}

// PendingPlan returns the view of plan carrying only the cards whose work has not landed yet:
// a shallow copy with the completed cards dropped from Cards, or plan itself when none are completed.
// Every other field — Dir, Format, Language, Approved, the overview's own sections — is shared unchanged,
// since none of them is per-card.
//
// A check of the remaining plan's references against the symbols a batch deleted must use this view:
// a Delete card that ran still references the symbol it deleted,
// so on the whole plan its own success reads as plan-references-deleted-symbol.
func PendingPlan(plan *planparser.Plan, completed []planparser.Card) *planparser.Plan {
	return pendingCardsByID(plan, cardIDSet(completed))
}

// pendingCardsByID returns the view of plan carrying only the cards whose ID is not in done,
// or plan itself when done is empty.
func pendingCardsByID(plan *planparser.Plan, done map[string]bool) *planparser.Plan {
	if len(done) == 0 {
		return plan
	}
	scoped := *plan
	kept := make([]planparser.Card, 0, len(plan.Cards))
	for _, c := range plan.Cards {
		if done[c.ID()] {
			continue
		}
		kept = append(kept, c)
	}
	scoped.Cards = kept
	return &scoped
}

// cardsByID returns the view of plan carrying only the cards whose ID is in ids.
func cardsByID(plan *planparser.Plan, ids map[string]bool) *planparser.Plan {
	scoped := *plan
	kept := make([]planparser.Card, 0, len(ids))
	for _, c := range plan.Cards {
		if ids[c.ID()] {
			kept = append(kept, c)
		}
	}
	scoped.Cards = kept
	return &scoped
}

// convertAll converts every planparser.ValidationError in errs into a Finding, preserving order.
func convertAll(errs []planparser.ValidationError) []Finding {
	findings := make([]Finding, 0, len(errs))
	for _, e := range errs {
		findings = append(findings, fromValidationError(e))
	}
	return findings
}

// resolvePass returns the resolve-backed findings on plan against the tree at worktreeRoot.
// For a plan whose language is none, it returns nil findings and a nil error and opens no repository.
// For a Go plan with no card done, the findings include the language-mismatch ones.
//
// It rewrites every draft plan: handle to its canonical spelling before judging it.
// The rewrite covers the whole plan directory:
// a handle bound in a pending card is spelled the same in every card file, including the completed ones.
// A plan parsed through a planparser.Overlay is rewritten and re-read in memory,
// and no byte of the plan directory changes.
//
// done holds the IDs of the cards already built, and is empty for a check of the whole plan.
// Only the other cards are judged, so a card whose work landed is never resolved against a tree it changed.
//
// forthcoming holds the IDs within done whose work may not have landed.
// Those cards are not judged either,
// but a pending ref to one of their Create targets or Rename New sides is not reported as missing,
// also when the rewrite respelled its handle.
//
// A glyph target can spell the member a Create handle names.
// Such a target passes for every card at or after the earliest card creating that member,
// and a forthcoming card creates before every pending card.
// The finding for a member missing from a unit that exists lists the members beside it.
// A missing member whose name stands in a file that could not be read whole is not refused.
// Such a file refuses a Create of the name instead.
//
// A ref plan.Ahead creates is kept out of the status check like a Create target.
// A dependency the plan is written ahead of creates it.
//
// An error means no verdict was reached, which is never a clean answer.
// It wraps ErrQuarryUnavailable when quarry could not answer.
// A failure to rewrite or re-read the plan does not wrap it and names the plan directory,
// because calling that a quarry outage sends an operator at the wrong subsystem.
func resolvePass(plan *planparser.Plan, worktreeRoot string, done, forthcoming map[string]bool) ([]Finding, error) {
	if !plan.GlyphLanguage() {
		return nil, nil
	}

	planDir := plan.Dir
	pending := pendingCardsByID(plan, done)

	repo, err := openRepo(worktreeRoot)
	if err != nil {
		return nil, err
	}

	resigns, resignFindings := nameResigns(pending)
	targets := append(collectGlyphTargets(pending), mintedResignIDs(resigns)...)
	slices.Sort(targets)
	targets = slices.Compact(targets)
	results, err := resolveTargets(repo, targets)
	if err != nil {
		return nil, err
	}

	// The types a pair's own unit declares are asked for apart, so that no status finding judges them.
	built := cardsByID(plan, done).Cards
	handleAnswers := results
	if own := ownUnitTypeTargets(planRenames(pending, pending.Cards, built, resultByTarget(results))); len(own) > 0 {
		ownResults, err := resolveTargets(repo, own)
		if err != nil {
			return nil, err
		}
		handleAnswers = slices.Concat(results, ownResults)
	}

	handleFindings, rewrote, err := CanonicalizeHandles(pending, worktreeRoot, handleAnswers, built...)
	if err != nil {
		// Do NOT wrap this in ErrQuarryUnavailable: it is a failure to parse or write the plan,
		// such as a read-only _lym/plan or a card file deleted mid-run,
		// and reporting it as a quarry outage sends the operator to the wrong subsystem.
		return handleFindings, fmt.Errorf("canonicalize handles in plan %s: %w", planDir, err)
	}

	// A failed reload must not fall back to the stale in-memory plan:
	// the passes below would judge bytes that are no longer on disk and could report them clean,
	// so the plan would look validated when it was not.
	// It is an infrastructure failure, not a plan finding: the gate could not read the plan, and found no defect in it.
	current := pending
	forthcomingSource := plan
	if rewrote {
		reloaded, rerr := plan.Reparse()
		if rerr != nil {
			// Not wrapped in ErrQuarryUnavailable either:
			// it is the PLAN that could not be read back, not quarry that could not answer.
			return handleFindings, fmt.Errorf("re-parse plan %s after handle canonicalization: %w", planDir, rerr)
		}
		current = pendingCardsByID(reloaded, done)
		forthcomingSource = reloaded
	}
	forthcomingCards := cardsByID(forthcomingSource, forthcoming)

	findings := append([]Finding{}, handleFindings...)
	findings = append(findings, resignFindings...)
	findings = append(findings, resignCollisionFindings(current, resigns, resultByTarget(results))...)

	// A Rename pair's New side, like a Create target, names something that exists only after its card runs,
	// so neither must be reported as glyph-not-found.
	// A symbol rename's New side is a plan: handle and never reaches the resolve set,
	// but a file rename's New side is a self glyph of the destination file,
	// which resolves not_found against the pre-rename tree.
	createTargets := createTargetSet(current)
	renameNewTargets := renameNewTargetSet(current)
	for t := range createTargetSet(forthcomingCards) {
		createTargets[t] = true
	}
	for t := range renameNewTargetSet(forthcomingCards) {
		renameNewTargets[t] = true
	}
	var nonCreateResults []quarry.ResolveResult
	for _, r := range results {
		if createTargets[r.Target] || renameNewTargets[r.Target] {
			continue
		}
		// Under a part scope a self glyph of a file another part creates is forthcoming exactly as a Create target is.
		if entryPath, ok := planparser.PathEntryPath(r.Target); ok && plan.Part != nil && slices.Contains(plan.Part.Paths, entryPath) {
			continue
		}
		// What a dependency's plan creates is forthcoming for a plan written ahead of that dependency.
		if plan.Ahead.Creates(r.Target) {
			continue
		}
		nonCreateResults = append(nonCreateResults, r)
	}

	// The Create inversion needs one answer per Create target, INCLUDING the handle-shaped ones,
	// keyed by the ref each card spells.
	// A handle's expected glyph is known only after canonicalization, so it cannot be resolved with the other targets.
	createIndex := resultByTarget(results)
	handleResults, err := createHandleResults(repo, current)
	if err != nil {
		return findings, err
	}
	for handle, r := range handleResults {
		createIndex[handle] = r
	}

	created := createdHandleGlyphs(current, forthcomingCards)
	finder := newIncompleteFinder(repo, worktreeRoot, current)
	missing, err := missingMembers(repo, plan, nonCreateResults, created, finder)
	if err != nil {
		return findings, err
	}
	findings = append(findings, statusFindings(current, worktreeRoot, nonCreateResults, created, missing)...)
	findings = append(findings, createFindings(current, worktreeRoot, createIndex)...)
	unverified, err := unverifiedCreateFindings(current, createIndex, finder)
	if err != nil {
		return findings, err
	}
	findings = append(findings, unverified...)
	unverified, err = unverifiedResignFindings(resigns, resultByTarget(results), finder)
	if err != nil {
		return findings, err
	}
	findings = append(findings, unverified...)
	withoutGlyph, err := createOwnerFindings(repo, current, forthcomingCards, createIndex, finder)
	if err != nil {
		return findings, err
	}
	findings = append(findings, withoutGlyph...)
	if len(done) == 0 {
		findings = append(findings, languageMismatchFindings(current, results)...)
	}

	return findings, nil
}

// missingMembers maps each not_found target in results to the incomplete files that hold its name, which finder finds.
// A target whose unit exists also gets the members declared beside it, and those whose former spelling it is.
// A target that created names a card creating is left out, since its finding tells neither.
// A plan that resolves cleanly costs no query.
func missingMembers(repo *quarry.Repo, plan *planparser.Plan, results []quarry.ResolveResult, created map[string]int, finder *incompleteFinder) (map[string]missingMember, error) {
	members := make(map[string]missingMember)
	for _, r := range results {
		if r.Status != quarry.StatusNotFound {
			continue
		}
		if _, isCreated := createdBy(created, r); isCreated {
			continue
		}
		readings, err := planparser.RefReadings(plan, r.Target)
		if err != nil {
			return nil, fmt.Errorf("planglyph: parse missing target %q: %w", r.Target, err)
		}
		var names, respelled []string
		// A unit that was not found has nothing to list, and listing its path fails.
		if r.Unit == quarry.StatusFound {
			// The unit is found when any reading's alphabet has it, so each reading is listed.
			for _, g := range readings {
				siblings, err := siblingMembers(repo, finder.tree, g)
				if err != nil {
					return nil, err
				}
				names = append(names, siblings...)
				current, err := respelledMembers(finder.tree, g)
				if err != nil {
					return nil, err
				}
				respelled = append(respelled, current...)
			}
			slices.Sort(names)
			names = slices.Compact(names)
		}
		files, err := finder.filesNaming(r)
		if err != nil {
			return nil, err
		}
		members[r.Target] = missingMember{siblings: names, respelled: respelled, unread: files}
	}
	return members, nil
}

// respelledMembers returns the ids of the members in tree whose former spelling the missing member g is, sorted.
func respelledMembers(tree *treeListing, g glyph.Glyph) ([]string, error) {
	formerSpellings := codeOf(g.Lang).formerSpellings
	if formerSpellings == nil || g.IsSelf() {
		return nil, nil
	}
	answer, err := tree.glyphs()
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, s := range answer.Symbols {
		if s.Glyph.Lang == g.Lang && slices.Contains(formerSpellings(s.Glyph), g.String()) {
			ids = append(ids, s.ID)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

// renameNewTargetSet returns the set of every Rename pair's New-side ref across plan,
// matching the spelling the card carries.
// Never existence-check these: the destination only exists once the rename lands,
// so a not_found answer against the pre-rename tree is the plan working as designed, not a defect.
func renameNewTargetSet(plan *planparser.Plan) map[string]bool {
	set := make(map[string]bool)
	for _, c := range plan.Cards {
		for _, p := range c.Pairs {
			set[p.New] = true
		}
	}
	return set
}

// collectGlyphTargets returns every distinct glyph-shaped ref plan's cards reference
// across their Targets, Uses, and both Pairs endpoints, sorted for determinism.
// A plan: handle is loomyard's own grammar, never glyph grammar, so it is not among them.
// Neither is a bare path or a bare symbol.
func collectGlyphTargets(plan *planparser.Plan) []string {
	seen := make(map[string]bool)
	add := func(raw string) {
		// The handle check must come first: a handle's own unit half can otherwise parse as a (wrong) glyph unit.
		if planparser.IsHandleRef(raw) {
			return
		}
		// Never replace this parse with a local "#"-detecting regex: the parse alone chooses the glyph alphabet.
		if _, err := planparser.ParseRef(plan, raw); err != nil {
			return
		}
		seen[raw] = true
	}
	for _, c := range plan.Cards {
		for _, t := range c.Targets {
			add(t)
		}
		for _, u := range c.Uses {
			add(u)
		}
		for _, p := range c.Pairs {
			add(p.Old)
			add(p.New)
		}
	}

	targets := make([]string, 0, len(seen))
	for t := range seen {
		targets = append(targets, t)
	}
	sort.Strings(targets)
	return targets
}
