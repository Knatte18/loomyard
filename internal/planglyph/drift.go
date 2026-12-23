// drift.go implements DetectDrift: noticing when the code moved out from under the plan, and repairing only what quarry itself asserts or the batch's implementer reports.
// The signal is deterministic: the delta's deleted symbols intersected with the remaining plan's own references.
// Every rewrite this file performs is gated twice before it ever touches a byte:
// a rename matching a declared Rename card's own pair is that card's expected outcome, never drift, and a renamed symbol nothing in the plan references is logged only.
// Only the exact tier and reported renames auto-repair; the evidence tier never calls RewriteRefs or AppendAmendment at all.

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

// renameCardPairs indexes every declared Rename card's own Old->New pair, plan-wide over the FULL
// plan — completed cards included — so DetectDrift's gate one can recognize a rename that is a
// card's own expected outcome. The full plan matters: the card whose rename the delta reports is
// exactly the one left out of the pending view when a batch is recorded, so a pair index built over pending
// alone could never match the recording batch's own outcome (round fable5-high-r3, F6).
//
// The New side is normalized through resolveKeyFor (donecheck.go), because the plan format REQUIRES
// a symbol Rename pair's New side to be a plan: handle -- the rename-to-not-handle check enforces
// exactly that -- while quarry's delta reports the new symbol under its bare glyph. Comparing the
// two verbatim can therefore never match for any plan that passes its own validator, which silently
// turned every declared rename into detected drift.
//
// EVERY declared destination is kept per Old side, not just the last one seen. A map[string]string
// silently dropped all but the final pair whenever two cards declared a rename of the same symbol
// — nothing in the plan format forbids that, and no check reports it — so gate one stopped
// recognizing the other card's own expected outcome, and the exact tier auto-repaired a declared
// rename as drift: a plan-wide RewriteRefs plus an amendment recording a "repair" the plan had
// asked for (crucible round opus-high-r9, R9-4). Gate one's question is "is this rename SOME
// declared card's own expected outcome?", so any declared destination matching is a pass.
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

// DetectDrift computes its signal deterministically — the delta's deleted symbols intersected with
// the remaining plan's own references — and applies two gates before any rewrite. Gate one: a
// rename that matches a declared Rename card's own pair is that card's expected outcome, never
// drift, and produces no finding and no repair. Gate two: a renamed symbol nothing in the
// remaining plan references is logged only, never rewritten.
//
// Past the gates, an exact-tier detection — an entry of delta.Renamed, which quarry populates only
// under its own AST-exact conditions with no threshold — auto-repairs: the old->new substitution is
// applied plan-wide through one planparser.RewriteRefs call, the reloaded plan is revalidated with
// one batched resolve against worktreeRoot — whose ANSWERS are read, so a repair that rewrote a ref
// into a glyph quarry cannot resolve is reported as a blocking finding rather than passing silently,
// scoped to the glyphs this repair introduced and no others — and exactly one planparser.Amendment is appended per
// repair, carrying now, the (first, sorted) referencing card, the old and new glyph, the tier word
// "exact", and sha. Auto-repairing only the tier quarry itself asserts is what keeps loomyard from
// deciding what quarry deliberately returns as undecided.
//
// worktreeRoot is not part of this function's signature in the batch plan's own prose, which
// describes only the mechanical rewrite; it is added here because "revalidate with one batched
// resolve" is not otherwise performable — planglyph never derives a worktree root of its own (the
// told-geometry-for-planglyph Shared Decision), so the caller must tell it exactly as every other
// entry point in this package already does.
//
// A deleted symbol the remaining plan still references with no rename pair at all is a blocking
// finding, check ID plan-references-deleted-symbol. This never collides with the exact-tier
// handling above: quarry's own delta engine removes an exact pair's constituents from Deleted
// entirely, so a symbol reaching this check was never renamed under quarry's own AST-exact
// conditions. It does NOT get that exclusion for free at the evidence tier, where quarry
// deliberately leaves both endpoints in place, so this function excludes every RenameCandidates
// entry from the sweep itself.
//
// reported holds the renames the batch's implementer reported, which quarry may not prove, such as a function renamed and changed in one commit.
// Each passes the same two gates and joins the same rewrite, revalidation and amendment as an exact-tier rename, with the amendment tier "reported";
// its old glyph is excluded from both sweeps, as an exact pair's constituents are.
// A reported pair whose old glyph the exact tier already renamed is skipped, so the AST-proven answer wins.
// A reported new glyph that does not resolve is the post-repair resolve's blocking finding.
//
// now and sha are taken as parameters rather than read from a clock or a repository inside this
// function, so the whole detector is deterministic and testable without a fixture.
//
// When a batch is recorded, fullPlan and pending split the detector's two questions across two views of the plan:
// gate one's"is this rename a declared card's own expected outcome?" reads
// fullPlan, because the declaring card is typically the very batch being recorded and therefore
// absent from pending; every reference question — refCards for the repair set and both sweeps —
// reads pending, DetectDrift's own stated signal (the delta intersected with what the plan still
// has to do). A caller with no completed cards passes the same *Plan for both.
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

	// Every symbol quarry offered evidence-tier rename candidates for is excluded from the
	// deleted-symbol sweep below. Quarry deliberately leaves an evidence-tier candidate's endpoints
	// in Created and Deleted — suppressing either for a pair it has not resolved would be a silent
	// pick in disguise — so without this exclusion the same symbol reports both a blocking
	// "deleted with no corresponding rename" and the informational candidate block that directly
	// contradicts it, and the blocking half kills the batch before any reviewer sees the evidence.
	// Its disposition belongs to the candidate finding alone.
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

	// Evidence-tier candidates: gate two applies here too — a deleted symbol nothing in the
	// remaining plan references gets no finding, exactly as an unreferenced exact-tier rename gets
	// none above. This tier never calls RewriteRefs or AppendAmendment: an amendment records a
	// repair, and no repair happens here — the rename-versus-genuine-delete decision is the
	// reviewer's, never the pipeline's. Candidate order is quarry's own deterministic ordering,
	// carried through unchanged: never re-sorted, re-ranked, or truncated.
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

	if err := planparser.RewriteRefs(planDir, subs); err != nil {
		return findings, err
	}

	reloaded, err := planparser.ParsePlan(planDir)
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
		// Per-key answer coverage, mirroring doneCheckVerdicts' own guard (donecheck.go): every
		// target THIS post-repair batch actually requested must carry an answer, since
		// ensureResolveCoverage (repo.go) only pins the batch's own length against itself and says
		// nothing about which key each position landed on. The scope is answer coverage only — an
		// introduced glyph absent from the reloaded plan entirely (an unlanded substitution, or a
		// newID that failed glyph.Parse inside collectGlyphTargets) keeps today's silent behavior
		// deliberately: a glyph absent from the reloaded plan cannot drift, and whatever IS in the
		// plan is governed by ordinary validation. Returning here — before the amendment loop —
		// means no amendment is appended on a coverage miss, exactly like the sibling transport-error
		// path above.
		if err := ensurePostRepairCoverage(targets, results); err != nil {
			return findings, err
		}
		// The resolve ANSWERS are read, not just its transport error. Discarding them made
		// "revalidated" mean only "quarry was reachable": a repair that rewrote a ref into a glyph
		// answering not_found, ambiguous, or a pre-resolution rejection passed this step silently and
		// the amendment was appended as if the repair had worked (crucible round opus-medium-r6,
		// R6-11).
		// Only the glyphs THIS repair introduced are judged. The question here is "did the
		// substitution produce something quarry can resolve", not "is the whole plan clean" — the
		// plan's own status policy is resolvePass's job, runs with the Create and file-rename
		// exclusions that make it correct, and surfacing it from a drift repair would report
		// unrelated pre-existing plan state as a consequence of the rename.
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

