// expect_test.go unit-tests a write that states the entry revision it read.

package boardengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// viewEntry returns the entry slug of the board's view.
func viewEntry(t *testing.T, board *boardengine.Board, slug string) boardengine.ViewEntry {
	t.Helper()
	view, err := board.View()
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	for _, entry := range view.Entries {
		if entry.Slug == slug {
			return entry
		}
	}
	t.Fatalf("view holds no entry %q", slug)
	return boardengine.ViewEntry{}
}

func TestExpectingRevision(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		changed = `entry "a" changed since the page read it, so nothing was written: way forward: compare the fresh entry and send the edit again`
		removed = `entry "a" was removed since the page read it, so nothing was written: way forward: reload the board and act on what it holds now`
		exists  = `entry "a" already exists, so nothing was written: way forward: pick another slug, or edit the existing entry`
	)
	retitle := func(board *boardengine.Board, slug, revision string) error {
		_, err := board.Expecting(slug, revision).UpsertTaskReporting(map[string]any{"slug": slug, "title": "New", "kind": "task", "labels": bugLabels})
		return err
	}

	tests := []struct {
		name string
		// legacy is a board.json written in place of the seeded task.
		legacy string
		// between changes the board after the revision was read.
		between func(t *testing.T, board *boardengine.Board)
		slug    string
		create  bool
		// wantErr is the refusal, empty for a saved write.
		wantErr   string
		wantFresh bool
	}{
		{name: "CurrentRevisionIsSaved", slug: "a"},
		{name: "OlderByAStatusChange", slug: "a", wantErr: changed, wantFresh: true, between: func(t *testing.T, board *boardengine.Board) {
			if _, err := board.SetStatusReleasingProject("a", nil); err != nil {
				t.Fatalf("release: %v", err)
			}
		}},
		{name: "Removed", slug: "a", wantErr: removed, between: func(t *testing.T, board *boardengine.Board) {
			if err := board.RemoveTask("a"); err != nil {
				t.Fatalf("RemoveTask: %v", err)
			}
		}},
		{name: "MigratedOnLoad", slug: "a", legacy: `{"version":1,"entries":[{"id":0,"handle":"T1","slug":"a","title":"A","kind":"task","labels":["bug"],"status":""}]}`},
		{name: "CreateOfAnExistingSlug", slug: "a", create: true, wantErr: exists, wantFresh: true},
		{name: "CreateOfANewSlug", slug: "b", create: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			board := boardengine.New(boardengine.Config{Path: dir, Readme: "Home.md", DesignPrefix: "proposal-", Types: testTypes, Labels: testLabels, SkipGit: true})
			if tt.legacy != "" {
				if err := os.WriteFile(filepath.Join(dir, "board.json"), []byte(tt.legacy), 0o600); err != nil {
					t.Fatalf("write board.json: %v", err)
				}
			} else if _, err := board.UpsertTask(map[string]any{"slug": "a", "title": "A", "kind": "task", "labels": bugLabels}); err != nil {
				t.Fatalf("seed: %v", err)
			}
			revision := ""
			if !tt.create {
				revision = viewEntry(t, board, "a").Revision
			}
			if tt.between != nil {
				tt.between(t, board)
			}
			before := dataFiles(t, dir)

			err := retitle(board, tt.slug, revision)

			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("write = %v; want it saved", err)
				}
				if got := viewEntry(t, board, tt.slug).Title; got != "New" {
					t.Errorf("title = %q; want New", got)
				}
				return
			}
			var stale *boardengine.StaleEntryError
			if !errors.As(err, &stale) || err.Error() != tt.wantErr {
				t.Fatalf("write = %v; want the refusal %q", err, tt.wantErr)
			}
			assertSameFiles(t, before, dataFiles(t, dir))
			switch {
			case !tt.wantFresh:
				if stale.Fresh != nil {
					t.Errorf("Fresh = %+v; want nil", stale.Fresh)
				}
			case stale.Fresh == nil || stale.Fresh.Revision != viewEntry(t, board, "a").Revision:
				t.Errorf("Fresh = %+v; want the current entry", stale.Fresh)
			}
		})
	}
}
