// resign.go names every Edit re-sign arrow's head, and rewrites a recorded C# arrow's old glyph to its minted id.
// It checks the accepted arrows that mint a new id against one another and against the tree:
// the resign-head-mismatch and resign-overload-collision checks.

package planglyph

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/glyph"
	"github.com/Knatte18/quarry/quarry"
)

// resignName is one accepted re-sign arrow, with the id minted for its declaration head.
// The id is the target's own under an alphabet whose ids hold no parameter list.
// For a C# arrow it differs from the target by at most the parameter list.
type resignName struct {
	card   string
	target glyph.Glyph
	head   string
	id     string
}

// resignArrow is one re-sign arrow awaiting its name, with the glyphs its target may stand for, at least one.
type resignArrow struct {
	card     string
	head     string
	readings []glyph.Glyph
}

// nameResigns names the head of every Edit re-sign arrow on plan's cards whose target is a member glyph.
// It returns each accepted arrow under the first language of the plan that accepts its head.
// It also returns the blocking resign-head-mismatch finding
// for every arrow whose head cannot be named or names a member the arrow does not re-sign.
func nameResigns(plan *planparser.Plan) ([]resignName, []Finding) {
	var arrows []resignArrow
	var decls []quarry.Declaration
	for _, c := range plan.Cards {
		for _, r := range c.Resigns {
			if planparser.IsHandleRef(r.Target) {
				continue
			}
			readings, err := planparser.RefReadings(plan, r.Target)
			if err != nil || readings[0].IsSelf() {
				continue // resign-not-member and glyph-malformed already report these.
			}
			arrows = append(arrows, resignArrow{card: c.ID(), head: r.Decl, readings: readings})
			for _, g := range readings {
				decls = append(decls, quarry.Declaration{Lang: g.Lang, Unit: g.Unit, Owner: codeOf(g.Lang).declarationOwner(g, r.Decl), Decl: r.Decl})
			}
		}
	}
	if len(arrows) == 0 {
		return nil, nil
	}

	results := quarry.Name(decls)
	var names []resignName
	var findings []Finding
	next := 0
	for _, a := range arrows {
		end := next + len(a.readings)
		name, finding := judgeResignArrow(a, results[next:end])
		next = end
		if finding != nil {
			findings = append(findings, *finding)
			continue
		}
		names = append(names, name)
	}
	return names, findings
}

// judgeResignArrow returns a under the first of its readings whose result accepts the head.
// results holds one entry per reading, in the order of a's readings.
// It returns a blocking finding instead when no reading is accepted.
func judgeResignArrow(a resignArrow, results []quarry.NameResult) (resignName, *Finding) {
	for i, res := range results {
		if target := a.readings[i]; codeOf(target.Lang).resignAccepted(target, res) {
			return resignName{card: a.card, target: target, head: a.head, id: res.ID}, nil
		}
	}
	mismatch := resignHeadMismatch(a.card, a.readings[0], a.head, results[0])
	return resignName{}, &mismatch
}

// csharpResignAccepted reports whether res names the C# member target re-signs.
// It does when the minted id is target's apart from the parameter list.
// Both must be written with parentheses or both without.
func csharpResignAccepted(target glyph.Glyph, res quarry.NameResult) bool {
	if res.Error != "" {
		return false
	}
	minted, err := planparser.ParseRefIn(target.Lang, res.ID)
	return err == nil && sameMemberIgnoringParams(target, minted) && (minted.Params == nil) == (target.Params == nil)
}

// sameMemberIgnoringParams reports whether a and b have the same unit, owner chain and name.
func sameMemberIgnoringParams(a, b glyph.Glyph) bool {
	return a.Unit == b.Unit && a.Name == b.Name && slices.Equal(a.Owner, b.Owner)
}

// resignHeadMismatch returns the blocking resign-head-mismatch finding for a re-sign arrow
// whose head could not be named, or named a member other than the arrow's own glyph.
// Its detail names the way forward for the arrow's language and for how the head failed.
func resignHeadMismatch(card string, target glyph.Glyph, head string, res quarry.NameResult) Finding {
	answer := fmt.Sprintf("answered %q", res.ID)
	if res.Error != "" {
		answer = fmt.Sprintf("failed: %s (%s)", res.Error, res.Reason)
	}
	way := codeOf(target.Lang).resignWay(target, res)
	return Finding{
		Check:    "resign-head-mismatch",
		Card:     card,
		Detail:   fmt.Sprintf("re-sign head %q does not name the member %q: naming it %s; %s", head, target.String(), answer, way),
		Severity: SeverityBlocking,
		Ref:      target.String(),
	}
}