// RemovedTargets reports every symbol delta deleted that a card of pending targets or uses, as one blocking later-target-removed finding per card and symbol.
// It is the batch-end check that hands a batch back to its implementer while the implementer still holds the batch's context, to keep the name or report the rename.
// A symbol quarry renamed exactly is no finding, since quarry drops it from the deleted list, and neither is one reported lists as an old glyph.
// Nor is a symbol a card of own declares as a Delete target or a Rename pair's old side: a declared removal a later card still names is the plan's defect, not the implementer's.
// A finding names the evidence-tier rename candidates quarry offered for its symbol.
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

// ensurePostRepairCoverage reports the ErrQuarryUnavailable-wrapped infrastructure error DetectDrift
// returns when results does not carry an answer for every entry of targets: the per-key answer
// coverage guard for DetectDrift's post-repair resolve, mirroring doneCheckVerdicts' own per-key
// guard (donecheck.go). ensureResolveCoverage (repo.go) already pins the batch's own LENGTH against
// itself, but says nothing about which key each position landed on — a length match with a duplicate
// or substituted key would still leave a requested target unanswered, and that miss would otherwise
// read as a silent pass through the introduced-glyph filter below DetectDrift applies to results.
//
// The guard's scope is answer coverage only: it asserts every target actually requested in the
// post-repair batch received an answer. An introduced glyph absent from the reloaded plan entirely
// (an unlanded substitution, or a newID that fails glyph.Parse inside collectGlyphTargets) keeps
// today's silent behavior deliberately — a glyph absent from the reloaded plan cannot drift, and
// whatever is in the plan is governed by ordinary validation.
//
// It is split out of DetectDrift so the guard is reachable from a unit test, the same reason
// ensureResolveCoverage is split out of resolveTargets: a real quarry.Repo always satisfies the
// positional contract, so no test through one can produce the breach.
func ensurePostRepairCoverage(targets []string, results []quarry.ResolveResult) error {
	index := resultByTarget(results)
	for _, target := range targets {
		if _, ok := index[target]; !ok {
			return fmt.Errorf("%w: resolve returned no answer for post-repair target %q", ErrQuarryUnavailable, target)
		}
	}
	return nil
}
