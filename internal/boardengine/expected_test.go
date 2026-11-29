// expected_test.go tests the refusal of a write whose expected entry revision is stale.

package boardengine_test

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// boardFiles returns the content of every file under dir, keyed by its path.
func boardFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		files[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatalf("read the board directory: %v", err)
	}
	return files
}

// currentEntry returns the entry slug as board.View projects it.
func currentEntry(t *testing.T, board *boardengine.Board, slug string) boardengine.ViewEntry {
	t.Helper()
	view, err := board.View()
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	return viewEntry(t, view, slug)
}

func TestExpectingRevision(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		changed = `entry "kept" changed since the page read it, so nothing was written: way forward: compare the fresh entry and send the edit again`
		removed = `entry "kept" was removed since the page read it, so nothing was written: way forward: reload the board and act on what it holds now`
		exists  = `entry "kept" already exists, so nothing was written: way forward: pick another slug, or edit the existing entry`
	)
	// unmarkedBoard is a board.json with no draft_status key, whose task with an empty status a load migrates to draft.
	const unmarkedBoard = `{"version":1,"entries":[{"id":1,"handle":"T1","slug":"kept","title":"Kept","kind":"task","labels":["bug"],"issues":[],"depends_on":[],"isolated":false,"brief":"","body":""}]}`

	read := func(t *testing.T, board *boardengine.Board) string {
		return currentEntry(t, board, "kept").Revision
	}
	create := func(*testing.T, *boardengine.Board) string { return "" }
	// discussedBoard holds a discussed task whose decision record file does not exist.
	const discussedBoard = `{"version":1,"draft_status":true,"entries":[{"id":1,"handle":"T1","slug":"kept","title":"Kept","kind":"task","labels":["bug"],"issues":[],"depends_on":[],"isolated":false,"brief":"","body":"","discussed":true}]}`
	discussed := boardengine.Task{ID: 1, Handle: "T1", Slug: "kept", Title: "Kept", Kind: boardengine.KindTask, Labels: []string{"bug"}, Issues: []int{}, DependsOn: []string{}, Discussed: true}

	tests := []struct {
		name string
		// boardJSON seeds the board; empty creates the task kept through the board, in draft.
		boardJSON string
		slug      string
		// revision is what the writer holds, taken before meanwhile changes the board.
		revision  func(t *testing.T, board *boardengine.Board) string
		meanwhile func(board *boardengine.Board) error
		// wantRefusal is the refusal's message, empty for a write that is saved.
		wantRefusal string
		wantFresh   bool
		// stored, when set, is the stored entry the writer's revision must be that of.
		stored *boardengine.Task
	}{
		{name: "CurrentRevision", slug: "kept", revision: read},
		{
			name: "OlderByAnEdit", slug: "kept", revision: read,
			meanwhile: func(board *boardengine.Board) error {
				_, err := board.UpsertTaskReporting(map[string]any{"slug": "kept", "title": "Elsewhere"})
				return err
			},
			wantRefusal: changed, wantFresh: true,
		},
		{
			name: "OlderByAStatusChange", slug: "kept", revision: read,
			meanwhile: func(board *boardengine.Board) error {
				_, err := board.SetStatusReleasingProject("kept", nil)
				return err
			},
			wantRefusal: changed, wantFresh: true,
		},
		{name: "MigratedOnLoad", boardJSON: unmarkedBoard, slug: "kept", revision: read},
		{
			name: "Removed", slug: "kept", revision: read,
			meanwhile:   func(board *boardengine.Board) error { return board.RemoveTask("kept") },
			wantRefusal: removed,
		},
		{name: "CreateOfAnExistingSlug", slug: "kept", revision: create, wantRefusal: exists, wantFresh: true},
		{name: "CreateOfANewSlug", slug: "added", revision: create},
		{name: "DiscussedWithAMissingRecord", boardJSON: discussedBoard, slug: "kept", revision: read, stored: &discussed},
		{
			name: "CreateOverAProject", slug: "group", revision: create,
			meanwhile: func(board *boardengine.Board) error {
				_, err := board.UpsertTask(map[string]any{"slug": "group", "title": "Group", "kind": boardengine.KindProject, "labels": bugLabels})
				return err
			},
			wantRefusal: `entry "group" already exists, so nothing was written: way forward: pick another slug, or edit the existing entry`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			board := boardengine.New(boardengine.Config{Path: dir, Readme: "README.md", DesignPrefix: "design-", Types: testTypes, Labels: testLabels, SkipGit: true})
			if tt.boardJSON != "" {
				if err := os.WriteFile(filepath.Join(dir, "board.json"), []byte(tt.boardJSON), 0o600); err != nil {
					t.Fatal(err)
				}
			} else if _, err := board.UpsertTask(map[string]any{"slug": "kept", "title": "Kept", "kind": boardengine.KindTask, "labels": bugLabels}); err != nil {
				t.Fatalf("UpsertTask: %v", err)
			}
			revision := tt.revision(t, board)
			if tt.stored != nil {
				if want := revisionOf(t, *tt.stored); revision != want {
					t.Errorf("revision = %q; want that of the stored entry %q", revision, want)
				}
			}
			if tt.meanwhile != nil {
				if err := tt.meanwhile(board); err != nil {
					t.Fatalf("meanwhile: %v", err)
				}
			}
			before := boardFiles(t, dir)

			_, err := board.Expecting(tt.slug, revision).UpsertTaskReporting(map[string]any{"slug": tt.slug, "title": "Sent", "labels": bugLabels})

			if tt.wantRefusal == "" {
				if err != nil {
					t.Fatalf("UpsertTaskReporting: %v", err)
				}
				if got := currentEntry(t, board, tt.slug).Title; got != "Sent" {
					t.Errorf("title = %q; want Sent", got)
				}
				return
			}
			var stale *boardengine.StaleEntryError
			if !errors.As(err, &stale) {
				t.Fatalf("UpsertTaskReporting error = %v; want a *StaleEntryError", err)
			}
			if got := stale.Error(); got != tt.wantRefusal {
				t.Errorf("Error() = %q; want %q", got, tt.wantRefusal)
			}
			switch {
			case !tt.wantFresh:
				if stale.Fresh != nil {
					t.Errorf("Fresh = %+v; want none", stale.Fresh)
				}
			case stale.Fresh == nil:
				t.Error("Fresh = nil; want the current entry")
			default:
				if got, want := stale.Fresh.Revision, currentEntry(t, board, tt.slug).Revision; got != want {
					t.Errorf("Fresh.Revision = %q; want the current %q", got, want)
				}
			}
			if after := boardFiles(t, dir); !maps.Equal(after, before) {
				t.Errorf("board directory after a refused write = %v; want it as before, %v", after, before)
			}
		})
	}
}
