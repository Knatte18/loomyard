// drift.go implements DetectDrift: noticing when the code moved out from under the plan,
// and repairing only what quarry itself asserts or the batch's implementer reports.
// It also reports the symbols a batch removed that the pending plan still names.

package planglyph

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/quarry"
)

// renameCardPairs maps each old side of the Rename pairs in plan to every new side declared for it,
// since two cards may rename the same symbol.
// A new side written as a plan: handle is given as the bare glyph, the form a rename delta reports.
// plan must be the full plan, completed cards included:
// the card whose rename has just landed may be one of them.
func renameCardPairs(plan *planparser.Plan) map[string][]string {
	pairs := make(map[string][]string)
	for _, c := range plan.Cards {
		for _, g := range c.TargetGroups {
			if g.Type != planparser.CardTypeRename {
				continue
			}
			for _, p := range g.Pairs {
				pairs[p.Old] = append(pairs[p.Old], resolveKeyFor(p.New))
			}
		}
	}
	return pairs
}

// driftRepair is one exact-tier auto-repair DetectDrift queues: the old->new substitution and the
// cards that referenced the old glyph, so exactly one Amendment can be appended per repair once the
// plan-wide rewrite and revalidation both succeed.
// tier is the amendment's tier word: "exact" for a rename quarry proves, "reported" for one the batch's implementer reported.
type driftRepair struct {
	oldID, newID string
	tier         string
	cards        []planparser.Card
}

