// ahead.go holds the ahead scope: what the plans of a run's unlanded dependencies create.
// What the scope creates counts as present for a plan written ahead of those dependencies.

package planparser

import (
	"maps"
	"slices"
)

// AheadScope is what the plans of unlanded dependencies create, for a plan written ahead of them.
// A nil scope creates nothing.
type AheadScope struct {
	// Refs are the glyphs the plans create: each glyph-shaped Create target and Rename pair's New side.
	// A `plan:` handle is read as the glyph it names.
	Refs []string
	// Paths are the worktree-relative paths the plans create: each created file, and the unit of each created Go member.
	Paths []string
	// Declarations maps the glyph each Create declaration's handle names to that declaration's head,
	// so a plan can rename a member the scope creates.
	Declarations map[string]string
}

// AheadCreates returns the scope of what plans create, each ref read in its own plan's alphabet.
// It reads each Create target, each Create declaration and each Rename pair's New side.
// It reads nothing a plan only edits or uses.
func AheadCreates(plans []*Plan) *AheadScope {
	refs := make(map[string]bool)
	paths := make(map[string]bool)
	declarations := make(map[string]string)
	for _, plan := range plans {
		add := func(raw string) {
			if body, ok := HandleBody(raw); ok {
				raw = body
			}
			if mapped, ok := diskPathForRef(plan, raw); ok {
				paths[mapped] = true
			}
			parsed, err := ParseRef(plan, raw)
			if err != nil {
				return
			}
			refs[raw] = true
			if unit, ok := parsed.UnitPath(); ok {
				paths[unit] = true
			}
		}
		for _, c := range plan.Cards {
			for _, g := range c.TargetGroups {
				switch g.Type {
				case CardTypeCreate:
					for _, ref := range g.Refs {
						add(ref)
					}
				case CardTypeRename:
					for _, pair := range g.Pairs {
						add(pair.New)
					}
				}
			}
			for _, d := range c.Declarations {
				body, _ := HandleBody(d.Handle)
				if _, err := ParseRef(plan, body); err == nil {
					declarations[body] = d.Decl
				}
			}
		}
	}
	return &AheadScope{Refs: slices.Sorted(maps.Keys(refs)), Paths: slices.Sorted(maps.Keys(paths)), Declarations: declarations}
}

// Declaration returns the declaration head the scope's plans give the member ref names, and whether they give one.
func (s *AheadScope) Declaration(ref string) (string, bool) {
	if s == nil {
		return "", false
	}
	head, ok := s.Declarations[ref]
	return head, ok
}

// CreatesPath reports whether the scope creates the worktree-relative path p.
func (s *AheadScope) CreatesPath(p string) bool {
	return s != nil && slices.Contains(s.Paths, p)
}

// Creates reports whether the scope creates what ref names: one of its glyphs, or one of its paths named by a self glyph.
func (s *AheadScope) Creates(ref string) bool {
	if s == nil {
		return false
	}
	if slices.Contains(s.Refs, ref) {
		return true
	}
	entryPath, ok := PathEntryPath(ref)
	return ok && slices.Contains(s.Paths, entryPath)
}
