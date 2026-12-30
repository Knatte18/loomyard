// scope.go implements ScopeGuard, which reports symbols and files touched outside a completed batch's own targets.
// The report is informational:
// plan-predicted impact is frequently incomplete, so a deviation alone never fails a batch.

package planglyph

import (
	"fmt"
	pathpkg "path"
	"slices"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/glyph"
	"github.com/Knatte18/quarry/quarry"
)

// targetGlyphUnion returns the union of cards' own flat Targets, for exact matching.
//
// A plan: handle contributes the expected glyph it stands for rather than its literal handle text,
// because the symbol a card creates is reported by its bare glyph.
func targetGlyphUnion(cards []planparser.Card) map[string]bool {
	union := make(map[string]bool)
	for _, c := range cards {
		for _, t := range c.Targets {
			union[resolveKeyFor(t)] = true
		}
	}
	return union
}

// ScopeGuard compares delta's Renamed, Created, Deleted and Modified symbol IDs
// against the union of cards' own target glyphs.
// It returns one informational finding per symbol touched outside that union, check ID scope-outside-plan,
// naming the symbol and the file it lives in.
// The finding's File is that file.
//
// plan supplies the alphabet each target is read in,
// so under csharp a member glyph covers only its own symbol and a namespace self glyph covers no file.
// A file target covers every symbol in that file,
// a package target every symbol in a file directly in its directory,
// and a member target only that member.
// A symbol with several files is covered only when every one is.
// A Python unit is no path, so under python a self glyph covers by the symbol's own glyph instead.
// A module self glyph covers every symbol of that module.
// A package self glyph covers every symbol of a module directly in that package.
// It also covers a direct subpackage's own `__init__.py`, never a module inside a subpackage.
// A renamed symbol is covered when each of its old and new sides is, by its file or by its glyph's unit.
// A type around a targeted member is left out when a member's change explains its own:
// its head is as it was, or it is a part of a partial type.
// That holds for the languages whose types hold their members, and each other changed member is judged by itself.
// A change to a part of such a type that has no glyph of its own goes unreported beside a changed member.
//
// It also reports, at file level, each entry of delta.Files that no symbol of the delta lives in.
// A left-out type does not count as such a symbol.
// This holds for every disposition, and a file that some card target covers is not reported.
// A target covers a path when its file equals the path or its package directory equals the path's own directory.
// A Python module or package self glyph names no path, so it covers no such file.
// The bound is file-granular: a symbol-less change in a target's file or package directory passes,
// and every other one is reported, a file in a subdirectory of a target's package included.
// A file that carries an out-of-target symbol yields that symbol's finding alone.
//
// It stays informational, never blocking, for two reasons that must both survive:
// plan-predicted impact is frequently incomplete, so deviation alone never fails a batch;
// and when the diff itself failed, this guard is allowed to degrade,
// since an unavailable diff costs visibility, not correctness.
// A zero-value delta is indistinguishable from a real empty one, so that degradation is the caller's own responsibility.
func ScopeGuard(plan *planparser.Plan, cards []planparser.Card, delta quarry.GitDeltaAnswer) []Finding {
	union := targetGlyphUnion(cards)
	aroundTargets := typesAround(plan, union)
	aroundChanges := typesAround(plan, changedIDs(delta))
	explained := func(id string) bool { return aroundTargets[id] && aroundChanges[id] }

	var findings []Finding
	seen := make(map[string]bool)
	report := func(id, file string, files, ids []string) {
		if union[id] || seen[id] || symbolFilesCovered(plan, cards, files) || selfGlyphsHold(plan, cards, ids) {
			return
		}
		seen[id] = true
		findings = append(findings, Finding{
			Check:    "scope-outside-plan",
			Detail:   fmt.Sprintf("symbol %q in file %q was touched outside the completed batch's own target glyphs", id, file),
			Severity: SeverityInformational,
			File:     file,
		})
	}

	// quarry leaves an exact pair's symbols out of Created and Deleted entirely,
	// so only Renamed shows a rename of a symbol outside the batch's declared targets.
	// A pair is in scope when EITHER endpoint is a declared target:
	// the card that declared the old symbol is the card doing the renaming,
	// and a card that declared the new one asked for it.
	// A pair is in scope too when each side is covered on its own, whether by its file or by its glyph's unit.
	sideCovered := func(side quarry.Symbol) bool {
		return symbolFilesCovered(plan, cards, []string{side.File}) || selfGlyphsHold(plan, cards, []string{side.ID})
	}
	for _, rp := range delta.Renamed {
		if union[rp.From.ID] || union[rp.To.ID] || sideCovered(rp.From) && sideCovered(rp.To) {
			continue
		}
		report(rp.To.ID, rp.To.File, []string{rp.From.File, rp.To.File}, []string{rp.From.ID, rp.To.ID})
	}
	// The delta compares changed files only,
	// so a part added in a new file or removed with its file reads as the whole partial type created or deleted.
	leftOut := make(map[string]bool)
	for _, s := range slices.Concat(delta.Created, delta.Deleted) {
		if s.Partial && explained(s.ID) {
			leftOut[s.ID] = true
			continue
		}
		report(s.ID, s.File, []string{s.File}, []string{s.ID})
	}
	for _, m := range delta.Modified {
		if explained(m.ID) && keepsHead(m) {
			leftOut[m.ID] = true
			continue
		}
		file := ""
		if len(m.After) > 0 {
			file = m.After[0].File
		} else if len(m.Before) > 0 {
			file = m.Before[0].File
		}
		var files []string
		for _, s := range m.Before {
			files = append(files, s.File)
		}
		for _, s := range m.After {
			files = append(files, s.File)
		}
		report(m.ID, file, files, []string{m.ID})
	}

	symbolFiles := filesWithSymbols(delta, leftOut)
	for _, f := range delta.Files {
		if symbolFiles[f.Path] || targetsCover(plan, cards, f.Path) {
			continue
		}
		findings = append(findings, Finding{
			Check:    "scope-outside-plan",
			Detail:   fmt.Sprintf("file %q was changed outside the completed batch's own targets, and no symbol of the delta is reported for it", f.Path),
			Severity: SeverityInformational,
			File:     f.Path,
		})
	}

	return findings
}

