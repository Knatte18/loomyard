// expected.go makes a board write conditional on the revision of the one entry it names.
// It also holds the refusal of a write whose revision no longer stands.

package boardengine

import (
	"fmt"
	"slices"
)

// expectedEntry is the one entry state a write is conditional on.
// An empty revision expects the board to hold no entry of slug.
type expectedEntry struct {
	slug     string
	revision string
}

// StaleEntryError refuses a write because the entry it names is not in the state the writer expected.
// Nothing was written.
type StaleEntryError struct {
	Slug string
	// Fresh is the entry as the board holds it now.
	// It is nil when the entry was removed, and for a project, which has no entry view.
	Fresh *ViewEntry

	removed        bool
	expectedAbsent bool
}

// Error implements error, naming the entry and the way forward.
func (e *StaleEntryError) Error() string {
	switch {
	case e.removed:
		return fmt.Sprintf("entry %q was removed since the page read it, so nothing was written: way forward: reload the board and act on what it holds now", e.Slug)
	case e.expectedAbsent:
		return fmt.Sprintf("entry %q already exists, so nothing was written: way forward: pick another slug, or edit the existing entry", e.Slug)
	}
	return fmt.Sprintf("entry %q changed since the page read it, so nothing was written: way forward: compare the fresh entry and send the edit again", e.Slug)
}

// Expecting returns a copy of the board whose locked writes go through only while the entry slug still has revision.
// An empty revision lets a write through only while the board holds no entry of slug, as a create needs.
// A refused write returns a *StaleEntryError.
// Only that one entry is checked, so a change the write makes to another entry as a side effect is not.
// A landing's pushed status write ignores the expectation, and the receiver is not changed.
func (b *Board) Expecting(slug, revision string) *Board {
	expecting := *b
	expecting.expected = &expectedEntry{slug: slug, revision: revision}
	return &expecting
}

// checkExpected judges the board's expectation against loaded, the entries as a write starts from them.
// A board with no expectation passes.
func (b *Board) checkExpected(loaded []Task, primeOwner string) error {
	if b.expected == nil {
		return nil
	}
	slug, revision := b.expected.slug, b.expected.revision
	index := slices.IndexFunc(loaded, func(t Task) bool { return t.Slug == slug })
	if index < 0 {
		if revision == "" {
			return nil
		}
		return &StaleEntryError{Slug: slug, removed: true}
	}
	if revision != "" {
		current, err := EntryRevision(loaded[index])
		if err != nil {
			return err
		}
		if current == revision {
			return nil
		}
	}
	view, err := buildView(loaded, withMissingRecordsUndiscussed(b.boardPath, loaded), primeOwner, b.out, b.now())
	if err != nil {
		return err
	}
	stale := &StaleEntryError{Slug: slug, expectedAbsent: revision == ""}
	if found := slices.IndexFunc(view.Entries, func(e ViewEntry) bool { return e.Slug == slug }); found >= 0 {
		stale.Fresh = &view.Entries[found]
	}
	return stale
}
