// resolve.go implements statusFindings, the resolve status policy
// layered onto every batched Resolve answer that is not a Create group's own target.

package planglyph

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/quarry"
)

// targetCards returns plan's cards indexed by every glyph target they reference:
// Targets, Uses and both Pairs endpoints alike.
// A card referencing the same target more than once stands once under that target,
// so one defect is never reported as two identical findings against the same card.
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

// statusFindings returns the findings that the Status of each of results calls for,
// or, absent a Status, its Error and Reason,
// attributed to every card that references the target.
// found and multipart both pass with no finding:
// multipart marks one symbol the language lets be declared in several places, not a defect.
// ambiguous is the blocking finding glyph-ambiguous.
// Its detail lists every candidate by its ID, file and constraint or branch.
// The way forward it names is the path of the file.
// Candidates that constraint or branch partitions are no finding, and pass like multipart.
// A self glyph two alphabets both match is ambiguous with no candidates,
// and its detail names the matching languages and the way forward instead of an empty list.
// not_found is the blocking finding glyph-not-found,
// whose detail tells a missing member in an existing unit (a misspelled member)
// from a missing unit (a misspelled unit).
// EVERY other answer is the blocking finding glyph-rejected, so the policy fails closed:
// a result carrying no Status at all, which is a pre-resolution rejection carrying Error and Reason instead,
// and equally a status outside the four-value resolve vocabulary.
//
// results holds no Create group's target: this policy does not special-case one.
//
// created maps the glyph of each member a Create handle names to the number of the earliest card that creates it.
// A not_found target that created holds is no finding for a card numbered at or after its creator.
// The member exists for such a card once its creator runs.
// A card before its creator gets a finding naming the creator.
// missing maps a not_found target to what its finding tells about the place it was looked for in.
func statusFindings(plan *planparser.Plan, worktreeRoot string, results []quarry.ResolveResult, created map[string]int, missing map[string]missingMember) []Finding {
	var findings []Finding
	index := targetCards(plan)

	for _, r := range results {
		cards := sortedCards(index[r.Target])

		verdict, readable, classified := resolveVerdict(worktreeRoot, r)
		switch {
		case !readable:
			// Fail closed: an absent Status is quarry's pre-resolution rejection of the target string itself,
			// and any other value is a vocabulary this package has not been taught.
			// Neither is passed, so widening quarry's four-value vocabulary can never silently pass.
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
			// Found, multipart and a partitioned ambiguous answer pass with no finding.
		case verdict == planindex.GlyphAmbiguous:
			files := make([]string, 0, len(classified.Candidates))
			for _, candidate := range classified.Candidates {
				files = append(files, candidate.File)
			}
			detail := fmt.Sprintf("target %q is ambiguous among candidates: %s; the glyph cannot tell them apart, so %s",
				r.Target, candidateList(classified.Candidates), fileInPlaceWay(files))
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
					Detail:   missingDetail(r, creator, isCreated, missing[r.Target]),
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

// missingMember is what is known about the place a member was looked for in and not found.
type missingMember struct {
	// siblings are the members declared beside it.
	siblings []string
	// incomplete are the files that may declare it and that quarry could not read whole.
	incomplete []string
}

// missingDetail renders the glyph-not-found detail for r, a not_found answer.
// A target a card creates names that card, which comes after the card the finding is for.
// Otherwise the detail tells a missing member from a missing unit;
// a missing member's detail says no card creates it and lists the siblings of member.
// When member has incomplete files, the detail names them, whether or not the unit was found.
// It then calls the member or unit misspelled only as the second possibility.
func missingDetail(r quarry.ResolveResult, creator int, created bool, member missingMember) string {
	if created {
		return fmt.Sprintf("target %q is created by card %d, which comes after this card — move the use to card %d or later", r.Target, creator, creator)
	}
	unitFound := r.Unit == quarry.StatusFound
	var detail string
	switch {
	case len(member.incomplete) > 0:
		detail = unreadMemberDetail(r.Target, unitFound, member.incomplete)
	case unitFound:
		detail = fmt.Sprintf("target %q's unit exists but the member is missing — check for a misspelled member; no card of the plan creates it", r.Target)
	default:
		return fmt.Sprintf("target %q's unit does not exist — check for a misspelled unit", r.Target)
	}
	if len(member.siblings) > 0 {
		detail += "; members beside it: " + strings.Join(member.siblings, ", ")
	}
	return detail
}

// unreadMemberDetail renders the glyph-not-found detail for a target whose member may be declared in files.
// Those are files that could not be read whole.
func unreadMemberDetail(target string, unitFound bool, files []string) string {
	missing, misspelled := "unit was not found", "unit"
	if unitFound {
		missing, misspelled = "unit exists but the member was not found", "member"
	}
	return fmt.Sprintf("target %q's %s, and quarry could not read %s whole, so the member may be declared there — if it is, %s; if not, check for a misspelled %s; no card of the plan creates it",
		target, missing, incompleteFileList(files), fileInPlaceWay(files), misspelled)
}

// fileInPlaceWay returns the way forward for a member no glyph can cite, which one of files declares.
func fileInPlaceWay(files []string) string {
	way := "name the file under Edit or Uses in place of the member"
	if slices.ContainsFunc(files, func(file string) bool { return strings.HasSuffix(file, "_test.go") }) {
		way += " (a _test.go file the card changes goes under Custom on a card of its own, since edit-test-file refuses it under Edit;" +
			" Uses still takes it when the card only reads it)"
	}
	return way
}

// resolveVerdict returns the glyph-not-found status policy's verdict on r.
// Found and multipart are GlyphFound; not_found is GlyphMissing;
// ambiguous is GlyphFound when the candidates are partitioned by build constraint or branch, else GlyphAmbiguous.
// readable is false for a pre-resolution rejection and for an unknown status,
// which are GlyphMissing, so the policy fails closed.
// classified is the classification of an ambiguous answer and is the zero value for any other answer.
func resolveVerdict(worktreeRoot string, r quarry.ResolveResult) (verdict planindex.GlyphVerdict, readable bool, classified ambiguity) {
	switch r.Status {
	case quarry.StatusFound, quarry.StatusMultipart:
		return planindex.GlyphFound, true, ambiguity{}
	case quarry.StatusAmbiguous:
		classified = classifyAmbiguity(worktreeRoot, r.Candidates)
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

// candidateList renders the ambiguous candidates of a resolve answer for an operator-facing detail:
// each candidate's ID, with its declaring file and constraint or branch appended in parentheses
// when it carries a file.
// The file must not be left out.
// Candidates that declare one name in one unit share a single glyph ID, so an ID alone locates neither declaration.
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
// Such an answer is ambiguous with no candidates and carries the matching languages.
// The detail names the languages and the way forward, which constructs no path:
// name the file, a `.cs` file declaring the namespace or a file of the directory, as a slashed path self glyph,
// or a member, as `lym quarry glyphs` lists them.
func crossAlphabetDetail(r quarry.ResolveResult) (string, bool) {
	if len(r.Candidates) != 0 || len(r.Languages) == 0 {
		return "", false
	}
	return fmt.Sprintf(
		"the self glyph matches in more than one alphabet (%s); name the file, a .cs file declaring the namespace or a file of the directory, as a slashed path self glyph, or a member, as `lym quarry glyphs` lists them",
		strings.Join(r.Languages, ", "),
	), true
}

// unreadableStatusDetail renders the glyph-rejected detail for r, a result whose Status cannot be read:
// either a pre-resolution rejection of the target string itself, carried by Error and Reason instead,
// or a resolve status outside the documented four-value vocabulary.
// noun names what the target is to the caller, such as "target", "Create target" or "done-check target".
func unreadableStatusDetail(noun, target string, r quarry.ResolveResult) string {
	if r.Rejected() {
		return fmt.Sprintf("%s %q was rejected before resolution: error %s, reason %q", noun, target, r.Error, r.Reason)
	}
	return fmt.Sprintf("%s %q answered the unrecognized resolve status %q", noun, target, r.Status)
}