// typesAround returns the ids of the types that hold the members ids names, nested types' outer types included.
// It holds none for a member of a language whose types do not hold all their members.
func typesAround(plan *planparser.Plan, ids map[string]bool) map[string]bool {
	around := make(map[string]bool)
	for id := range ids {
		readings, err := planparser.RefReadings(plan, id)
		if err != nil {
			continue // A path or a ref no language of the plan reads is no member.
		}
		for _, g := range readings {
			if !codeOf(g.Lang).typesHoldMembers {
				continue
			}
			for i, name := range g.Owner {
				around[glyph.Glyph{Lang: g.Lang, Unit: g.Unit, Owner: g.Owner[:i], Name: name}.String()] = true
			}
		}
	}
	return around
}

// changedIDs returns the id of every symbol delta holds, both sides of a renamed one included.
func changedIDs(delta quarry.GitDeltaAnswer) map[string]bool {
	ids := make(map[string]bool)
	for _, s := range slices.Concat(delta.Created, delta.Deleted) {
		ids[s.ID] = true
	}
	for _, m := range delta.Modified {
		ids[m.ID] = true
	}
	for _, rp := range delta.Renamed {
		ids[rp.From.ID], ids[rp.To.ID] = true, true
	}
	return ids
}

// keepsHead reports whether the modified type m changed in its body alone.
// A partial type that gained or lost a part counts too.
func keepsHead(m quarry.ModifiedSymbol) bool {
	if len(m.Before) != len(m.After) {
		return !slices.ContainsFunc(m.After, func(s quarry.Symbol) bool { return !s.Partial })
	}
	return !slices.ContainsFunc(m.Changed, func(changed quarry.ChangedDimension) bool { return changed != quarry.ChangedBody })
}

