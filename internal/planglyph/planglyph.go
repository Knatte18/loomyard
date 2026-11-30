// planglyph.go declares the plan gates' bodies: validateFormat, validateFormatAfter, validateRework and validate.
// It also declares ValidateDispatch and resolvePass, the resolve-backed half the gates share.

package planglyph

import (
	"fmt"
	"slices"
	"sort"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/quarry"
)

// validateFormat runs planparser.ValidateFormat's pure checks against plan and converts every finding.
// It appends the resolve-backed findings resolvePass collects on top.
// After resolvePass it appends planGatePass's findings, skipping that pass when resolvePass failed;
// the caller-uncovered type load runs through loader.
//
// Its second return is a non-nil ErrQuarryUnavailable-wrapped error.
// That error comes back exactly when resolvePass could not get a clean answer from quarry.
// The findings already collected come back alongside it.
// The gate cannot certify a plan against code it failed to read.
// The error reports as an infrastructure failure rather than a plan finding.
// So "quarry broke" is never mistaken for "the plan is wrong".
//
// This is the whole-plan form, correct before execution starts: both plan gate sites and the standalone verbs.
// Once execution is under way, ValidateDispatch is the form to use.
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

// validateFormatAfter is validateFormat for a plan some of whose cards webster already ran.
// Here done names the cards of the batches its run record holds done.
// With no done card it is validateFormat.
// Otherwise it is ValidateDispatch's check set with done as completed and nothing forthcoming, less its scan-only delete-before-reference, plus planGatePass over the cards not in done, which reports that check typed.
// A done card's work is in the tree, so resolving it again reports its own landed work as create-already-exists, glyph-not-found, path-missing or caller-uncovered, defects no fixer can repair:
// a run moved back to the plan review after Webster executed batches wedged its plan gate on exactly those.
// It has validateFormat's error contract, and the caller-uncovered type load runs through loader.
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

// validateRework is the rework gate's check set.
// It returns validateFormat's findings, then planparser.CheckFirstCard's finding.
// That finding appears when plan's first_card differs from told, the card number Go told the rework session to start at.
// It has validateFormat's error contract, and the caller-uncovered type load runs through loader.
func validateRework(plan *planparser.Plan, worktreeRoot string, told int, loader typesLoader) ([]Finding, error) {
	findings, err := validateFormat(plan, worktreeRoot, loader)
	findings = append(findings, convertAll(planparser.CheckFirstCard(plan, told))...)
	return findings, err
}

// validate runs planparser.Validate's pure checks against plan, including the plan-unapproved approval gate.
// It converts every finding and appends the same resolve-backed findings on top.
// It has validateFormat's error contract, and the caller-uncovered type load runs through loader.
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

