// create.go checks the targets of Create groups, as the plan spec's card-types table asks of Create:
// "none — check nothing equivalent exists first".
// The status check must skip these targets, or one report would hold both a glyph-not-found finding and a pass for one.

package planglyph

import (
	"fmt"
	"sort"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/quarry"
)

// createTargetSet returns the set of every Create group's own Refs across plan, whether handle-shaped or glyph-shaped.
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
// The glyph is the handle's body, which is the member's glyph when the handle is in canonical form;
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

// resultByTarget indexes results by their own Target.
func resultByTarget(results []quarry.ResolveResult) map[string]quarry.ResolveResult {
	index := make(map[string]quarry.ResolveResult, len(results))
	for _, r := range results {
		index[r.Target] = r
	}
	return index
}

// createHandleResults returns the resolve answer for the glyph each Create group's plan: handle stands for,
// keyed by the handle as the card spells it; a handle whose body its alphabet rejects gets none.
// plan must already be canonicalized, since a handle's expected glyph is not known before that.
//
// These answers take a second batched resolve, deliberately:
// canonicalization consumes the first one's answers, and the one-batched-call discipline is per pass,
// not per validation.
// Without them the Create check is inert for handles, the one shape the plan format prescribes
// for creating something new, and a misspelled unit could silently create a package nobody intended.
func createHandleResults(repo *quarry.Repo, plan *planparser.Plan) (map[string]quarry.ResolveResult, error) {
	// handle -> the glyph it stands for
	expected := make(map[string]string)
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
				// CanonicalizeHandles already reported a body its alphabet rejects as handle-name-failed.
				if _, _, named := createHandleReadings(plan, c.ID(), ref); !named {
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

	byGlyph := resultByTarget(results)
	byHandle := make(map[string]quarry.ResolveResult, len(expected))
	for handle, key := range expected {
		byHandle[handle] = byGlyph[key]
	}
	return byHandle, nil
}

// unverifiedCreateFindings returns the create-unverified findings on plan's Create targets.
// A target gets one when it was not found, while finder has incomplete files that may declare it.
// It blocks when such a file holds the name, since the name may then be taken.
// It is informational otherwise: a blocking one would stop every Create in that unit.
// index holds the resolve answers keyed by the ref as the card spells it.
func unverifiedCreateFindings(plan *planparser.Plan, index map[string]quarry.ResolveResult, finder *incompleteFinder) ([]Finding, error) {
	var findings []Finding
	for _, c := range plan.Cards {
		for _, g := range c.TargetGroups {
			if g.Type != planparser.CardTypeCreate {
				continue
			}
			for _, t := range g.Refs {
				r, ok := index[t]
				if !ok || r.Status != quarry.StatusNotFound {
					continue
				}
				files, err := finder.filesFor(r)
				if err != nil {
					return nil, err
				}
				if len(files) == 0 {
					continue
				}
				naming, err := finder.filesNaming(r)
				if err != nil {
					return nil, err
				}
				finding := Finding{
					Check:    "create-unverified",
					Card:     c.ID(),
					Detail:   fmt.Sprintf("Create target %q was not found, and the text of %s, which quarry could not read whole, does not hold the name", t, incompleteFileList(files)),
					Severity: SeverityInformational,
				}
				if len(naming) > 0 {
					finding.Severity = SeverityBlocking
					finding.Detail = fmt.Sprintf("Create target %q was not found, but quarry could not read %s whole, and the text there holds the name, so it may be taken"+
						" — if it is declared there, drop the Create; if not, %s", t, incompleteFileList(naming), createdFileWay)
				}
				findings = append(findings, finding)
			}
		}
	}
	return findings, nil
}

// createdFileWay is the way forward for a new symbol that no Create handle can name.
const createdFileWay = "name the file it goes into by its path in place of the handle, under Create for a new file and under Edit for an existing one"

// otherProjectWay returns the way forward for creating a symbol that existing already declares in another project.
// It is empty when existing holds none, and when their unit is a path, which two projects cannot share.
func otherProjectWay(existing []quarry.Symbol) string {
	if len(existing) == 0 {
		return ""
	}
	if _, isPath := existing[0].Glyph.UnitPath(); isPath {
		return ""
	}
	return "; the glyph names no project, so when the new one belongs to another project, " + createdFileWay
}

// createFindings returns the findings on the targets of every Create group, glyph-shaped and handle-shaped alike,
// where a target that already exists is a fault.
// index holds the resolve answers keyed by the ref as the card spells it; a ref with no answer there is skipped.
//
// A found or multipart result is the blocking create-already-exists.
// It names the target, the status and the file of each existing declaration.
// An ambiguous result is the same blocking finding, whether or not constraint or branch partitions the candidates,
// since several existing declarations occupying the name contradict creating it exactly as one does;
// it names every candidate's file and constraint or branch, or the matching alphabets when there are no candidates.
// A not_found result with unit: found passes: creating a package is creating its first symbol,
// and the package does not exist apart from its files, so demanding unit: found of a Create target is incoherent.
// A not_found result with unit: not_found is the informational create-new-unit, which names the target,
// so that a misspelled unit cannot silently create a package nobody intended.
//
// Every other answer fails closed, as the blocking glyph-rejected:
// a result with no Status, which rejects the target string itself, or a status outside the four-value vocabulary,
// so that the vocabulary can only widen deliberately.
// Create targets are left out of the status check, so passing such an answer would mean in silence
// that the target does not exist yet.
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
					// A path, a bare symbol, or any ref collectGlyphTargets excluded.
					continue
				}

				switch r.Status {
				case quarry.StatusFound, quarry.StatusMultipart:
					detail := fmt.Sprintf("Create target %q already resolves %s", t, r.Status)
					if len(r.Symbols) > 0 {
						detail += ": " + declarationList(r.Symbols, r.Symbols[0].Glyph.Unit)
					}
					findings = append(findings, Finding{
						Check:    "create-already-exists",
						Card:     c.ID(),
						Detail:   detail + otherProjectWay(r.Symbols),
						Severity: SeverityBlocking,
					})
				case quarry.StatusAmbiguous:
					detail := fmt.Sprintf("Create target %q already resolves ambiguous among existing declarations: %s", t, candidateList(classifyAmbiguity(worktreeRoot, r.Candidates).Candidates)) +
						otherProjectWay(r.Candidates)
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
				default:
					// Only unreadable answers belong here: a pre-resolution rejection (no Status)
					// and any value outside quarry's four-value vocabulary.
					// Never route StatusAmbiguous here: the detail would call a documented status unrecognized,
					// sending the operator at quarry instead of at their own card,
					// with no mention of the remedy or the colliding candidates.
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
