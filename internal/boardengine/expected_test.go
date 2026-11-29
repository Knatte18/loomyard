// expected_test.go unit-tests the expected-revision check of Board.Expecting, through the board's exported writes.

package boardengine_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestExpectingRevision pins the check an Expecting copy runs inside the write section:
// a write carrying the entry's current revision is saved.
// Every stale, removed or already-existing refusal returns a *StaleEntryError and writes nothing.
func TestExpectingRevision(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("CurrentRevisionIsSaved", func(t *testing.T) {
		t.Parallel()
		b, _ := newLegacyBoard(t, nil)
		seedExpectingTask(t, b, "x")
		current := expectingRevision(t, b, "x")
		if _, err := b.Expecting("x", current).UpsertTaskReporting(map[string]any{"slug": "x", "title": "Edited"}); err != nil {
			t.Fatalf("edit with the current revision: %v", err)
		}
		task, found, err := b.GetTask("x")
		if err != nil || !found || task.Title != "Edited" {
			t.Errorf("GetTask(x) title = %q, found %v, err %v; want the edited title saved", task.Title, found, err)
		}
		// The receiver is unchanged, so a write through it carries no revision.
		if _, err := b.UpsertTaskReporting(map[string]any{"slug": "x", "title": "Plain"}); err != nil {
			t.Errorf("write through the board without Expecting: %v", err)
		}
	})

	t.Run("OlderRevisionAfterStatusChangeIsRefused", func(t *testing.T) {
		t.Parallel()
		b, dir := newLegacyBoard(t, nil)
		seedExpectingTask(t, b, "x")
		older := expectingRevision(t, b, "x")
		if _, err := b.SetStatusReleasingProject("x", strPtr("active")); err != nil {
			t.Fatalf("SetStatusReleasingProject: %v", err)
		}
		current := expectingRevision(t, b, "x")
		before := dataFiles(t, dir)
		_, err := b.Expecting("x", older).UpsertTaskReporting(map[string]any{"slug": "x", "title": "Stale edit"})
		stale := assertStaleEntry(t, err, "changed since the page read it")
		if stale.Fresh == nil || stale.Fresh.Revision != current {
			t.Errorf("Fresh = %+v; want the current entry at revision %s", stale.Fresh, current)
		}
		assertSameFiles(t, before, dataFiles(t, dir))
	})

	t.Run("RevisionOfAMigratedEntryIsAccepted", func(t *testing.T) {
		t.Parallel()
		// board.json as an older binary left it: no draft_status key, and an open task with no status.
		legacy := `{"version":1,"entries":[{"id":1,"slug":"draft-me","title":"Draft me","kind":"task","labels":["enhancement"],"depends_on":[]}]}`
		b, _ := newLegacyBoard(t, map[string]string{"board.json": legacy})
		rev := expectingRevision(t, b, "draft-me")
		if _, err := b.Expecting("draft-me", rev).UpsertTaskReporting(map[string]any{"slug": "draft-me", "title": "Migrated edit"}); err != nil {
			t.Fatalf("edit with the revision View gave a migrated entry: %v", err)
		}
	})

	t.Run("RemovedEntryIsRefusedWithoutFreshEntry", func(t *testing.T) {
		t.Parallel()
		b, _ := newLegacyBoard(t, nil)
		seedExpectingTask(t, b, "x")
		rev := expectingRevision(t, b, "x")
		if err := b.RemoveTask("x"); err != nil {
			t.Fatalf("RemoveTask: %v", err)
		}
		_, err := b.Expecting("x", rev).UpsertTaskReporting(map[string]any{"slug": "x", "title": "Edit of a removed entry"})
		stale := assertStaleEntry(t, err, "was removed since the page read it")
		if stale.Fresh != nil {
			t.Errorf("Fresh = %+v; want nil for a removed entry", stale.Fresh)
		}
		if _, found, _ := b.GetTask("x"); found {
			t.Errorf("the refused edit created x")
		}
	})

	t.Run("CreateOfExistingSlugIsRefusedWithTheEntry", func(t *testing.T) {
		t.Parallel()
		b, dir := newLegacyBoard(t, nil)
		seedExpectingTask(t, b, "x")
		current := expectingRevision(t, b, "x")
		before := dataFiles(t, dir)
		_, err := b.Expecting("x", "").UpsertTaskReporting(map[string]any{"slug": "x", "title": "Second"})
		stale := assertStaleEntry(t, err, "already exists")
		if stale.Fresh == nil || stale.Fresh.Slug != "x" || stale.Fresh.Revision != current {
			t.Errorf("Fresh = %+v; want the existing entry at revision %s", stale.Fresh, current)
		}
		assertSameFiles(t, before, dataFiles(t, dir))
	})

	t.Run("CreateOfNewSlugIsSaved", func(t *testing.T) {
		t.Parallel()
		b, _ := newLegacyBoard(t, nil)
		if _, err := b.Expecting("y", "").UpsertTaskReporting(map[string]any{"slug": "y", "title": "Y", "labels": bugLabels}); err != nil {
			t.Fatalf("create of a new slug: %v", err)
		}
		if _, found, _ := b.GetTask("y"); !found {
			t.Errorf("y was not created")
		}
	})
}

// seedExpectingTask writes the task slug on b, which starts as a draft.
func seedExpectingTask(t *testing.T, b *boardengine.Board, slug string) {
	t.Helper()
	if _, err := b.UpsertTaskReporting(map[string]any{"slug": slug, "title": "Seeded " + slug, "labels": bugLabels}); err != nil {
		t.Fatalf("seed %s: %v", slug, err)
	}
}

// expectingRevision returns the revision Board.View gives the entry slug.
func expectingRevision(t *testing.T, b *boardengine.Board, slug string) string {
	t.Helper()
	view, err := b.View()
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	return viewEntryBySlug(t, view, slug).Revision
}

// assertStaleEntry fails the test unless err is a *StaleEntryError whose message holds phrase and its way forward.
// It returns the refusal for the caller to check its fresh entry.
func assertStaleEntry(t *testing.T, err error, phrase string) *boardengine.StaleEntryError {
	t.Helper()
	var stale *boardengine.StaleEntryError
	if !errors.As(err, &stale) {
		t.Fatalf("err = %v; want a *StaleEntryError", err)
	}
	if !strings.Contains(stale.Error(), phrase) || !strings.Contains(stale.Error(), "way forward: ") {
		t.Errorf("err = %q; want it to say %q with its way forward", stale.Error(), phrase)
	}
	return stale
}
