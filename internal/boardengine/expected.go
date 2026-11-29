// expected.go holds the write section's check of an expected entry revision.
// Board.Expecting names one entry and the revision a write expects it to hold.
// StaleEntryError is the refusal of a write whose entry is stale or absent.

package boardengine

import (
	"fmt"
	"slices"
)

// expectation is the entry a Board.Expecting copy checks and the revision the write expects it to hold.
// An empty revision expects no entry of that slug.
type expectation struct {
	slug     string
	revision string
}

// Message formats of a StaleEntryError, each taking the entry's slug.
const (
	staleRemovedFormat = `entry "%s" was removed since the page read it, so nothing was written: way forward: reload the board and act on what it holds now`
	staleChangedFormat = `entry "%s" changed since the page read it, so nothing was written: way forward: compare the fresh entry and send the edit again`
	staleExistsFormat  = `entry "%s" already exists, so nothing was written: way forward: pick another slug, or edit the existing entry`
)

// StaleEntryError refuses a write whose expected entry revision no longer holds, or whose entry is gone.
// Fresh is the entry as the board now holds it, and it is nil when the entry was removed.
type StaleEntryError struct {
	Fresh   *ViewEntry
	message string
}

// Error returns the refusal's message, which ends in its way forward.
func (e *StaleEntryError) Error() string {
	return e.message
}

// NewStaleEntryError returns the refusal of a write on the entry slug whose expected revision no longer holds.
// fresh is the entry as the board now holds it, and a nil fresh means the entry was removed.
func NewStaleEntryError(slug string, fresh *ViewEntry) *StaleEntryError {
	format := staleChangedFormat
	if fresh == nil {
		format = staleRemovedFormat
	}
	return &StaleEntryError{Fresh: fresh, message: fmt.Sprintf(format, slug)}
}

// Expecting returns a copy of b whose writes check that the entry slug holds revision under the write lock.
// An empty revision expects no entry of slug, so the write creates it.
// The receiver is unchanged, so every verb of b writes as it did without a revision.
func (b *Board) Expecting(slug, revision string) *Board {
	expecting := *b
	expecting.expected = &expectation{slug: slug, revision: revision}
	return &expecting
}

// checkExpected refuses the write when the entry b expects does not hold its expected revision.
// loaded holds the entries as the write section loaded and migrated them, and primeOwner is the board's prime owner.
// It passes when b expects nothing.
func (b *Board) checkExpected(loaded []Task, primeOwner string) error {
	if b.expected == nil {
		return nil
	}
	slug, revision := b.expected.slug, b.expected.revision
	index := slices.IndexFunc(loaded, func(task Task) bool { return task.Slug == slug })
	switch {
	case index < 0 && revision == "":
		return nil
	case index < 0:
		return NewStaleEntryError(slug, nil)
	case revision == "":
		return b.staleEntry(loaded, primeOwner, slug, staleExistsFormat)
	case EntryRevision(loaded[index]) == revision:
		return nil
	default:
		return b.staleEntry(loaded, primeOwner, slug, staleChangedFormat)
	}
}

// staleEntry returns the refusal for the entry slug in the format given, carrying the entry's fresh projection.
// The projection is the one Board.View gives, so the refusal shows the entry a reload would.
func (b *Board) staleEntry(loaded []Task, primeOwner, slug, format string) error {
	view, err := buildView(loaded, withMissingRecordsUndiscussed(b.boardPath, loaded), primeOwner, b.out, b.now())
	if err != nil {
		return fmt.Errorf("project the fresh entry %q: %w", slug, err)
	}
	stale := &StaleEntryError{message: fmt.Sprintf(format, slug)}
	if i := slices.IndexFunc(view.Entries, func(entry ViewEntry) bool { return entry.Slug == slug }); i >= 0 {
		stale.Fresh = &view.Entries[i]
	}
	return stale
}
