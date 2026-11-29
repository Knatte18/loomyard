// expected.go refuses a write whose expected entry revision no longer matches the entry the board holds.

package boardengine

import (
	"fmt"
	"slices"
)

// expectedEntry is the entry a write expects to find: its slug and revision.
// An empty revision means the write expects no entry of that slug.
type expectedEntry struct {
	slug     string
	revision string
}

// StaleEntryError refuses a write because the entry it names is not as the writer read it.
// Nothing was written.
type StaleEntryError struct {
	Slug string
	// Fresh is the entry as the board holds it now.
	// It is nil when the board holds no entry of the slug, and when the entry it holds is a project.
	Fresh *ViewEntry
	// removed marks an expected entry the board no longer holds, and exists one a create found already there.
	removed bool
	exists  bool
}

// Error implements error, naming the entry, why the write was refused and the way forward.
func (e *StaleEntryError) Error() string {
	switch {
	case e.removed:
		return fmt.Sprintf("entry %q was removed since the page read it, so nothing was written: way forward: reload the board and act on what it holds now", e.Slug)
	case e.exists:
		return fmt.Sprintf("entry %q already exists, so nothing was written: way forward: pick another slug, or edit the existing entry", e.Slug)
	default:
		return fmt.Sprintf("entry %q changed since the page read it, so nothing was written: way forward: compare the fresh entry and send the edit again", e.Slug)
	}
}

// Expecting returns a copy of the board that expects the entry slug names to still have revision.
// A write through the copy is refused with a *StaleEntryError when the entry does not.
// An empty revision expects no entry of that slug, as a create does.
// Only the named entry is checked, not another entry the same write changes.
// The receiver is not changed.
func (b *Board) Expecting(slug, revision string) *Board {
	expecting := *b
	expecting.expected = &expectedEntry{slug: slug, revision: revision}
	return &expecting
}

// checkExpected returns a *StaleEntryError when the loaded store does not hold the entry the board expects.
// A board that expects nothing passes.
func (b *Board) checkExpected(store *Store) error {
	if b.expected == nil {
		return nil
	}
	slug, revision := b.expected.slug, b.expected.revision
	tasks := store.Tasks()
	at := slices.IndexFunc(tasks, func(t Task) bool { return t.Slug == slug })
	if at < 0 {
		if revision == "" {
			return nil
		}
		return &StaleEntryError{Slug: slug, removed: true}
	}
	current, err := EntryRevision(tasks[at])
	if err != nil {
		return err
	}
	if revision == current {
		return nil
	}

	view, err := buildView(tasks, withMissingRecordsUndiscussed(b.boardPath, tasks), store.primeOwner, b.out, b.now())
	if err != nil {
		return err
	}
	stale := &StaleEntryError{Slug: slug, exists: revision == ""}
	if i := slices.IndexFunc(view.Entries, func(entry ViewEntry) bool { return entry.Slug == slug }); i >= 0 {
		stale.Fresh = &view.Entries[i]
	}
	return stale
}
