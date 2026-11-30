// ahead.go holds the ahead scope: what the plans of a run's unlanded dependencies create,
// which the checks of a plan written ahead of those dependencies read as present.

package planparser

import (
	"maps"
	"slices"
)

// AheadScope is what the plans of unlanded dependencies create, for a plan written ahead of them.
// A nil scope creates nothing.
type AheadScope struct {
	// Refs are the glyphs the plans create: each glyph-shaped Create target and Rename pair's New side,
	// a `plan:` handle read as the glyph it names.
	Refs []string
	// Paths are the worktree-relative paths the plans create: each created file, and the unit of each created Go member.
	Paths []string
}

// AheadCreates returns the scope of what plans create, each ref read in its own plan's alphabet.
// It reads each Create target and each Rename pair's New side, and nothing a plan only edits or uses.
func AheadCreates(plans []*Plan) *AheadScope {
	refs := make(map[string]bool)
	paths := make(map[string]bool)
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
		}
	}
	return &AheadScope{Refs: slices.Sorted(maps.Keys(refs)), Paths: slices.Sorted(maps.Keys(paths))}
}

// CreatesPath reports whether the scope creates the worktree-relative path p.
func (s *AheadScope) CreatesPath(p string) bool {
	return s != nil && slices.Contains(s.Paths, p)
}

// Creates reports whether the scope creates what ref names: one of its glyphs, or a path one of its self glyphs or paths names.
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
