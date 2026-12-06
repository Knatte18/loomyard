// plangate.go holds planGatePass, the resolve-backed checks that run at the plan gates only.
// The plan gates call it, and ValidateDispatch never does.
// A check whose verdict depends on state the run itself changes belongs here, because dispatch re-validates a plan against a tree the run has already changed.
// Its caller-uncovered and delete-before-reference checks share one reference computation, so one pass runs one type load.

package planglyph

import (
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/glyph"
	"github.com/Knatte18/quarry/quarry"
)

// planGatePass reports redundant-file-target: a card listing a file self glyph and a member glyph that resolves into that file.
// One finding per file and member, attributed to the card, with Ref the member.
// It also reports resign-interface-method: a re-sign arrow whose member resolves to an interface method.
// Under go it also reports caller-uncovered: a deleted or re-signed member that Go code still references, with no admissible card's target covering that code; a plan with a part scope reports none, since that verdict rests on cards outside the part.
// Under go it also reports delete-before-reference: a deleted member whose reference a later card's Edit code holds, from the same computation, and a deleted package whose import a later card's Go Edit code holds.
// A member that resolves not_found, ambiguous without being partitioned by build constraints, or unreadably is skipped, since the status policy already reports it.
// Under a non-glyph language it returns nothing and opens no repository.
// An infrastructure error is wrapped in ErrQuarryUnavailable; a failed type load is not one, since caller-uncovered then answers from its scan.
// loader supplies the type information caller-uncovered resolves references with.
func planGatePass(plan *planparser.Plan, worktreeRoot string, loader typesLoader) ([]Finding, error) {
	if !plan.GlyphLanguage() {
		return nil, nil
	}

	repo, err := openRepo(worktreeRoot)
	if err != nil {
		return nil, err
	}

	results, err := resolveTargets(repo, collectMemberTargets(plan))
	if err != nil {
		return nil, err
	}
	answers := resultByTarget(results)
	partitioned := partitionedAnswers(plan.GoToolchain(), worktreeRoot, answers)

	var findings []Finding
	for _, c := range plan.Cards {
		var files, members []string
		seen := make(map[string]bool)
		for _, t := range c.Targets {
			if seen[t] || planparser.IsHandleRef(t) {
				continue
			}
			seen[t] = true
			g, err := planparser.ParseRef(plan, t)
			if err != nil {
				continue
			}
			if !g.IsSelf() {
				members = append(members, t)
				continue
			}
			if unitPath, ok := g.UnitPath(); ok && path.Ext(unitPath) != "" {
				files = append(files, unitPath)
			}
		}

		for _, file := range files {
			way := "keep the member glyphs and drop the file, or keep the file when the card changes the whole file"
			if strings.HasSuffix(file, "_test.go") {
				way = "keep the member glyphs and drop the file, since edit-test-file refuses a _test.go file under Edit"
			}
			for _, member := range members {
				symbols, readable := answerSymbols(answers[member], partitioned[member])
				if !readable || !slices.ContainsFunc(symbols, func(s quarry.Symbol) bool { return s.File == file }) {
					continue
				}
				findings = append(findings, Finding{
					Check: "redundant-file-target",
					Card:  c.ID(),
					Detail: fmt.Sprintf(
						"card %d lists the file %q beside %q, which resolves into that file; %s",
						c.Number, file, member, way,
					),
					Severity: SeverityBlocking,
					Ref:      member,
				})
			}
		}

		for _, r := range c.Resigns {
			symbols, readable := answerSymbols(answers[r.Target], partitioned[r.Target])
			if !readable || !slices.ContainsFunc(symbols, isInterfaceMethod) {
				continue
			}
			findings = append(findings, Finding{
				Check: "resign-interface-method",
				Card:  c.ID(),
				Detail: fmt.Sprintf(
					"card %d re-sign arrow on %q: it is an interface method, whose own spec is no declaration a head can re-sign; drop the arrow and state the signature change in the card's Intent",
					c.Number, r.Target,
				),
				Severity: SeverityBlocking,
				Ref:      r.Target,
			})
		}
	}

	if !plan.GoToolchain() {
		return findings, nil
	}

	coverage, err := callerCoverageFindings(plan, worktreeRoot, answers, partitioned, loader)
	if plan.Part != nil {
		// A part's caller-uncovered verdict rests on cards outside the part; the joined plan's plan gate checks it.
		coverage = slices.DeleteFunc(coverage, func(f Finding) bool { return f.Check == "caller-uncovered" })
	}
	findings = append(findings, coverage...)
	if err != nil {
		return findings, err
	}
	regions, _ := buildEditRegions(collectEditTargets(plan, plan.Cards), answers, partitioned)
	imports, err := laterImportFindings(plan, plan.Cards, regions, worktreeRoot)
	return append(findings, imports...), err
}

// isInterfaceMethod reports whether s is a Go method whose signature does not open with the func keyword and a receiver, quarry's answer for an interface method.
// An interface method's own name may open with "func", so the keyword is told apart by the receiver's parenthesis after it.
// A C# method never is one, since no C# signature opens with the func keyword.
func isInterfaceMethod(s quarry.Symbol) bool {
	return s.Glyph.Lang != glyph.CSharp && s.Kind == quarry.KindMethod && !strings.HasPrefix(s.Signature, "func (") && !strings.HasPrefix(s.Signature, "func(")
}

// collectMemberTargets returns every distinct member glyph plan's cards list among their own Targets, sorted for determinism.
// A handle and a self glyph are excluded.
func collectMemberTargets(plan *planparser.Plan) []string {
	seen := make(map[string]bool)
	for _, c := range plan.Cards {
		for _, t := range c.Targets {
			if planparser.IsHandleRef(t) {
				continue
			}
			if g, err := planparser.ParseRef(plan, t); err == nil && !g.IsSelf() {
				seen[t] = true
			}
		}
	}

	targets := make([]string, 0, len(seen))
	for t := range seen {
		targets = append(targets, t)
	}
	sort.Strings(targets)
	return targets
}
