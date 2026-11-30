// expected_test.go covers writes made conditional on an entry's revision (expected.go).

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
		content, err := os.ReadFile(path)
		files[path] = string(content)
		return err
	})
	if err != nil {
		t.Fatalf("read board directory: %v", err)
	}
	return files
}

func TestExpectingRevision(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		changed = `entry "a" changed since the page read it, so nothing was written: way forward: compare the fresh entry and send the edit again`
		removed = `entry "a" was removed since the page read it, so nothing was written: way forward: reload the board and act on what it holds now`
		exists  = `entry "a" already exists, so nothing was written: way forward: pick another slug, or edit the existing entry`
	)
	fields := func(slug, title string) map[string]any {
		return map[string]any{"slug": slug, "title": title, "kind": boardengine.KindTask, "labels": []string{"bug"}}
	}
	tests := []struct {
		name string
		// unmigrated seeds a board.json a load migration changes, in place of an upserted entry.
		unmigrated bool
		// create writes with no revision, as a create does.
		create bool
		slug   string
		// between changes the board after the revision is read.
		between func(b *boardengine.Board) error
		// wantRefusal is the refusal's message, empty for a write that is saved.
		wantRefusal string
		wantFresh   bool
	}{
		{name: "CurrentRevision", slug: "a"},
		{name: "UnmigratedBoard", unmigrated: true, slug: "a"},
		{name: "CreateOfNewSlug", create: true, slug: "b"},
		{
			name: "OlderByAnEdit",
			slug: "a",
			between: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(fields("a", "Elsewhere"))
				return err
			},
			wantRefusal: changed,
			wantFresh:   true,
		},
		{
			name: "OlderByAStatusChange",
			slug: "a",
			between: func(b *boardengine.Board) error {
				_, err := b.SetStatusReleasingProject("a", nil)
				return err
			},
			wantRefusal: changed,
			wantFresh:   true,
		},
		{
			name:        "RemovedEntry",
			slug:        "a",
			between:     func(b *boardengine.Board) error { return b.RemoveTask("a") },
			wantRefusal: removed,
		},
		{name: "CreateOfExistingSlug", create: true, slug: "a", wantRefusal: exists, wantFresh: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var boardPath string
			b := newProjectBoard(t, func(cfg *boardengine.Config) { boardPath = cfg.Path })
			if tt.unmigrated {
				seedBoardJSON(t, boardPath, `{"id":0,"slug":"a","title":"A","kind":"task","labels":["bug"]}`)
			} else if _, err := b.UpsertTask(fields("a", "A")); err != nil {
				t.Fatalf("seed entry: %v", err)
			}
			currentRevision := func() string {
				view, err := b.View()
				if err != nil {
					t.Fatalf("View() error = %v; want nil", err)
				}
				return viewEntry(t, view, tt.slug).Revision
			}
			revision := ""
			if !tt.create {
				revision = currentRevision()
			}
			if tt.between != nil {
				if err := tt.between(b); err != nil {
					t.Fatalf("change between read and write: %v", err)
				}
			}
			before := boardFiles(t, boardPath)

			_, err := b.Expecting(tt.slug, revision).UpsertTaskReporting(fields(tt.slug, "Edited"))

			if tt.wantRefusal == "" {
				if err != nil {
					t.Fatalf("UpsertTaskReporting() error = %v; want nil", err)
				}
				if got, _, err := b.GetTask(tt.slug); err != nil || got.Title != "Edited" {
					t.Errorf("GetTask(%q) title = %q, %v; want Edited", tt.slug, got.Title, err)
				}
				return
			}
			var stale *boardengine.StaleEntryError
			if !errors.As(err, &stale) {
				t.Fatalf("UpsertTaskReporting() error = %v; want a *StaleEntryError", err)
			}
			if err.Error() != tt.wantRefusal {
				t.Errorf("error = %q; want %q", err, tt.wantRefusal)
			}
			if after := boardFiles(t, boardPath); !maps.Equal(before, after) {
				t.Errorf("refused write changed the board directory: %v; want %v", after, before)
			}
			switch {
			case !tt.wantFresh:
				if stale.Fresh != nil {
					t.Errorf("Fresh = %+v; want nil", stale.Fresh)
				}
			case stale.Fresh == nil:
				t.Errorf("Fresh = nil; want the entry as the board holds it")
			default:
				if want := currentRevision(); stale.Fresh.Revision != want {
					t.Errorf("Fresh.Revision = %s; want %s", stale.Fresh.Revision, want)
				}
			}
		})
	}
}