// csharpResignWay returns the way forward for a C# re-sign head that res shows is not accepted.
func csharpResignWay(target glyph.Glyph, res quarry.NameResult) string {
	if res.Error != "" {
		return "correct the head to one quarry names under the owner chain"
	}
	if minted, err := planparser.ParseRefIn(target.Lang, res.ID); err == nil {
		if sameMemberIgnoringParams(target, minted) {
			return "keep the member's parameter list in the head, or change the member's kind through a Delete and a Create"
		}
		target.Name = strings.TrimSuffix(target.Name, typeParameters(target.Name))
		minted.Name = strings.TrimSuffix(minted.Name, typeParameters(minted.Name))
		if sameMemberIgnoringParams(target, minted) {
			return "keep the member's type parameters in the head, or, to change them, " + csharpArityWay
		}
	}
	return "use a Rename pair for a name change, or write a head that declares the member"
}

// mintedResignIDs returns the ids of the accepted arrows that differ from their own target, sorted and distinct.
// Only a C# arrow's id can differ, by its parameter list.
// Each is a member the arrow's head would declare beside the existing ones.
func mintedResignIDs(names []resignName) []string {
	var ids []string
	for _, n := range names {
		if n.id != n.target.String() {
			ids = append(ids, n.id)
		}
	}
	sort.Strings(ids)
	return slices.Compact(ids)
}

// resignCollisionFindings reports the blocking resign-overload-collision for each accepted arrow that mints a new id.
// It does so when that id collides with another declaration:
// an overload the tree declares, once or several times, a Create or Rename handle that binds to the same id,
// or another arrow's minted id on a different target.
// A collision is attributed to the later of the two cards and its detail names the earlier one.
// A collision is lifted when a card in the span between the two declarations, the later one included,
// deletes the colliding member, renames it away or re-signs it away.
// For an overload the tree declares, that span runs from the first card through the arrow's own.
// answers holds the resolve answers by target, and names holds every accepted arrow.
func resignCollisionFindings(plan *planparser.Plan, names []resignName, answers map[string]quarry.ResolveResult) []Finding {
	// declaredHandle is one handle a card declares, with the card's index in the plan.
	type declaredHandle struct {
		cardIndex int
		body      string
	}
	var handles []declaredHandle
	cardIndex := make(map[string]int, len(plan.Cards))
	for i, c := range plan.Cards {
		cardIndex[c.ID()] = i
		for _, d := range c.Declarations {
			if body, ok := planparser.HandleBody(d.Handle); ok {
				handles = append(handles, declaredHandle{i, body})
			}
		}
		for _, p := range c.Pairs {
			if body, ok := planparser.HandleBody(p.New); ok {
				handles = append(handles, declaredHandle{i, body})
			}
		}
	}

	retiredWithin := func(from, to int, id string) bool {
		for k := from; k <= to && k < len(plan.Cards); k++ {
			if cardRetires(plan.Cards[k], names, id) {
				return true
			}
		}
		return false
	}

	var findings []Finding
	for i, arrow := range names {
		if arrow.id == arrow.target.String() {
			continue
		}
		at, ok := cardIndex[arrow.card]
		if !ok {
			continue
		}
		collision := func(later int, detail string) Finding {
			return Finding{
				Check:    "resign-overload-collision",
				Card:     plan.Cards[later].ID(),
				Detail:   detail,
				Severity: SeverityBlocking,
				Ref:      arrow.target.String(),
			}
		}

		if answer, resolved := answers[arrow.id]; resolved && len(answer.Symbols)+len(answer.Candidates) > 0 && !retiredWithin(0, at, arrow.id) {
			findings = append(findings, collision(at, fmt.Sprintf(
				"re-sign head %q mints %q, the id of an overload that already exists; change the head to a free signature, or remove or re-sign that overload on an earlier card",
				arrow.head, arrow.id)))
			continue
		}

		collided := false
		for _, h := range handles {
			if h.body != arrow.id {
				continue
			}
			earlier, later := min(h.cardIndex, at), max(h.cardIndex, at)
			if retiredWithin(earlier+1, later, arrow.id) {
				continue
			}
			findings = append(findings, collision(later, fmt.Sprintf(
				"re-sign head %q on card %s mints %q, which the handle declared on card %s binds to; change the head to a free signature, or drop one of the two declarations",
				arrow.head, arrow.card, arrow.id, plan.Cards[h.cardIndex].ID())))
			collided = true
			break
		}
		if collided {
			continue
		}

		for j, other := range names {
			if other.id != arrow.id || other.target.String() == arrow.target.String() {
				continue
			}
			otherAt, ok := cardIndex[other.card]
			if !ok || otherAt > at || (otherAt == at && j > i) {
				continue
			}
			if retiredWithin(otherAt+1, at, arrow.id) {
				continue
			}
			findings = append(findings, collision(at, fmt.Sprintf(
				"re-sign head %q mints %q, which the re-sign arrow on %q in card %s mints too; change one head to a free signature",
				arrow.head, arrow.id, other.target.String(), other.card)))
			break
		}
	}
	return findings
}

