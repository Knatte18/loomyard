// resolve.go implements statusFindings, the resolve status policy layered onto every batched
// Resolve answer that is not a Create group's own target — Create's inversion is card 18's, in
// create.go, and is deliberately not woven in here so this policy stays readable on its own.

package planglyph

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/quarry"
)

// targetCards indexes plan's cards by every glyph target they reference — Targets, Uses, and both
// Pairs endpoints alike — so a resolve-backed finding can be attributed to every card that
// references the target, one finding per referencing card, rather than one unattributed finding.
// A card referencing the same target more than once (both endpoints of every Pairs entry are also
// projected into Targets, so a Rename card always does) is indexed once per target, never once per
// occurrence — otherwise one defect reported as two identical findings against the same card.
func targetCards(plan *planparser.Plan) map[string][]planparser.Card {
	index := make(map[string][]planparser.Card)
	seen := make(map[string]map[string]bool)
	add := func(c planparser.Card, ref string) {
		id := c.ID()
		if seen[ref][id] {
			return
		}
		if seen[ref] == nil {
			seen[ref] = make(map[string]bool)
		}
		seen[ref][id] = true
		index[ref] = append(index[ref], c)
	}
	for _, c := range plan.Cards {
		for _, t := range c.Targets {
			add(c, t)
		}
		for _, u := range c.Uses {
			add(c, u)
		}
		for _, p := range c.Pairs {
			add(c, p.Old)
			add(c, p.New)
		}
	}
	return index
}

// sortedCards returns cards sorted by their own ID, for deterministic finding order.
func sortedCards(cards []planparser.Card) []planparser.Card {
	sorted := make([]planparser.Card, len(cards))
	copy(sorted, cards)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID() < sorted[j].ID() })
	return sorted
}

// statusFindings turns each of results into the finding its Status (or, absent a Status, its
// Error/Reason pre-resolution rejection) calls for, attributed to every card that references the
// target: found and multipart both pass with no finding — multipart marks one symbol the language
// lets be declared in several places, not a defect; ambiguous is the blocking finding
// glyph-ambiguous, listing every ResolveResult.Candidates entry by its ID, file and build
// constraint, unless classifyAmbiguity reports the candidates partitioned by build constraints,
// which pass like multipart; a self glyph two alphabets both match is ambiguous with no candidates,
// and its detail is crossAlphabetDetail's instead of an empty list; not_found is the
// blocking finding glyph-not-found, whose detail branches on ResolveResult.Unit — found means the
// unit is there and only the member is missing (a misspelled member), not_found means the unit
// itself is missing (a misspelled unit); and EVERY other answer is the blocking finding
// glyph-rejected — a result carrying no Status at all, which is quarry's pre-resolution rejection
// carrying Error and Reason instead, and equally a status outside quarry's four-value vocabulary,
// so the policy fails closed rather than passing an answer it has not been taught to read.
//
// This function does not special-case a Create group's targets: resolvePass excludes those before
// calling statusFindings, and create.go's createFindings handles them instead, so this policy
// stays readable on its own.
//
// created maps the glyph of each member a Create handle names to the number of the earliest card that creates it.
// A not_found target that created holds is no finding for a card numbered at or after its creator.
// The member exists for such a card once its creator runs.
// A card before its creator gets a finding naming the creator.
// members maps a not_found target whose unit exists to the members declared beside it, which its finding lists.
func statusFindings(plan *planparser.Plan, worktreeRoot string, results []quarry.ResolveResult, created map[string]int, members map[string][]string) []Finding {
	var findings []Finding
	index := targetCards(plan)

	for _, r := range results {
		cards := sortedCards(index[r.Target])

		verdict, readable, classified := resolveVerdict(plan.GoToolchain(), worktreeRoot, r)
		switch {
		case !readable:
			// Fail closed: an absent Status is quarry's pre-resolution rejection of the target string itself, and any other value is a vocabulary this package has not been taught.
			// resolveVerdict routes both here rather than passing them, so widening quarry's four-value vocabulary can never silently pass (crucible round opus-high-r9, R9-6).
			for _, c := range cards {
				findings = append(findings, Finding{
					Check:    "glyph-rejected",
					Card:     c.ID(),
					Detail:   unreadableStatusDetail("target", r.Target, r),
					Severity: SeverityBlocking,
					Ref:      r.Target,
				})
			}
		case verdict == planindex.GlyphFound:
			// Found, multipart and an ambiguous answer partitioned by build constraint pass with no finding.
		case verdict == planindex.GlyphAmbiguous:
			detail := fmt.Sprintf("target %q is ambiguous among candidates: %s", r.Target, candidateList(classified.Candidates))
			if crossDetail, crossAlphabet := crossAlphabetDetail(r); crossAlphabet {
				detail = fmt.Sprintf("target %q is ambiguous: %s", r.Target, crossDetail)
			}
			for _, c := range cards {
				findings = append(findings, Finding{
					Check:    "glyph-ambiguous",
					Card:     c.ID(),
					Detail:   detail,
					Severity: SeverityBlocking,
					Ref:      r.Target,
				})
			}
		case verdict == planindex.GlyphMissing:
			creator, isCreated := createdBy(created, r)
			for _, c := range cards {
				if isCreated && creator <= c.Number {
					continue
				}
				findings = append(findings, Finding{
					Check:    "glyph-not-found",
					Card:     c.ID(),
					Detail:   missingDetail(r, creator, isCreated, members[r.Target]),
					Severity: SeverityBlocking,
					Ref:      r.Target,
				})
			}
		}
	}

	return findings
}

