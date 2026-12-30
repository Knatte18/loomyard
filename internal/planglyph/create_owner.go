// create_owner.go checks the owner of each member a Create group names.
// A member of an owner that gives its members no glyph never resolves, however right the code is.

package planglyph

import (
	"fmt"
	"regexp"
	"slices"
	"sort"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/glyph"
	"github.com/Knatte18/quarry/quarry"
)

// memberOwnerRule says which declarations of one glyph alphabet give their members glyphs.
type memberOwnerRule struct {
	// holdsMembers reports whether the declaration of head gives its members glyphs.
	holdsMembers func(head string) bool
	// owners names those declarations, as a finding prints them.
	owners string
}

// typeScriptOwnerHead matches a TypeScript head, past its decorators, that declares an owner of glyphed members.
// The name after the keyword tells it from a variable or a member that is itself named by the keyword.
// A function is an owner, since it owns the members of a namespace of its name.
var typeScriptOwnerHead = regexp.MustCompile(`^(?:(?:export|default|declare|abstract)\s+)*(?:(?:const\s+)?(?:class|interface|enum|namespace|module)\s+|(?:async\s+)?function(?:\s*\*\s*|\s+))[\p{L}_$]`)

// typeScriptMemberOwners is the rule of the TypeScript alphabet.
var typeScriptMemberOwners = &memberOwnerRule{
	holdsMembers: func(head string) bool {
		return typeScriptOwnerHead.MatchString(head[typeScriptDecoratorsEnd(head):])
	},
	owners: "a class, an interface, an enum, a namespace or a function at the top of a file",
}

// ownedCreate is a member that a Create group of card names as target, and its owner.
type ownedCreate struct {
	card   planparser.Card
	target string
	// owner is the glyph of the declaration the member sits in.
	owner glyph.Glyph
}

// createOwnerFindings returns the blocking create-member-without-glyph findings on the Create targets of current.
// A target gets one when the declaration of its owner, in the tree or on a card, gives its members no glyph.
// It also gets one when its owner is not in the tree and no card creates it.
// It judges only an alphabet with a rule for the owners of members, and only a target that was not found.
//
// An owner a card creates without a declaration head passes, and so does one in a file a card creates.
// The same holds for what forthcoming, another part or a dependency's plan creates.
// An owner that a file read only in part may declare passes too.
//
// index holds the resolve answers keyed by the ref as the card spells it, and finder finds the files read in part.
func createOwnerFindings(repo *quarry.Repo, current, forthcoming *planparser.Plan, index map[string]quarry.ResolveResult, finder *incompleteFinder) ([]Finding, error) {
	members := ownedCreates(current, index)
	if len(members) == 0 {
		return nil, nil
	}

	var owners []string
	for _, m := range members {
		owners = append(owners, m.owner.String())
	}
	sort.Strings(owners)
	results, err := resolveTargets(repo, slices.Compact(owners))
	if err != nil {
		return nil, err
	}
	answers := resultByTarget(results)
	created := createdHeads(index, current, forthcoming)

	var findings []Finding
	for _, m := range members {
		rule := codeOf(m.owner.Lang).memberOwners
		id := m.owner.String()
		head, isCreated := created[id]
		if !isCreated {
			head, isCreated = current.Ahead.Declaration(id)
		}
		if isCreated && head != "" {
			if !rule.holdsMembers(head) {
				findings = append(findings, memberWithoutGlyph(m, fmt.Sprintf("the plan gives its owner %q the declaration `%s`", id, head), rule))
			}
			continue
		}
		if isCreated || createsOwnerElsewhere(current, created, m.owner) {
			continue
		}

		answer := answers[id]
		if declarations := append(slices.Clone(answer.Symbols), answer.Candidates...); len(declarations) > 0 {
			if !slices.ContainsFunc(declarations, func(s quarry.Symbol) bool { return rule.holdsMembers(s.Signature) }) {
				findings = append(findings, memberWithoutGlyph(m, fmt.Sprintf("its owner %q is declared as another kind of declaration", id), rule))
			}
			continue
		}
		unread, err := finder.filesFor(answer)
		if err != nil {
			return nil, err
		}
		if len(unread) == 0 {
			findings = append(findings, memberWithoutGlyph(m, fmt.Sprintf("its owner %q is not declared there, and no card creates it", id), rule))
		}
	}
	return findings, nil
}

