// concurrency_test.go covers concurrent board access: readers alongside a writer, and writers racing for the write lock.
// It also benchmarks reads during writes.
// The tests run without git.

package boardtest

import (
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestConcurrentReadsDuringUpserts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	cwd := seedWiki(t, 100)
	// `seedWiki` creates `_lym/config/board.yaml` with `path: board`, so the board dir is `<cwd>/board`
	cfg := boardengine.Config{Path: filepath.Join(cwd, "board"), Readme: "Home.md", DesignPrefix: "proposal-", Types: []boardengine.Label{{Name: "bug"}, {Name: "enhancement"}}, Labels: []boardengine.Label{{Name: "undecided"}}, SkipGit: true}
	w := boardengine.New(cfg)

	const (
		readers = 8
		// writes is the number of upserts the writer runs.
		// No assertion depends on it: it only has to keep the writer busy while the readers run.
		// Keep it small: each write does filesystem work, which the test waits for.
		writes = 10
	)

	var wg sync.WaitGroup
	stop := make(chan struct{})

	// The writer never adds or removes a task, so readers can assert the task count.
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(stop)
		for i := 0; i < writes; i++ {
			if _, err := w.UpsertTask(map[string]any{
				"slug":  "task-0",
				"title": "Updated " + strconv.Itoa(i),
			}); err != nil {
				t.Errorf("writer upsert %d: %v", i, err)
				return
			}
		}
	}()

	for r := 0; r < readers; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}

				task, found, err := w.GetTask("task-50")
				if err != nil {
					t.Errorf("reader GetTask: %v", err)
					return
				}
				if !found || task.Slug != "task-50" {
					t.Errorf("reader saw inconsistent task: found=%v task=%+v", found, task)
					return
				}

				tasks, err := w.ListTasksBrief(nil)
				if err != nil {
					t.Errorf("reader ListTasksBrief: %v", err)
					return
				}
				if len(tasks) != 100 {
					t.Errorf("reader saw %d tasks, want 100", len(tasks))
					return
				}

				// The pause keeps the readers from starving the writer of CPU, so its upserts finish.
				time.Sleep(time.Millisecond)
			}
		}()
	}

	wg.Wait()
}

func TestConcurrentUpsertsDoNotLoseWrites(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	cwd := seedWiki(t, 0)
	// `seedWiki` creates `_lym/config/board.yaml` with `path: board`, so the board dir is `<cwd>/board`
	cfg := boardengine.Config{Path: filepath.Join(cwd, "board"), Readme: "Home.md", DesignPrefix: "proposal-", Types: []boardengine.Label{{Name: "bug"}, {Name: "enhancement"}}, Labels: []boardengine.Label{{Name: "undecided"}}, SkipGit: true}
	w := boardengine.New(cfg)

	const writers = 16
	var wg sync.WaitGroup
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			slug := "w-" + strconv.Itoa(n)
			if _, err := w.UpsertTask(map[string]any{"slug": slug, "title": slug, "labels": []string{"bug"}}); err != nil {
				t.Errorf("writer %d: %v", n, err)
			}
		}(i)
	}
	wg.Wait()

	tasks, err := w.ListTasksFull()
	if err != nil {
		t.Fatalf("ListTasksFull: %v", err)
	}
	if len(tasks) != writers {
		t.Fatalf("expected %d tasks after concurrent upserts, got %d (lost write?)", writers, len(tasks))
	}
	seen := make(map[int]bool)
	for _, task := range tasks {
		if seen[task.ID] {
			t.Errorf("duplicate id %d after concurrent upserts", task.ID)
		}
		seen[task.ID] = true
	}
}

func BenchmarkGetDuringUpsert(b *testing.B) {
	tiergate.Require(b, 0)
	cwd := seedWiki(b, 100)
	// `seedWiki` creates `_lym/config/board.yaml` with `path: board`, so the board dir is `<cwd>/board`
	cfg := boardengine.Config{Path: filepath.Join(cwd, "board"), Readme: "Home.md", DesignPrefix: "proposal-", Types: []boardengine.Label{{Name: "bug"}, {Name: "enhancement"}}, Labels: []boardengine.Label{{Name: "undecided"}}, SkipGit: true}
	w := boardengine.New(cfg)

	stop := make(chan struct{})
	var writerDone sync.WaitGroup
	writerDone.Add(1)
	go func() {
		defer writerDone.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			// `UpsertTask` errors are left to the correctness tests; this writer only keeps the wiki busy.
			_, _ = w.UpsertTask(map[string]any{"slug": "task-0", "title": "U" + strconv.Itoa(i)})
		}
	}()

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, _, err := w.GetTask("task-50"); err != nil {
				// `b.Fatal` must not be called from a `RunParallel` goroutine: it has to run on the benchmark's own goroutine.
				b.Error(err)
				return
			}
		}
	})
	b.StopTimer()

	close(stop)
	writerDone.Wait()
}