// unverifiedResignFindings returns an informational resign-unverified finding for each accepted arrow
// whose new id was not found while a file that could not be read whole holds the member's name.
// An overload of that id may be declared there.
// answers holds the resolve answers by target, and finder finds such files.
func unverifiedResignFindings(names []resignName, answers map[string]quarry.ResolveResult, finder *incompleteFinder) ([]Finding, error) {
	var findings []Finding
	for _, arrow := range names {
		answer := answers[arrow.id]
		if arrow.id == arrow.target.String() || answer.Status != quarry.StatusNotFound {
			continue
		}
		files, err := finder.filesNaming(answer)
		if err != nil {
			return nil, err
		}
		if len(files) == 0 {
			continue
		}
		findings = append(findings, Finding{
			Check: "resign-unverified",
			Card:  arrow.card,
			Detail: fmt.Sprintf("re-sign head %q mints %q, which was not found, but quarry could not read %s whole, and the text there holds the name — "+
				"check there that no overload has that signature, and change the head to a free one if it does",
				arrow.head, arrow.id, incompleteFileList(files)),
			Severity: SeverityInformational,
			Ref:      arrow.target.String(),
		})
	}
	return findings, nil
}

// cardRetires reports whether card c deletes id, renames it away as a Rename old side, or re-signs it away to another id.
func cardRetires(c planparser.Card, names []resignName, id string) bool {
	for _, group := range c.TargetGroups {
		if group.Type == planparser.CardTypeDelete && slices.Contains(group.Refs, id) {
			return true
		}
	}
	for _, p := range c.Pairs {
		if p.Old == id {
			return true
		}
	}
	for _, n := range names {
		if n.card == c.ID() && n.target.String() == id && n.id != id {
			return true
		}
	}
	return false
}

// RebindResigns carries the C# re-sign arrows of cards, the cards of a recorded batch, into plan.
// A minted id lands when worktreeRoot's tree resolves it to one member.
// Such an answer is found, or ambiguous between the declarations of a member declared once per branch.
// One that differs from its arrow's target and does not land means the card's edit does not match its arrow:
// that is the blocking resign-not-done finding for that card, and nothing is rewritten.
// When every such id lands, each old glyph is rewritten to its minted id plan-wide,
// so a later card naming the member by its old glyph names the minted id.
// The new-side handle of a later Rename of that member follows, so that it still changes the name alone.
// An arrow whose minted id is its target does nothing.
// An infrastructure error from quarry wraps ErrQuarryUnavailable.
func RebindResigns(plan *planparser.Plan, cards []planparser.Card, worktreeRoot string) ([]Finding, error) {
	ids := make(map[string]bool, len(cards))
	for _, c := range cards {
		ids[c.ID()] = true
	}
	// A head that fails to name is already reported at the plan gates, and names no arrow to rebind here.
	names, _ := nameResigns(cardsByID(plan, ids))
	minted := mintedResignIDs(names)
	if len(minted) == 0 {
		return nil, nil
	}

	repo, err := openRepo(worktreeRoot)
	if err != nil {
		return nil, err
	}
	results, err := resolveTargets(repo, minted)
	if err != nil {
		return nil, err
	}
	answers := resultByTarget(results)

	var findings []Finding
	subs := make(map[string]string, len(minted))
	for _, n := range names {
		if n.id == n.target.String() {
			continue
		}
		// Fail closed: only a found or partitioned answer shows the card's edit declares the arrow's head.
		answer := answers[n.id]
		landed := answer.Status == quarry.StatusFound ||
			(answer.Status == quarry.StatusAmbiguous && classifyAmbiguity(worktreeRoot, answer.Candidates).Partitioned)
		if !landed {
			number, _, _ := strings.Cut(n.card, "-")
			findings = append(findings, Finding{
				Check: "resign-not-done",
				Card:  n.card,
				Detail: fmt.Sprintf(
					"re-sign arrow %q -> %q mints %q, which answered %q in the tree; make the edit match the arrow's head, or correct the head on card %s to the signature the card wrote and re-step the row%s",
					n.target.String(), n.head, n.id, string(answer.Status), number, unseenDeclarationNote(answer.Incomplete)),
				Severity: SeverityBlocking,
				Ref:      n.target.String(),
			})
			continue
		}
		subs[n.target.String()] = n.id
		minted, err := planparser.ParseRefIn(n.target.Lang, n.id)
		if err != nil {
			panic(fmt.Sprintf("planglyph: accepted re-sign id %q is no glyph: %v", n.id, err))
		}
		maps.Copy(subs, codeOf(n.target.Lang).carriedHandles(plan.Cards, glyphRewrite{from: n.target, to: minted}))
	}
	if len(findings) > 0 {
		return findings, nil
	}
	if err := plan.RewriteRefs(subs); err != nil {
		return nil, fmt.Errorf("rewrite re-signed refs in plan %s: %w", plan.Dir, err)
	}
	return nil, nil
}
