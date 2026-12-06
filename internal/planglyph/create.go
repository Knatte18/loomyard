// create.go implements createFindings, the per-group inversion a Create group's own targets
// require, plus createTargetSet, the exclusion set resolvePass uses to keep statusFindings
// (resolve.go) from also reporting on the same targets — otherwise the same target would produce
// both a glyph-not-found finding and a pass, a contradiction in one report.
//
// This check also discharges the plan spec's own card-types table obligation for Create — "none —
// check nothing equivalent exists first" — which had no mechanical implementation before.

package planglyph

import (
	"fmt"
	"sort"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/quarry"
)

// createTargetSet returns the set of every Create group's own Refs across plan, whether
// handle-shaped or glyph-shaped: resolvePass excludes these from statusFindings, and this file's
// own createFindings handles them instead.
func createTargetSet(plan *planparser.Plan) map[string]bool {
	set := make(map[string]bool)
	for _, c := range plan.Cards {
		for _, g := range c.TargetGroups {
			if g.Type != planparser.CardTypeCreate {
				continue
			}
			for _, t := range g.Refs {
				set[t] = true
			}
		}
	}
	return set
}

// createdHandleGlyphs maps the glyph each Create handle names to the number of the earliest card that creates it.
// A card of forthcoming creates before every card of current, so it maps to 0.
// The glyph is the handle's body, which is the member's glyph once canonicalization has rewritten the handle;
// a handle still in draft form maps under its draft body.
func createdHandleGlyphs(current, forthcoming *planparser.Plan) map[string]int {
	created := make(map[string]int)
	add := func(c planparser.Card, number int) {
		for _, g := range c.TargetGroups {
			if g.Type != planparser.CardTypeCreate {
				continue
			}
			for _, ref := range g.Refs {
				body, ok := planparser.HandleBody(ref)
				if !ok {
					continue
				}
				if earliest, seen := created[body]; !seen || number < earliest {
					created[body] = number
				}
			}
		}
	}
	for _, c := range forthcoming.Cards {
		add(c, 0)
	}
	for _, c := range current.Cards {
		add(c, c.Number)
	}
	return created
}

// resultByTarget indexes results by their own Target, for a group-scoped lookup by both
// createFindings and CanonicalizeHandles (handle.go).
func resultByTarget(results []quarry.ResolveResult) map[string]quarry.ResolveResult {
	index := make(map[string]quarry.ResolveResult, len(results))
	for _, r := range results {
		index[r.Target] = r
	}
	return index
}

// createHandleResults resolves the expected glyph standing behind every Create group's plan:
// handle, in one batched call, and returns the answers keyed by the HANDLE each one is for — the
// spelling the card itself carries, so createFindings can look a handle up exactly as it looks a
// glyph up.
//
// It is a second batched Resolve, and deliberately so: a handle's expected glyph is only knowable
// after CanonicalizeHandles has computed it, and canonicalization itself consumes the first batched
// Resolve's answers. The one-batched-call discipline is per pass, not per validation; the
// alternative is leaving the Create inversion inert for handles, which is exactly the defect this
// exists to close — and the inversion is the check that keeps a misspelled unit from silently
// creating a package nobody intended, in the one shape (a handle) the plan format prescribes for
// creating something genuinely new.
//
// It must run against an already-canonicalized plan; resolvePass is its only caller and does.
func createHandleResults(repo *quarry.Repo, plan *planparser.Plan) (map[string]quarry.ResolveResult, error) {
	expected := make(map[string]string) // handle -> the glyph it stands for
	var targets []string
	for _, c := range plan.Cards {
		for _, g := range c.TargetGroups {
			if g.Type != planparser.CardTypeCreate {
				continue
			}
			for _, ref := range g.Refs {
				if !planparser.IsHandleRef(ref) {
					continue
				}
				if _, seen := expected[ref]; seen {
					continue
				}
				// CanonicalizeHandles already reported a body the C# alphabet rejects as handle-name-failed; quarry is not asked about it.
				if _, _, named := createDeclarationLanguage(plan, c.ID(), ref); !named {
					continue
				}
				key := resolveKeyFor(ref)
				expected[ref] = key
				targets = append(targets, key)
			}
		}
	}
	if len(targets) == 0 {
		return nil, nil
	}
	sort.Strings(targets)

	results, err := resolveTargets(repo, targets)
	if err != nil {
		return nil, err
	}

	return matchHandleResults(expected, results)
}

// matchHandleResults re-keys a batched Resolve answer over expected's glyph keys by the HANDLE each
// answer is for, erroring with ErrQuarryUnavailable when any expected glyph got no answer. Every key
// in expected was put into the resolve's own target list by createHandleResults itself, so a missing
// answer is quarry's positional contract not holding (resolveTargets' length guard leaves only the
// echo-mismatch case, where a result's Target is not the string asked about). Dropping the handle
// instead made createFindings read the absence as "not a glyph target" and skip the Create inversion
// for it entirely — under the inversion, silence means "does not exist yet, carry on". Same
// disposition as doneCheckVerdicts' per-key guard, R5-6 (crucible round fable-high-r10, F3).
// It is split out of createHandleResults so the guard is reachable from a unit test: a real
// quarry.Repo cannot produce the breach.
func matchHandleResults(expected map[string]string, results []quarry.ResolveResult) (map[string]quarry.ResolveResult, error) {
	byGlyph := resultByTarget(results)
	byHandle := make(map[string]quarry.ResolveResult, len(expected))
	for handle, key := range expected {
		r, ok := byGlyph[key]
		if !ok {
			return nil, fmt.Errorf("%w: resolve returned no answer for Create handle %q's expected glyph %q", ErrQuarryUnavailable, handle, key)
		}
		byHandle[handle] = r
	}
	return byHandle, nil
}

