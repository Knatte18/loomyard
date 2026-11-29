// expect.go implements a write that states the entry revision it read, and the refusal of a stale one.

package boardengine

import (
	"fmt"
	"slices"
)

// expectedEntry is the one entry a write expects to find: its slug at revision, or no entry when revision is empty.
type expectedEntry struct {
	slug     string
	revision string
}

// StaleEntryError refuses a write whose expected entry is not what the board holds, with nothing written.
type StaleEntryError struct {
	Slug string
	// Expected is the revision the write stated, empty for a write that expected no entry of Slug.
	Expected string
	// Removed reports that the board holds no entry of Slug any more.
	Removed bool
	// Fresh is the entry as the board holds it now; nil for a removed entry and for a project.
	Fresh *ViewEntry
}

// Error implements error, naming the way forward.
func (e *StaleEntryError) Error() string {
	switch {
	case e.Removed:
		return fmt.Sprintf("entry %q was removed since the page read it, so nothing was written: way forward: reload the board and act on what it holds now", e.Slug)
	case e.Expected == "":
		return fmt.Sprintf("entry %q already exists, so nothing was written: way forward: pick another slug, or edit the existing entry", e.Slug)
	}
	return fmt.Sprintf("entry %q changed since the page read it, so nothing was written: way forward: compare the fresh entry and send the edit again", e.Slug)
}

// Expecting returns a copy of the board whose writes check one entry under the board lock.
// A write is refused with a *StaleEntryError unless the entry slug stands at revision.
// An empty revision expects no entry of slug, as a create does.
// Only the named entry is checked, not another the write changes beside it.
func (b *Board) Expecting(slug, revision string) *Board {
	expecting := *b
	expecting.expected = &expectedEntry{slug: slug, revision: revision}
	return &expecting
}

// checkExpected judges the loaded entries of store against the entry the board's writes expect.
func (b *Board) checkExpected(store *Store) error {
	if b.expected == nil {
		return nil
	}
	slug, revision := b.expected.slug, b.expected.revision
	tasks := store.Tasks()
	index := slices.IndexFunc(tasks, func(t Task) bool { return t.Slug == slug })
	if index < 0 {
		if revision == "" {
			return nil
		}
		return &StaleEntryError{Slug: slug, Expected: revision, Removed: true}
	}
	if revision != "" {
		current, err := EntryRevision(tasks[index])
		if err != nil {
			return err
		}
		if current == revision {
			return nil
		}
	}
	view, err := buildView(tasks, withMissingRecordsUndiscussed(b.boardPath, tasks), store.primeOwner, b.out, b.now())
	if err != nil {
		return err
	}
	stale := &StaleEntryError{Slug: slug, Expected: revision}
	if i := slices.IndexFunc(view.Entries, func(entry ViewEntry) bool { return entry.Slug == slug }); i >= 0 {
		stale.Fresh = &view.Entries[i]
	}
	return stale
}