// DetectDrift finds the symbols delta renamed or deleted that pending still references,
// and repairs the plan under planDir for the exact renames in delta and the renames in reported.
// reported holds the renames the batch's implementer reported, which delta may not prove,
// such as a function renamed and changed in one commit.
// Where both rename the same old glyph, the exact rename wins.
//
// A rename that matches a pair a Rename card of fullPlan declares is that card's expected outcome:
// it gives no finding and no repair.
// A renamed symbol that nothing in pending references is only logged.
// Every other rename is rewritten throughout the plan and recorded as one amendment holding now, sha,
// the first referencing card, the old and new glyph, and the tier "exact" or "reported".
// In a glyph-language plan, a new glyph from a repair that does not resolve under worktreeRoot is a blocking finding,
// and the amendment is still recorded.
//
// A deleted symbol that pending references, with no repair and no rename candidate,
// is a blocking plan-references-deleted-symbol finding for each referencing card.
// One with rename candidates gets an informational rename-candidate finding instead, and is never repaired from them.
//
// fullPlan is the plan with its completed cards, and pending is what the plan still has to do:
// the card that declares a rename is typically in the batch just completed, and so absent from pending.
// A caller with no completed cards passes the same plan for both.
func DetectDrift(fullPlan, pending *planparser.Plan, planDir, worktreeRoot string, delta quarry.GitDeltaAnswer, reported []planindex.Rename, sha, now string) ([]Finding, error) {
	renamePairs := renameCardPairs(fullPlan)
	refCards := targetCards(pending)

	var findings []Finding
	subs := make(map[string]string)
	var repairs []driftRepair

	queue := func(oldID, newID, tier string) {
		if slices.Contains(renamePairs[oldID], newID) {
			return // Gate one: the declared Rename card's own expected outcome.
		}

		cards := refCards[oldID]
		if len(cards) == 0 {
			logger.Debug("planglyph: renamed symbol has no plan reference; logging only, no repair", "old_id", oldID, "new_id", newID, "tier", tier)
			return // Gate two: nothing in the remaining plan references it.
		}

		subs[oldID] = newID
		repairs = append(repairs, driftRepair{oldID: oldID, newID: newID, tier: tier, cards: cards})
	}

	exactOld := make(map[string]bool, len(delta.Renamed))
	for _, rp := range delta.Renamed {
		exactOld[rp.From.ID] = true
		queue(rp.From.ID, rp.To.ID, "exact")
	}
	reportedOld := make(map[string]bool, len(reported))
	for _, r := range reported {
		if exactOld[r.Old] || reportedOld[r.Old] {
			continue
		}
		reportedOld[r.Old] = true
		queue(r.Old, r.New, "reported")
	}

	// Quarry deliberately leaves an evidence-tier candidate's endpoints in Created and Deleted,
	// since suppressing either for a pair it has not resolved would be a silent pick in disguise.
	// Without this exclusion the same symbol gets both a blocking "deleted with no corresponding rename" finding
	// and the informational candidate finding that contradicts it,
	// and the blocking one kills the batch before any reviewer sees the evidence.
	hasCandidates := make(map[string]bool, len(delta.RenameCandidates))
	for _, entry := range delta.RenameCandidates {
		hasCandidates[entry.ID] = true
	}

	// A queued repair's old glyph is accounted for by the repair, whose post-repair resolve judges it.
	for _, s := range delta.Deleted {
		if _, repaired := subs[s.ID]; repaired || hasCandidates[s.ID] {
			continue
		}
		cards := refCards[s.ID]
		if len(cards) == 0 {
			continue
		}
		for _, c := range sortedCards(cards) {
			findings = append(findings, Finding{
				Check:    "plan-references-deleted-symbol",
				Card:     c.ID(),
				Detail:   fmt.Sprintf("card %d references %q, which the delta reports deleted with no corresponding rename", c.Number, s.ID),
				Severity: SeverityBlocking,
			})
		}
	}

	// Never call RewriteRefs or AppendAmendment for the evidence tier: an amendment records a repair,
	// and the rename-versus-genuine-delete decision is the reviewer's, never the pipeline's.
	// Never re-sort, re-rank or truncate the candidates: their order is quarry's own deterministic ordering.
	for _, entry := range delta.RenameCandidates {
		cards := refCards[entry.ID]
		if _, repaired := subs[entry.ID]; repaired || len(cards) == 0 {
			continue
		}

		var candidateParts []string
		for _, cand := range entry.Candidates {
			candidateParts = append(candidateParts, fmt.Sprintf(
				"%s (file=%s, signature_identical_modulo_name=%v, body_token_similarity=%.4f, body_tokens_before=%d, body_tokens_after=%d, doc_identical=%v)",
				cand.ID, cand.File, cand.Signals.SignatureIdenticalModuloName, cand.Signals.BodyTokenSimilarity,
				cand.Signals.BodyTokensBefore, cand.Signals.BodyTokensAfter, cand.Signals.DocIdentical,
			))
		}

		for _, c := range sortedCards(cards) {
			findings = append(findings, Finding{
				Check: "rename-candidate",
				Card:  c.ID(),
				Detail: fmt.Sprintf(
					"card %d references %q, deleted with %d evidence-tier rename candidate(s) — mechanical evidence only, the rename-versus-genuine-delete decision is the reviewer's, never the pipeline's: %s",
					c.Number, entry.ID, len(entry.Candidates), strings.Join(candidateParts, "; "),
				),
				Severity: SeverityInformational,
			})
		}
	}

	if len(subs) == 0 {
		return findings, nil
	}

	if err := planparser.RewriteRefs(fullPlan.LanguageDefault, planDir, subs); err != nil {
		return findings, err
	}

	reloaded, err := planparser.ParsePlan(fullPlan.LanguageDefault, planDir)
	if err != nil {
		return findings, err
	}
	if reloaded.GlyphLanguage() {
		repo, err := openRepo(worktreeRoot)
		if err != nil {
			return findings, err
		}
		targets := collectGlyphTargets(reloaded)
		results, err := resolveTargets(repo, targets)
		if err != nil {
			return findings, err
		}
		// ensureResolveCoverage only checks the number of answers, not which target each one is for.
		// An introduced glyph absent from the reloaded plan, from an unlanded substitution
		// or a newID that does not parse, deliberately passes in silence:
		// it cannot drift, and ordinary validation governs whatever the plan does hold.
		if err := ensurePostRepairCoverage(targets, results); err != nil {
			return findings, err
		}
		// The answers are judged, not only the resolve's error:
		// a repair can write a glyph that answers not_found, ambiguous or a pre-resolution rejection.
		// Judge only the glyphs this repair introduced.
		// The whole plan's status policy is resolvePass's job, which needs its Create and file-rename exclusions,
		// so judging every answer here would report unrelated plan state as a consequence of the rename.
		introduced := make(map[string]bool, len(subs))
		for _, newID := range subs {
			introduced[newID] = true
		}
		var postRepairResults []quarry.ResolveResult
		for _, r := range results {
			if introduced[r.Target] {
				postRepairResults = append(postRepairResults, r)
			}
		}
		// The findings are surfaced, and the amendments below are appended regardless of what those
		// findings say: the rewrite DID land on disk, so its audit record is a fact regardless, and
		// the caller blocks on the finding rather than on a missing amendment. Only an infrastructure
		// error — the resolve failing outright, or failing this coverage guard — skips the amendment
		// loop, exactly as the resolveTargets error path above already does.
		findings = append(findings, statusFindings(reloaded, worktreeRoot, postRepairResults, nil, nil)...)
	}

	for _, r := range repairs {
		sorted := sortedCards(r.cards)
		card := ""
		if len(sorted) > 0 {
			card = sorted[0].ID()
		}
		if err := planparser.AppendAmendment(planDir, planparser.Amendment{
			Timestamp: now,
			Card:      card,
			OldGlyph:  r.oldID,
			NewGlyph:  r.newID,
			Tier:      r.tier,
			SHA:       sha,
		}); err != nil {
			return findings, err
		}
	}

	return findings, nil
}

