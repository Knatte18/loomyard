// dobbywatch_test.go pins which runs dobby's file watch reports as changed.
// Its real directories include ones that leave the listing or are removed and made again.

package beamcli

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestOpenDobbyWatch_ReportsTheRunsThatChanged(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	runDir, finishedDir, boardDir := filepath.Join(t.TempDir(), "run"), t.TempDir(), t.TempDir()
	if err := os.Mkdir(runDir, 0o755); err != nil {
		t.Fatalf("make the run's directory: %v", err)
	}
	dirs := map[string]watchedDir{
		runDir:      {names: []string{"status.json"}, slug: "a"},
		finishedDir: {names: []string{"status.json"}, slug: "finished"},
		boardDir:    {names: []string{"board.json"}},
	}
	var mu sync.Mutex
	listings := make(chan struct{}, 1)
	events, take, closeWatch, err := openDobbyWatch(func() map[string]watchedDir {
		mu.Lock()
		defer mu.Unlock()
		select {
		case listings <- struct{}{}:
		default:
		}
		return maps.Clone(dirs)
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

	// changeBoard replaces the board file and returns what the watch reports up to that change.
	changeBoard := func(t *testing.T) dobbyengine.WatchChanges {
		t.Helper()
		replaceFile(t, filepath.Join(boardDir, "board.json"))
		return awaitChanges(t, func(c dobbyengine.WatchChanges) bool { return c.All })
	}

	mu.Lock()
	delete(dirs, finishedDir)
	select {
	case <-listings:
	default:
	}
	mu.Unlock()
	// The second listing without the directory starts only once the watch is done with the first.
	for range 2 {
		changeBoard(t)
		select {
		case <-listings:
		case <-time.After(10 * time.Second):
			t.Fatal("the watch listed no directories after a change")
		}
	}
	replaceFile(t, filepath.Join(finishedDir, "status.json"))
	for range 3 {
		if change := changeBoard(t); slices.Contains(change.Slugs, "finished") {
			t.Errorf("changes after a write in a directory no longer listed = %+v; want its watcher closed", change)
		}
	}

	if err := os.RemoveAll(runDir); err != nil {
		t.Fatalf("remove the run's directory: %v", err)
	}
	awaitChanges(t, func(c dobbyengine.WatchChanges) bool { return slices.Contains(c.Slugs, "a") })
	if err := os.Mkdir(runDir, 0o755); err != nil {
		t.Fatalf("make the run's directory again: %v", err)
	}
	seen := false
	for deadline := time.Now().Add(10 * time.Second); !seen && time.Now().Before(deadline); {
		replaceFile(t, filepath.Join(runDir, "status.json"))
		seen = slices.Contains(changeBoard(t).Slugs, "a")
	}
	if !seen {
		t.Error("the watch reported no change of the run a after its directory was removed and made again; want one")
	}
}