// ValidateDispatch is the plan gates' mid-execution form: the same check set, scoped to the cards
// whose work has NOT landed yet.
// completed names every card already built.
// A caller with none gets the whole-plan answer less planGatePass's findings, a pass that runs at the plan gates only.
//
// The scoping is not an optimisation, it is correctness. A plan describes intended change, so a card
// whose work already landed necessarily contradicts the tree it is re-resolved against: a completed
// Delete target reads glyph-not-found, a completed Rename's Old side reads glyph-not-found and
// leaves CanonicalizeHandles nothing to derive its to-side declaration from, and a completed Create
// target reads create-already-exists under the Create inversion. Every one of those is the plan
// working exactly as designed, reported as a blocking defect. Re-resolving the whole plan on every
// batch therefore wedged any multi-batch plan carrying a Create, Delete or Rename card at its second
// batch.
//
// forthcoming names the subset of completed whose work may not have landed, such as a begun card whose fork committed nothing.
// Such a card is excluded from every pass exactly like any completed card,
// but its Create targets and Rename New sides still count as forthcoming:
// a pending card's Uses or target of one is excluded from the status check rather than resolved, because the destination may legitimately not exist on disk yet.
// Its Delete and Edit targets add nothing.
//
// The two halves are scoped differently, deliberately.
// The resolve-backed pass runs over the pending cards ALONE, so a completed card's targets are never resolved against a tree it deliberately changed.
// The pure pass runs over the WHOLE plan and has only its card-scoped findings dropped, because several pure checks are plan-level and would misreport against a filtered plan:
// index-file-mismatch would see every completed card's file as orphaned, card-numbering would see gaps, and path-missing's satisfied-by-another-card union would lose the Create and Rename destinations completed cards contribute to still-pending ones.
//
// delete-before-reference runs here scan-only, over the pending cards, so a method call in a later card's Edit code is informational: dispatch runs no type load.
//
// Once completed is non-empty, a Delete target of a pending card that is already gone is reported as the informational delete-target-gone finding instead of the blocking path-missing or glyph-not-found one:
// the wanted end state is already the tree's state.
// The same target under the card's own Edit, Uses or Rename old side keeps its blocking finding.
// The downgrade does not check why the target is gone: it lets through a target removed by a card that edited the wrong file, or one only a mid-run plan edit added.
// The plan gate and `lym webster validate` saw every target exist before the run started,
// so only a target the run removed or a mid-run edit added reaches it, and the advisory names the target and the card.
func ValidateDispatch(plan *planparser.Plan, worktreeRoot string, completed, forthcoming []planparser.Card) ([]Finding, error) {
	findings, err := dispatchFindings(plan, worktreeRoot, completed, forthcoming)
	if err != nil {
		return findings, err
	}
	pending := pendingCardsByID(plan, cardIDSet(completed)).Cards
	deleteOrder, err := LaterDeleteReferences(plan, pending, pending, worktreeRoot)
	return append(findings, deleteOrder...), err
}

// dispatchFindings is ValidateDispatch's check set less delete-before-reference, which ValidateDispatch adds scan-only and the plan-gate pass adds typed.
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

// PendingPlan returns the view of plan carrying only the cards whose work has not landed yet: a
// shallow copy with completed cards dropped from Cards, or plan itself when none are completed.
// Every other field — Dir, Format, Language, Approved, the overview's own sections — is shared
// unchanged, since none of them is per-card.
//
// It is exported because websterengine's record-batch boundary needs the same view for drift
// detection that ValidateDispatch builds for its own resolve pass: DetectDrift's whole signal is
// "the delta's deleted symbols intersected with the REMAINING plan's own references", and a card
// that already ran is not remaining. Without it a Delete card's own batch could never be recorded —
// the card references the symbol it just deleted, so its own success reported as
// plan-references-deleted-symbol.
func PendingPlan(plan *planparser.Plan, completed []planparser.Card) *planparser.Plan {
	return pendingCardsByID(plan, cardIDSet(completed))
}

// pendingCardsByID is PendingPlan over an already-built card-ID set, so resolvePass can re-scope a
// plan it reloaded from disk without rebuilding the set.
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

// cardsByID returns the view of plan carrying only the cards whose ID is in ids, the complement of pendingCardsByID.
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