// RemovedTargets reports every symbol delta deleted that a card of pending targets or uses,
// as one blocking later-target-removed finding per card and symbol.
// A symbol renamed exactly is not among delta's deleted ones and is no finding,
// and neither is one reported lists as an old glyph.
// Nor is a symbol a card of own declares as a Delete target or a Rename pair's old side:
// a declared removal a later card still names is the plan's defect, not the implementer's.
// A finding names the evidence-tier rename candidates delta offers for its symbol.
// It reads and writes nothing, so a caller may refuse on its findings before any plan rewrite.
func RemovedTargets(pending *planparser.Plan, own []planparser.Card, delta quarry.GitDeltaAnswer, reported []planindex.Rename) []Finding {
	declared := make(map[string]bool)
	for _, c := range own {
		for _, g := range c.TargetGroups {
			if g.Type == planparser.CardTypeDelete {
				for _, ref := range g.Refs {
					declared[ref] = true
				}
			}
		}
		for _, p := range c.Pairs {
			declared[p.Old] = true
		}
	}
	for _, r := range reported {
		declared[r.Old] = true
	}

	candidates := make(map[string][]string, len(delta.RenameCandidates))
	for _, entry := range delta.RenameCandidates {
		for _, cand := range entry.Candidates {
			candidates[entry.ID] = append(candidates[entry.ID], cand.ID)
		}
	}

	refCards := targetCards(pending)
	var findings []Finding
	for _, s := range delta.Deleted {
		if declared[s.ID] {
			continue
		}
		offered := ""
		if ids := candidates[s.ID]; len(ids) > 0 {
			offered = fmt.Sprintf(" (quarry's rename candidates: %s)", strings.Join(ids, ", "))
		}
		for _, c := range sortedCards(refCards[s.ID]) {
			findings = append(findings, Finding{
				Check:    "later-target-removed",
				Card:     c.ID(),
				Detail:   fmt.Sprintf("card %d names %q, which the batch removed without reporting a rename%s; keep the name, or list the rename under the report's renames", c.Number, s.ID, offered),
				Severity: SeverityBlocking,
			})
		}
	}
	return findings
}

// ensurePostRepairCoverage returns nil when results carries an answer for every entry of targets,
// and otherwise an error wrapping ErrQuarryUnavailable.
// Answers are matched by target, not counted:
// a duplicate or substituted answer leaves a requested target unanswered.
func ensurePostRepairCoverage(targets []string, results []quarry.ResolveResult) error {
	index := resultByTarget(results)
	for _, target := range targets {
		if _, ok := index[target]; !ok {
			return fmt.Errorf("%w: resolve returned no answer for post-repair target %q", ErrQuarryUnavailable, target)
		}
	}
	return nil
}
