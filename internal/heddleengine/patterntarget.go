// patterntarget.go holds the pattern-file target: the repository's PATTERN entries kept in the store.
// It holds their validation, their render into one file, and the store edits that import and change them.

package heddleengine

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pattern"
)

// PatternFileTarget is the file target rendered into PatternLocalFile, one entry per PATTERN entry.
const PatternFileTarget = "pattern-file"

// PatternLocalFile is the anchor-relative file the pattern-file target renders into:
// the repository's PATTERN rules, read beside a committed PATTERN.md.
const PatternLocalFile = pattern.LocalFileName

// patternOrderStep is the distance between the render orders given to PATTERN entries.
// It leaves room to place an entry between two others.
const patternOrderStep = 10

// PatternChange is one declared change of a PATTERN entry.
// Rule is the entry's new rule text, unused when Remove drops the entry.
type PatternChange struct {
	ID     string
	Rule   string
	Remove bool
}

// patternSlug returns the slug of the store entry that holds the PATTERN entry id.
func patternSlug(id string) string { return strings.ToLower(id) }

// validatePatternEntry refuses an entry aimed at the pattern-file target that the target cannot render.
// The target must stand alone, the text must be one PATTERN entry, and the slug must be its lower-cased ID.
func validatePatternEntry(e Entry) error {
	if !slices.Contains(e.Targets, PatternFileTarget) {
		return nil
	}
	if len(e.Targets) > 1 {
		return fmt.Errorf("entry %q names %s beside another target; way forward: aim a PATTERN entry at %s alone", e.Slug, PatternFileTarget, PatternFileTarget)
	}
	parsed, err := pattern.ParseLocalEntry(e.Text)
	if err != nil {
		return fmt.Errorf("entry %q: %w", e.Slug, err)
	}
	if want := patternSlug(parsed.ID); e.Slug != want {
		return fmt.Errorf("entry %q holds %s; way forward: use the slug %s", e.Slug, parsed.ID, want)
	}
	return nil
}

// checkPatternOverviewSize refuses entries whose PATTERN overview is over the cap every PATTERN overview answers to.
func checkPatternOverviewSize(entries []Entry) error {
	store := Store{Entries: entries}
	if size := len(pattern.LocalOverview(store.patternEntries())); size > pattern.MaxOverviewBytes {
		return fmt.Errorf("the overview of the PATTERN entries would be %d bytes, over the %d cap; way forward: move rule detail into the entries' backgrounds", size, pattern.MaxOverviewBytes)
	}
	return nil
}

// patternEntries returns the store's PATTERN entries in render order, leaving out one whose text does not parse.
func (s Store) patternEntries() []pattern.LocalEntry {
	var parsed []pattern.LocalEntry
	for _, entry := range s.Ordered() {
		parsed = appendPatternEntry(parsed, entry)
	}
	return parsed
}

// appendPatternEntry appends the PATTERN entry that entry holds to parsed.
// An entry aimed elsewhere adds nothing, and so does one whose text does not parse, which is logged.
func appendPatternEntry(parsed []pattern.LocalEntry, entry Entry) []pattern.LocalEntry {
	if !slices.Contains(entry.Targets, PatternFileTarget) {
		return parsed
	}
	local, err := pattern.ParseLocalEntry(entry.Text)
	if err != nil {
		logger.Warn("heddleengine: a PATTERN entry does not parse and is left out", "slug", entry.Slug, "error", err)
		return parsed
	}
	return append(parsed, local)
}

// patternFileText builds the text of the pattern-file target from the layered entries that name it.
// It reports false when none does.
func patternFileText(entries []LayeredEntry) (text string, held bool) {
	var parsed []pattern.LocalEntry
	for _, entry := range entries {
		parsed = appendPatternEntry(parsed, entry.Entry)
	}
	if len(parsed) == 0 {
		return "", false
	}
	return Marker + "\n\n" + pattern.RenderLocal(parsed), true
}

// slugHeldByAnotherEntryError refuses PATTERN entry id, whose slug the store gives to an entry of another target.
func slugHeldByAnotherEntryError(slug, id string) error {
	return fmt.Errorf("entry %q is no PATTERN entry and holds the slug of %s; way forward: remove it with `lym heddle remove %s`, or set it again under another slug", slug, id, slug)
}

// ImportPatternEntries stores each of entries as a PATTERN entry, in their order.
// An entry the store already holds takes the imported text and place.
// An imported slug held by an entry aimed at no PATTERN target refuses the whole import.
func (s *Store) ImportPatternEntries(entries []pattern.LocalEntry) error {
	for _, entry := range entries {
		if held, found := s.Get(patternSlug(entry.ID)); found && !slices.Contains(held.Targets, PatternFileTarget) {
			return slugHeldByAnotherEntryError(held.Slug, entry.ID)
		}
	}
	for i, entry := range entries {
		text, order := entry.Text(), (i+1)*patternOrderStep
		if err := s.Set(patternSlug(entry.ID), Patch{Text: &text, Order: &order, Targets: []string{PatternFileTarget}}); err != nil {
			return err
		}
	}
	return nil
}

// ApplyPatternChanges applies a task's declared PATTERN changes to the store's PATTERN entries.
// It reports whether the store changed, so a repeated call reports false.
// A changed entry keeps its topic and background.
// An entry the store does not hold belongs to the committed form and is passed over.
// The exception is a repository with no committed form, as committed says, whose store holds PATTERN entries:
// there the entry is added after them.
// An entry aimed at no PATTERN target is no PATTERN entry.
// A change for its slug is passed over where it removes, or where the store would pass any change over.
// A change that would add an entry over it is refused.
func (s *Store) ApplyPatternChanges(changes []PatternChange, committed bool) (changed bool, err error) {
	adds := !committed && len(s.patternEntries()) > 0
	for _, change := range changes {
		slug := patternSlug(change.ID)
		held, found := s.Get(slug)
		if found && !slices.Contains(held.Targets, PatternFileTarget) {
			if change.Remove || !adds {
				continue
			}
			return false, slugHeldByAnotherEntryError(slug, change.ID)
		}
		switch {
		case !found && (change.Remove || !adds):
			continue
		case change.Remove:
			if err := s.Remove(slug); err != nil {
				return false, err
			}
			changed = true
			continue
		}
		local := pattern.LocalEntry{ID: change.ID}
		patch := Patch{}
		if found {
			if local, err = pattern.ParseLocalEntry(held.Text); err != nil {
				return false, fmt.Errorf("entry %q: %w", slug, err)
			}
		} else {
			order := s.lastPatternOrder() + patternOrderStep
			patch.Order, patch.Targets = &order, []string{PatternFileTarget}
		}
		updated := local.WithRule(change.Rule)
		if found && updated == local {
			continue
		}
		text := updated.Text()
		patch.Text = &text
		if err := s.Set(slug, patch); err != nil {
			return false, err
		}
		changed = true
	}
	return changed, nil
}

// lastPatternOrder returns the highest render order of the store's PATTERN entries.
func (s Store) lastPatternOrder() int {
	last := 0
	for _, entry := range s.Entries {
		if slices.Contains(entry.Targets, PatternFileTarget) {
			last = max(last, entry.Order)
		}
	}
	return last
}