// createFindings inverts the resolve verdict for every Create group's own targets, glyph-shaped and
// handle-shaped alike — index is keyed by the ref as the card spells it, so a handle resolves
// through the answer createHandleResults collected for the glyph it stands for. A found or
// multipart result is the blocking finding create-already-exists, naming the target and the status
// that contradicts it. An ambiguous result is the same blocking create-already-exists finding,
// naming every candidate's file and build constraint, partitioned by build constraints or not:
// several existing declarations occupy that name, which contradicts a card creating it exactly as
// one existing declaration does.
// A not_found result with unit: found passes with no finding: creating a
// package is creating its first symbol, so demanding unit: found is incoherent for a Create target
// — the package does not exist apart from its files. A not_found result with unit: not_found
// produces the informational finding create-new-unit, naming the new unit explicitly, so a
// misspelled unit cannot silently create a package nobody intended.
//
// Every other answer fails CLOSED, as the blocking finding glyph-rejected. A Create target is
// excluded from statusFindings by resolvePass, and statusFindings owns the only other reader of a
// result carrying NO Status — quarry's pre-resolution rejection of the target string itself — so
// without this arm such a result had no reader at all on either side of that split and passed the
// Create inversion in silence, which under this inversion means "the target does not exist yet,
// carry on" (crucible round opus-high-r9, R9-6). The same arm covers a status outside quarry's
// four-value vocabulary, so that vocabulary can only ever widen deliberately — the disposition
// crucible round opus-medium-r6's R6-27 already settled for an unrecognized plan-finding severity.
func createFindings(plan *planparser.Plan, worktreeRoot string, index map[string]quarry.ResolveResult) []Finding {
	var findings []Finding

	for _, c := range plan.Cards {
		for _, g := range c.TargetGroups {
			if g.Type != planparser.CardTypeCreate {
				continue
			}
			for _, t := range g.Refs {
				r, ok := index[t]
				if !ok {
					continue // a path, a bare symbol, or any ref collectGlyphTargets excluded.
				}

				switch r.Status {
				case quarry.StatusFound, quarry.StatusMultipart:
					findings = append(findings, Finding{
						Check:    "create-already-exists",
						Card:     c.ID(),
						Detail:   fmt.Sprintf("Create target %q already resolves %s", t, r.Status),
						Severity: SeverityBlocking,
					})
				case quarry.StatusAmbiguous:
					detail := fmt.Sprintf("Create target %q already resolves ambiguous among existing declarations: %s", t, candidateList(classifyAmbiguity(plan.GoToolchain(), worktreeRoot, r.Candidates).Candidates))
					if crossDetail, crossAlphabet := crossAlphabetDetail(r); crossAlphabet {
						detail = fmt.Sprintf("Create target %q already resolves ambiguous: %s", t, crossDetail)
					}
					findings = append(findings, Finding{
						Check:    "create-already-exists",
						Card:     c.ID(),
						Detail:   detail,
						Severity: SeverityBlocking,
					})
				case quarry.StatusNotFound:
					if r.Unit == quarry.StatusNotFound {
						findings = append(findings, Finding{
							Check:    "create-new-unit",
							Card:     c.ID(),
							Detail:   fmt.Sprintf("Create target %q introduces a new unit", t),
							Severity: SeverityInformational,
						})
					}
					// unit: found passes with no finding.
				default:
					// Only genuinely unreadable answers reach here now: a pre-resolution rejection
					// (no Status) and any value outside quarry's four-value vocabulary.
					// StatusAmbiguous used to be routed here too, on the reasoning that an ambiguous
					// Create target IS the create-already-exists hazard and needed no third
					// disposition. The disposition was right and is unchanged -- blocking, and for
					// the same reason -- but the DETAIL was rendered by unreadableStatusDetail, whose
					// non-rejection branch reads "answered the unrecognized resolve status", and
					// ambiguous is a status quarry documents and Status.Known() admits. The message
					// therefore told an operator that quarry had returned something lym could not
					// read, when lym reads it perfectly and is refusing the plan because a
					// declaration already occupies that name -- sending them at quarry instead of at
					// their own card, with no mention of the remedy or the colliding candidates
					// (crucible round opus5-high-r1, F3). Ambiguous now has its own arm above,
					// reporting create-already-exists with its candidates named.
					findings = append(findings, Finding{
						Check:    "glyph-rejected",
						Card:     c.ID(),
						Detail:   unreadableStatusDetail("Create target", t, r),
						Severity: SeverityBlocking,
					})
				}
			}
		}
	}

	return findings
}