// createdBy returns the number of the earliest card that created names as creating r's target.
// The target matches by r's spelling or its parsed ID.
// It reports false when no card creates it.
func createdBy(created map[string]int, r quarry.ResolveResult) (int, bool) {
	if n, ok := created[r.Target]; ok {
		return n, true
	}
	n, ok := created[r.ID]
	return n, ok
}

// missingDetail renders the glyph-not-found detail for r, a not_found answer.
// A target a card creates names that card, which comes after the card the finding is for.
// Otherwise the detail tells a missing member from a missing unit;
// a missing member's detail says no card creates it and lists members, the members declared beside it.
func missingDetail(r quarry.ResolveResult, creator int, created bool, members []string) string {
	if created {
		return fmt.Sprintf("target %q is created by card %d, which comes after this card — move the use to card %d or later", r.Target, creator, creator)
	}
	if r.Unit != quarry.StatusFound {
		return fmt.Sprintf("target %q's unit does not exist — check for a misspelled unit", r.Target)
	}
	detail := fmt.Sprintf("target %q's unit exists but the member is missing — check for a misspelled member; no card of the plan creates it", r.Target)
	if len(members) > 0 {
		detail += "; members beside it: " + strings.Join(members, ", ")
	}
	return detail
}

// resolveVerdict is the glyph-not-found status policy both statusFindings and ResolveGlyphs apply, so the two can never disagree about what resolves.
// Found and multipart are GlyphFound; ambiguous is GlyphFound when classifyAmbiguity reports the candidates partitioned by build constraint, else GlyphAmbiguous; not_found is GlyphMissing.
// readable is false for a pre-resolution rejection and for a status outside quarry's vocabulary, which are GlyphMissing, so the policy fails closed.
// The classification of an ambiguous answer is returned for the candidate list and is the zero value for any other answer.
// goSource reports whether the candidates are Go source, whose build constraints the classification reads.
func resolveVerdict(goSource bool, worktreeRoot string, r quarry.ResolveResult) (verdict planindex.GlyphVerdict, readable bool, classified ambiguity) {
	switch r.Status {
	case quarry.StatusFound, quarry.StatusMultipart:
		return planindex.GlyphFound, true, ambiguity{}
	case quarry.StatusAmbiguous:
		classified = classifyAmbiguity(goSource, worktreeRoot, r.Candidates)
		if classified.Partitioned {
			return planindex.GlyphFound, true, classified
		}
		return planindex.GlyphAmbiguous, true, classified
	case quarry.StatusNotFound:
		return planindex.GlyphMissing, true, ambiguity{}
	default:
		return planindex.GlyphMissing, false, ambiguity{}
	}
}

// candidateList renders a batched Resolve answer's ambiguous candidates for an operator-facing
// detail: each candidate's ID, with its declaring file and build constraint appended in
// parentheses when the answer carries a file (Resolve fills Symbol.File because its entries span
// files). The file is the
// load-bearing half for the one ambiguity Go actually produces — the same name declared twice in
// one unit — where every candidate shares a single glyph ID, so an ID-only rendering read
// "ambiguous among: X, X", naming the collision without locating either declaration (crucible
// round fable5-high-r2, F-R2-2). One renderer serves both ambiguous arms — statusFindings above
// and createFindings (create.go) — so the two details cannot drift.
func candidateList(candidates []constrainedCandidate) string {
	parts := make([]string, 0, len(candidates))
	for _, cand := range candidates {
		if cand.File != "" {
			parts = append(parts, fmt.Sprintf("%s (%s, %s)", cand.ID, cand.File, cand.Constraint))
			continue
		}
		parts = append(parts, cand.ID)
	}
	return strings.Join(parts, ", ")
}

// crossAlphabetDetail reports whether r is quarry's answer for a self glyph that two alphabets both match, and renders its detail.
// Such an answer is ambiguous with no candidates and carries the matching languages, so it is told apart by those two facts and its status is never read.
// The detail names the languages and the way forward, which constructs no path: name the file, a `.cs` file declaring the namespace or a file of the directory, as a slashed path self glyph, or a member, as `lym quarry glyphs` lists them.
func crossAlphabetDetail(r quarry.ResolveResult) (string, bool) {
	if len(r.Candidates) != 0 || len(r.Languages) == 0 {
		return "", false
	}
	return fmt.Sprintf(
		"the self glyph matches in more than one alphabet (%s); name the file, a .cs file declaring the namespace or a file of the directory, as a slashed path self glyph, or a member, as `lym quarry glyphs` lists them",
		strings.Join(r.Languages, ", "),
	), true
}

// unreadableStatusDetail renders the glyph-rejected detail for a result whose Status neither
// statusFindings nor createFindings can read: quarry.ResolveResult.Rejected reports whether r is
// quarry's pre-resolution rejection of the target string itself, carried by Error and Reason
// instead, while any other value is a resolve status outside the four-value vocabulary quarry
// documents. noun names what the target is to the caller ("target", "Create target", "done-check
// target"), so one renderer serves every fail-closed status policy in the package.
func unreadableStatusDetail(noun, target string, r quarry.ResolveResult) string {
	if r.Rejected() {
		return fmt.Sprintf("%s %q was rejected before resolution: error %s, reason %q", noun, target, r.Error, r.Reason)
	}
	return fmt.Sprintf("%s %q answered the unrecognized resolve status %q", noun, target, r.Status)
}
