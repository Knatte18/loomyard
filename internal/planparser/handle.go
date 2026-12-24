// handle.go implements the `plan:` handle grammar and indexes which cards claim and reference each handle.
// A handle has nothing real to point at, unlike a glyph, and no glyph resolver ever sees it,
// so the planner may safely invent its draft spelling, as it may not a real glyph's.

package planparser

import "strings"

// HandlePrefix is the literal prefix that marks a ref as a `plan:` handle.
const HandlePrefix = "plan:"

// splitHandleDeclaration splits payload, the raw, unstripped text of a "**Create:**" sub-bullet, into its two fields,
// given the declaration grammar “ `plan:<draft-handle>` -> `<declaration head>` “.
// ok is false for a payload of any other shape,
// such as a plain Rename-style pair, whose left-hand token does not carry HandlePrefix.
func splitHandleDeclaration(payload string) (handle, decl string, ok bool) {
	m := moveLineRe.FindStringSubmatch(payload)
	if m == nil {
		return "", "", false
	}
	if !strings.HasPrefix(m[1], HandlePrefix) {
		return "", "", false
	}
	return m[1], m[2], true
}

// handleUnit returns the substring of handle left of the first "#" following HandlePrefix, and whether one was found.
// A handle is loomyard's own token, not a glyph.
func handleUnit(handle string) (string, bool) {
	rest := strings.TrimPrefix(handle, HandlePrefix)
	idx := strings.Index(rest, "#")
	if idx == -1 {
		return "", false
	}
	return rest[:idx], true
}

// HandleUnit returns the substring of handle left of the first "#" following HandlePrefix, and whether one was found.
// A handle is loomyard's own token, not a glyph.
func HandleUnit(handle string) (string, bool) {
	return handleUnit(handle)
}

// IsHandleRef reports whether raw is a "plan:" handle, that is, starts with HandlePrefix.
func IsHandleRef(raw string) bool {
	return strings.HasPrefix(raw, HandlePrefix)
}

// HandleBody returns the substring of raw after HandlePrefix, and true when IsHandleRef(raw).
// It reports ("", false) for a raw that is not handle-shaped at all.
func HandleBody(raw string) (string, bool) {
	if !IsHandleRef(raw) {
		return "", false
	}
	return strings.TrimPrefix(raw, HandlePrefix), true
}

// NewHandle builds a draft "plan:" handle over glyphID.
// It is the one sanctioned handle construction, so never concatenate HandlePrefix onto a glyph-shaped body by hand.
func NewHandle(glyphID string) string {
	return HandlePrefix + glyphID
}

// OwnedHandles returns every plan: handle a card's own Declarations and Rename pairs declare, in body order.
// They are a Create declaration's own Handle, plus any Rename pair whose New side is still handle-shaped.
// A file-rename pair's New side is already a self glyph, never a handle, so it is not among them.
func OwnedHandles(c Card) []string {
	handles := make([]string, 0, len(c.Declarations)+len(c.Pairs))
	for _, d := range c.Declarations {
		handles = append(handles, d.Handle)
	}
	for _, p := range c.Pairs {
		if IsHandleRef(p.New) {
			handles = append(handles, p.New)
		}
	}
	return handles
}

// HandleMember returns the member-name portion of a plan: handle — the substring after its first "#" —
// and whether one was found.
// A handle is loomyard's own token, not a glyph.
func HandleMember(handle string) (string, bool) {
	idx := strings.Index(handle, "#")
	if idx == -1 {
		return "", false
	}
	return handle[idx+1:], true
}

// HandleIdentifier returns the bare declared identifier a plan: handle's member half names:
// its last dot-separated component.
// A member is "Name" for a free declaration and "Owner.Name" for a method,
// and only the Name half ever appears in a declaration head:
// a method's owner is carried by its receiver clause, not by its identifier.
// Never substitute the qualified form into a signature, since a declaration head can never legally carry it.
// It reports false for a handle carrying no member at all, or one whose member (or final dot-segment) is empty.
// A handle is loomyard's own token, not a glyph.
func HandleIdentifier(handle string) (string, bool) {
	member, ok := HandleMember(handle)
	if !ok || member == "" {
		return "", false
	}
	if idx := strings.LastIndex(member, "."); idx != -1 {
		member = member[idx+1:]
	}
	if member == "" {
		return "", false
	}
	return member, true
}

// handleClaim is one card's claim on one handle: which card makes it, and which of the plan
// format's two handle-declaring sources it came from.
type handleClaim struct {
	// card is the "N-<slug>" identity of the claiming card.
	card string
	// fromRename reports whether the claim is a Rename pair's own handle-shaped New side rather
	// than a Create sub-bullet's declaration.
	fromRename bool
}

// handleClaims maps every handle some card claims to every claim on it, in card order,
// declarations before Rename pairs within one card, one entry per claim rather than per card.
//
// The plan format has two sources that bring a handle into existence,
// a Create sub-bullet's declaration and a Rename pair's own to-side,
// and both are equally a claim on that handle's spelling.
func handleClaims(plan *Plan) map[string][]handleClaim {
	claims := make(map[string][]handleClaim)
	for _, c := range plan.Cards {
		id := cardID(c)
		for _, d := range c.Declarations {
			claims[d.Handle] = append(claims[d.Handle], handleClaim{card: id})
		}
		for _, p := range c.Pairs {
			if _, disp := lookup(gateHandleClaims, p.New); disp != dispKeep {
				continue
			}
			claims[p.New] = append(claims[p.New], handleClaim{card: id, fromRename: true})
		}
	}
	return claims
}

// fileUnitRuleApplies reports whether the file-unit rule of the handle-malformed check binds a handle carrying claims.
//
// It does not bind a handle claimed only as a Rename pair's to-side, because such a handle's unit half is never read:
// canonicalization takes the unit from the old side,
// so that a draft misspelling the unit is corrected rather than propagated.
//
// A handle with no claim at all keeps the rule: it is already reported as dangling,
// nothing says which source was intended, and the extra diagnostic can only help.
func fileUnitRuleApplies(claims []handleClaim) bool {
	if len(claims) == 0 {
		return true
	}
	for _, cl := range claims {
		if !cl.fromRename {
			return true
		}
	}
	return false
}

// referencedHandles maps every handle appearing in some card's Targets or Uses to every card ID
// referencing it, in card order.
// A Rename group's to-side handle is included, since it is one of the card's Targets.
func referencedHandles(plan *Plan) map[string][]string {
	referenced := make(map[string][]string)
	for _, c := range plan.Cards {
		for _, fields := range [][]string{c.Targets, c.Uses} {
			for _, r := range fields {
				if _, disp := lookup(gateReferencedHandles, r); disp != dispKeep {
					continue
				}
				referenced[r] = append(referenced[r], cardID(c))
			}
		}
	}
	return referenced
}