// filesWithSymbols returns the files delta gives at least one symbol for,
// either side of a modified or renamed symbol included.
// A created, deleted or modified symbol whose ID is in leftOut gives none.
func filesWithSymbols(delta quarry.GitDeltaAnswer, leftOut map[string]bool) map[string]bool {
	files := make(map[string]bool)
	for _, s := range slices.Concat(delta.Created, delta.Deleted) {
		if !leftOut[s.ID] {
			files[s.File] = true
		}
	}
	for _, m := range delta.Modified {
		if leftOut[m.ID] {
			continue
		}
		for _, s := range m.Before {
			files[s.File] = true
		}
		for _, s := range m.After {
			files[s.File] = true
		}
	}
	for _, rp := range delta.Renamed {
		files[rp.From.File] = true
		files[rp.To.File] = true
	}
	return files
}

// symbolFilesCovered reports whether every path in files is covered by some non-member target of cards.
// A member glyph or member `plan:` handle never covers, so it does not extend to its package's other members.
// A file scope covers a path equal to it,
// and a directory scope covers a path directly in that directory, never one in a subdirectory.
// An empty files covers nothing.
func symbolFilesCovered(plan *planparser.Plan, cards []planparser.Card, files []string) bool {
	if len(files) == 0 {
		return false
	}
	for _, file := range files {
		covered := false
		for _, c := range cards {
			for _, t := range c.Targets {
				if _, isMember := planparser.RefMember(plan, t); isMember {
					continue
				}
				scope, isFile, ok := planparser.RefScope(plan, t)
				if !ok {
					continue
				}
				if isFile && scope == file || !isFile && scope == pathpkg.Dir(file) {
					covered = true
				}
			}
		}
		if !covered {
			return false
		}
	}
	return true
}

// selfGlyphsHold reports whether every id in ids is held, through its unit alone, by some self glyph target of cards.
// Whether a unit holds a member is the target's alphabet's call;
// an alphabet whose units are paths leaves every id to the file scopes.
// A target or an id that several languages of the plan can read counts under each of them.
// An id that parses as no glyph of any language of the plan is held by none,
// and an empty ids holds nothing.
func selfGlyphsHold(plan *planparser.Plan, cards []planparser.Card, ids []string) bool {
	if len(ids) == 0 || !plan.GlyphLanguage() {
		return false
	}
	var selves []glyph.Glyph
	for _, c := range cards {
		for _, t := range c.Targets {
			readings, err := planparser.RefReadings(plan, resolveKeyFor(t))
			if err != nil {
				continue
			}
			for _, g := range readings {
				if g.IsSelf() {
					selves = append(selves, g)
				}
			}
		}
	}
	held := func(member glyph.Glyph) bool {
		return !member.IsSelf() && slices.ContainsFunc(selves, func(self glyph.Glyph) bool {
			return self.Lang == member.Lang && codeOf(self.Lang).selfGlyphHolds(self, member)
		})
	}
	for _, id := range ids {
		members, err := planparser.RefReadings(plan, id)
		if err != nil || !slices.ContainsFunc(members, held) {
			return false
		}
	}
	return true
}

// targetsCover reports whether some target of cards covers path:
// a file scope equal to path, or a package directory scope equal to the directory path lives in.
func targetsCover(plan *planparser.Plan, cards []planparser.Card, path string) bool {
	dir := pathpkg.Dir(path)
	for _, c := range cards {
		for _, t := range c.Targets {
			scope, isFile, ok := planparser.RefScope(plan, t)
			if !ok {
				continue
			}
			if isFile && scope == path || !isFile && scope == dir {
				return true
			}
		}
	}
	return false
}
