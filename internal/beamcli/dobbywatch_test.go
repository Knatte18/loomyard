// dobbywatch_test.go pins that dobby's file watch reports which runs changed, over real directories.

package beamcli

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestOpenDobbyWatch_ReportsTheRunsThatChanged(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	runDir, boardDir := t.TempDir(), t.TempDir()
	events, take, closeWatch, err := openDobbyWatch(func() map[string]watchedDir {
		return map[string]watchedDir{
			runDir:   {names: []string{"status.json"}, slug: "a"},
			boardDir: {names: []string{"board.json"}},
		}
	})
	if err != nil {
		t.Fatalf("openDobbyWatch() error = %v; want none", err)
	}
	t.Cleanup(closeWatch)

	// awaitChanges gathers what the watch reports at each signal until done accepts it.
	awaitChanges := func(t *testing.T, done func(dobbyengine.WatchChanges) bool) dobbyengine.WatchChanges {
		t.Helper()
		var gathered dobbyengine.WatchChanges
		deadline := time.After(10 * time.Second)
		for !done(gathered) {
			select {
			case <-events:
				taken := take()
				gathered.All = gathered.All || taken.All
				for _, slug := range taken.Slugs {
					if !slices.Contains(gathered.Slugs, slug) {
						gathered.Slugs = append(gathered.Slugs, slug)
					}
				}
			case <-deadline:
				t.Fatalf("watch changes = %+v; want the change the test made", gathered)
			}
		}
		return gathered
	}

	// replaceFile puts a file at path through a rename, so the watch sees one event for it, never a create and a write.
	replaceFile := func(t *testing.T, path string) {
		t.Helper()
		staged := path + ".staged"
		if err := os.WriteFile(staged, []byte("{}"), 0o644); err != nil {
			t.Fatalf("stage %s: %v", path, err)
		}
		if err := os.Rename(staged, path); err != nil {
			t.Fatalf("replace %s: %v", path, err)
		}
	}

	replaceFile(t, filepath.Join(runDir, "status.json"))
	runChange := awaitChanges(t, func(c dobbyengine.WatchChanges) bool { return len(c.Slugs) > 0 })
	if runChange.All || !slices.Equal(runChange.Slugs, []string{"a"}) {
		t.Errorf("changes after the run's status write = %+v; want the run a alone", runChange)
	}

	replaceFile(t, filepath.Join(boardDir, "board.json"))
	boardChange := awaitChanges(t, func(c dobbyengine.WatchChanges) bool { return c.All })
	if len(boardChange.Slugs) != 0 {
		t.Errorf("changes after the board write = %+v; want no run, as the run's change was taken before", boardChange)
	}
}