// resolvePass is the resolve-backed half the plan gates delegate to: the single
// shared body that makes the parity pair one function in every mode. Under plan.Language "none" it
// returns nil findings and a nil error immediately, opening no repository at all — language: none
// degrades to today's path-only behaviour, with no quarry call whatsoever.
//
// Otherwise it runs in this order: re-sign naming (nameResigns), the batched resolve, handle canonicalization (CanonicalizeHandles), the re-sign collision check (resignCollisionFindings), then the passes below.
// Every draft plan: handle is canonicalized before the passes run.
// Two passes follow: the resolve status policy (card 17's statusFindings) and the Create inversion (card 18's createFindings).
// Both see the canonical spellings rather than the draft ones, over the single batched Resolve call they share.
// Under go with no card done, the batched answers also feed languageMismatchFindings.
//
// Its second return is a non-nil error whenever the pass could not reach a verdict at all — a
// category distinct from every per-target verdict those passes report, so an outage is never
// mistaken for a clean answer. It is ErrQuarryUnavailable-wrapped when QUARRY is what could not
// answer (openRepo, resolveTargets); a failure to rewrite or re-read the PLAN on disk is returned
// unwrapped, naming the plan directory, because calling that a quarry outage sends an operator at
// the wrong subsystem.
//
// done is the set of already-built card IDs ValidateDispatch supplies, empty for the whole-plan
// entry points. Every pass below sees only the pending cards, so a card whose work already landed is
// never resolved against a tree it deliberately changed.
// The canonicalizing rewrite still covers the whole plan's directory:
// it re-parses the plan through the plan's own source itself, so a handle bound in a pending card is still spelled consistently across every card file, including the completed ones.
// A plan parsed through a planparser.Overlay is rewritten and re-read in memory, and no byte of the plan directory changes.
//
// forthcoming is the set of card IDs within done whose work may not have landed.
// Those cards stay out of every pass,
// but after canonicalization they are selected by ID, from the reloaded plan when it was rewritten and from plan otherwise, so a respelled handle matches under its new spelling.
// Their Create targets and Rename New sides join the exclusion sets below, so a pending ref to something a forthcoming card will create is not reported as missing.
// They are never selected from current, which holds pending cards only.
//
// A glyph target can spell the member a Create handle names.
// Such a target passes for every card at or after the earliest card creating that member,
// and a forthcoming card creates before every pending card.
// A missing member of a unit that exists costs one more quarry query, which lists the members beside it in its finding.
//
// A ref plan.Ahead creates is kept out of the status check like a Create target,
// since a dependency the plan is written ahead of creates it.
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

	resigns, resignFindings, err := nameResigns(pending)
	if err != nil {
		return nil, err
	}

	targets := append(collectGlyphTargets(pending), mintedResignIDs(resigns)...)
	slices.Sort(targets)
	targets = slices.Compact(targets)
	results, err := resolveTargets(repo, targets)
	if err != nil {
		return nil, err
	}

	handleFindings, rewrote, err := CanonicalizeHandles(pending, worktreeRoot, results)
	if err != nil {
		// NOT wrapped in ErrQuarryUnavailable: CanonicalizeHandles' error comes from planparser.RewriteRefs, which parses the plan and writes card files, so a read-only _lym/plan or a card file deleted mid-run was reported to the operator as "quarry could not answer" and sent them at the wrong subsystem entirely (crucible round opus-medium-r6, R6-12).
		// Both callers' non-quarry branch already fails the gate with an accurate, plan-named message, which is the right disposition for a plan artifact lym could not rewrite.
		return handleFindings, fmt.Errorf("canonicalize handles in plan %s: %w", planDir, err)
	}

	// The reload happens only when canonicalization actually rewrote the plan on disk -- otherwise
	// there is nothing new to read and the in-memory plan is already current.
	//
	// When it does happen its failure is NOT recoverable. Falling back to the stale in-memory copy
	// would run the three passes below against bytes that are no longer on disk and report a clean
	// verdict over them: the "a plan looks validated and was not" failure mode repo.go's own
	// ErrQuarryUnavailable rationale names as deliberately rejected. It reports as an infrastructure
	// failure rather than a plan finding for the same reason -- the gate could not read the artifact,
	// it did not find a defect in it.
	current := pending
	forthcomingSource := plan
	if rewrote {
		reloaded, rerr := plan.Reparse()
		if rerr != nil {
			// Same reasoning as the RewriteRefs failure above: this is the PLAN that could not be
			// read back, not quarry that could not answer.
			return handleFindings, fmt.Errorf("re-parse plan %s after handle canonicalization: %w", planDir, rerr)
		}
		current = pendingCardsByID(reloaded, done)
		forthcomingSource = reloaded
	}
	forthcomingCards := cardsByID(forthcomingSource, forthcoming)

	findings := append([]Finding{}, handleFindings...)
	findings = append(findings, resignFindings...)
	findings = append(findings, resignCollisionFindings(current, resigns, resultByTarget(results))...)

	// Rename pairs' New sides are excluded from the status policy exactly as Create targets are,
	// and for the same reason: both name something that only exists AFTER the card runs. A symbol
	// rename's New side is a plan: handle and never reaches the resolve set at all, but a
	// FILE-rename pair's New side is a self glyph of the destination file, which resolves
	// not_found against the pre-rename tree — the pure layer's path-missing check deliberately
	// never checks Pairs.New (and satisfies later refs via its renameTargetsUnion), so reporting
	// blocking glyph-not-found here wedged every plan carrying a file rename.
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

	// The Create inversion needs one answer per Create target INCLUDING the handle-shaped ones, whose
	// expected glyph only became knowable once CanonicalizeHandles computed it above — so its index
	// is the batched glyph answers plus one further batched call for the handles, keyed by the ref
	// each card actually spells.
	createIndex := resultByTarget(results)
	handleResults, err := createHandleResults(repo, current)
	if err != nil {
		return findings, err
	}
	for handle, r := range handleResults {
		createIndex[handle] = r
	}

	created := createdHandleGlyphs(current, forthcomingCards)
	members, err := missingMemberSiblings(repo, plan, nonCreateResults, created)
	if err != nil {
		return findings, err
	}
	findings = append(findings, statusFindings(current, worktreeRoot, nonCreateResults, created, members)...)
	findings = append(findings, createFindings(current, worktreeRoot, createIndex)...)
	if plan.GoToolchain() && len(done) == 0 {
		findings = append(findings, languageMismatchFindings(current, results)...)
	}

	return findings, nil
}