// ownedCreates returns the members with an owner that the Create groups of plan name and index answers not_found.
// It leaves out a member whose alphabet has no rule for the owners of members.
func ownedCreates(plan *planparser.Plan, index map[string]quarry.ResolveResult) []ownedCreate {
	var members []ownedCreate
	for _, c := range plan.Cards {
		for _, g := range c.TargetGroups {
			if g.Type != planparser.CardTypeCreate {
				continue
			}
			for _, target := range g.Refs {
				if r, ok := index[target]; !ok || r.Status != quarry.StatusNotFound {
					continue
				}
				member, err := planparser.ParseRef(plan, resolveKeyFor(target))
				if err != nil || member.IsSelf() || len(member.Owner) == 0 || codeOf(member.Lang).memberOwners == nil {
					continue
				}
				last := len(member.Owner) - 1
				owner := glyph.Glyph{Lang: member.Lang, Unit: member.Unit, Owner: member.Owner[:last], Name: member.Owner[last]}
				members = append(members, ownedCreate{card: c, target: target, owner: owner})
			}
		}
	}
	return members
}

// createdHeads returns the declaration head of each symbol and file that a card of plans creates, keyed by glyph.
// The new side of a Rename pair counts as created.
// The new side of a symbol pair takes the head of a declaration that index answers for its old side.
// It takes one that gives its members glyphs when there is such a one.
// The head is empty when neither the card nor such an answer gives one.
// index holds the resolve answers keyed by the ref as the card spells it.
func createdHeads(index map[string]quarry.ResolveResult, plans ...*planparser.Plan) map[string]string {
	heads := make(map[string]string)
	for _, plan := range plans {
		for _, c := range plan.Cards {
			for _, g := range c.TargetGroups {
				if g.Type != planparser.CardTypeCreate {
					continue
				}
				for _, ref := range g.Refs {
					heads[resolveKeyFor(ref)] = ""
				}
			}
			for _, p := range c.Pairs {
				head := ""
				if planparser.IsHandleRef(p.New) {
					head = renamedHead(index[p.Old])
				}
				heads[resolveKeyFor(p.New)] = head
			}
		}
	}
	for _, plan := range plans {
		for _, c := range plan.Cards {
			for _, d := range c.Declarations {
				heads[resolveKeyFor(d.Handle)] = d.Decl
			}
		}
	}
	return heads
}

// renamedHead returns the head of a declaration that answer holds, or "" when it holds none.
// It prefers a declaration that gives its members glyphs.
func renamedHead(answer quarry.ResolveResult) string {
	declarations := append(slices.Clone(answer.Symbols), answer.Candidates...)
	if len(declarations) == 0 {
		return ""
	}
	for _, s := range declarations {
		if rule := codeOf(s.Glyph.Lang).memberOwners; rule != nil && rule.holdsMembers(s.Signature) {
			return s.Signature
		}
	}
	return declarations[0].Signature
}

// createsOwnerElsewhere reports whether owner may come with a file that created holds.
// It also reports true for an owner that another part or a dependency's plan may create for plan.
func createsOwnerElsewhere(plan *planparser.Plan, created map[string]string, owner glyph.Glyph) bool {
	if _, ok := created[owner.Unit+"#"]; ok {
		return true
	}
	if plan.Ahead.Creates(owner.String()) || plan.Ahead.CreatesPath(owner.Unit) {
		return true
	}
	return plan.Part != nil &&
		(slices.Contains(plan.Part.Paths, owner.Unit) || slices.Contains(plan.Part.Handles, planparser.NewHandle(owner.String())))
}

// memberWithoutGlyph returns the finding for m, whose owner rule does not admit for the reason why.
func memberWithoutGlyph(m ownedCreate, why string, rule *memberOwnerRule) Finding {
	return Finding{
		Check: "create-member-without-glyph",
		Card:  m.card.ID(),
		Detail: fmt.Sprintf(
			"Create target %q can never resolve: %s, and only a member of %s has a glyph; name the owner, or the file %s, in place of the member",
			m.target, why, rule.owners, m.owner.Unit,
		),
		Severity: SeverityBlocking,
	}
}