// missingMemberSiblings lists the sibling members of the missing targets in results.
// It maps each target whose member is missing from a unit that exists to the members declared beside it.
// A target that created names a card creating is left out, since its finding lists no members.
// It queries quarry once per such target, so a plan that resolves cleanly costs no query.
func missingMemberSiblings(repo *quarry.Repo, plan *planparser.Plan, results []quarry.ResolveResult, created map[string]int) (map[string][]string, error) {
	members := make(map[string][]string)
	for _, r := range results {
		if r.Status != quarry.StatusNotFound || r.Unit != quarry.StatusFound {
			continue
		}
		if _, isCreated := createdBy(created, r); isCreated {
			continue
		}
		g, err := planparser.ParseRef(plan, r.Target)
		if err != nil {
			return nil, fmt.Errorf("planglyph: parse missing target %q: %w", r.Target, err)
		}
		names, err := siblingMembers(repo, g)
		if err != nil {
			return nil, err
		}
		members[r.Target] = names
	}
	return members, nil
}

// renameNewTargetSet returns the set of every Rename pair's New-side ref across plan, matching the
// spelling the card carries. resolvePass excludes these from statusFindings, mirroring the pure
// layer's own rule that a Rename's New side is never existence-checked (planparser's path-missing
// check skips Pairs.New): the destination only exists once the rename lands, so a not_found answer
// against the pre-rename tree is the plan working as designed, not a defect.
func renameNewTargetSet(plan *planparser.Plan) map[string]bool {
	set := make(map[string]bool)
	for _, c := range plan.Cards {
		for _, p := range c.Pairs {
			set[p.New] = true
		}
	}
	return set
}

// collectGlyphTargets returns every distinct glyph-shaped ref plan's cards reference across their Targets, Uses, and both Pairs endpoints, sorted for determinism.
// A plan: handle is excluded by its own literal prefix, planparser.HandlePrefix, which is loomyard's own grammar and never glyph grammar.
// The handle check comes first because a handle's own unit half can otherwise still parse as a (wrong) glyph unit.
// Everything else is glyph-shaped when planparser.ParseRef(plan, ref) succeeds, the sole alphabet choice and never a local "#"-detecting regex.
// A bare path and a bare symbol are therefore excluded by construction, with no shape classifier of planglyph's own.
func collectGlyphTargets(plan *planparser.Plan) []string {
	seen := make(map[string]bool)
	add := func(raw string) {
		if planparser.IsHandleRef(raw) {
			return
		}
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
