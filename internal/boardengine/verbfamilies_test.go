// verbfamilies_test.go tests the upsert, promote and prune verbs through the Store and the Board facade.

package boardengine_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// verbRow is one case of a verb family: the verb, what it does, and the layer it runs through.
type verbRow struct {
	name string
	// store runs the case on an empty in-memory store; a row sets it or facade.
	store func(t *testing.T, s *boardengine.Store)
	// facade runs the case on a board over an empty directory, with git skipped.
	facade func(t *testing.T, b *boardengine.Board, boardPath string)
}

// runVerbRows runs each row as a parallel subtest named after the row.
// Each row sets store or facade: a store row runs on a new empty in-memory store,
// and a facade row runs on a board over an empty directory.
func runVerbRows(t *testing.T, rows []verbRow) {
	t.Helper()
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			if row.store != nil {
				row.store(t, boardengine.NewStore(""))
				return
			}
			b, boardPath := newTestBoard(t)
			row.facade(t, b, boardPath)
		})
	}
}

// upsertAll upserts each field set into the store, in order.
func upsertAll(t *testing.T, s *boardengine.Store, sets ...map[string]any) {
	t.Helper()
	for _, fields := range sets {
		if _, err := s.UpsertTask(fields); err != nil {
			t.Fatalf("UpsertTask(%v) error = %v; want nil", fields, err)
		}
	}
}

func TestUpsertVerbs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	runVerbRows(t, []verbRow{
		{name: "upsert/facade writes board.json and Home.md", facade: func(t *testing.T, b *boardengine.Board, boardPath string) {
			task, err := b.UpsertTask(map[string]any{"slug": "test-task", "title": "Test Task", "labels": bugLabels})
			if err != nil {
				t.Fatalf("UpsertTask() error = %v; want nil", err)
			}
			if task.Slug != "test-task" || task.Title != "Test Task" {
				t.Errorf("UpsertTask() = %+v; want test-task titled Test Task", task)
			}
			for _, name := range []string{"board.json", "Home.md"} {
				if _, err := os.Stat(filepath.Join(boardPath, name)); err != nil {
					t.Errorf("%s not created: %v", name, err)
				}
			}
		}},
		{name: "upsert/store numbers new tasks in sequence", store: func(t *testing.T, s *boardengine.Store) {
			for want, slug := range []string{"task1", "task2"} {
				task, err := s.UpsertTask(map[string]any{"slug": slug, "title": slug})
				if err != nil || task.ID != want {
					t.Fatalf("UpsertTask(%s) = id %d, error %v; want id %d", slug, task.ID, err, want)
				}
			}
		}},
		{name: "upsert/store fills the defaults of a new entry", store: func(t *testing.T, s *boardengine.Store) {
			task, err := s.UpsertTask(map[string]any{"slug": "task1"})
			if err != nil {
				t.Fatalf("UpsertTask() error = %v; want nil", err)
			}
			if len(task.DependsOn) != 0 || task.Isolated || task.Kind != boardengine.KindNote {
				t.Errorf("UpsertTask() = depends_on %v, isolated %t, kind %q; want none, false, note", task.DependsOn, task.Isolated, task.Kind)
			}
			if task.Labels == nil || len(task.Labels) != 0 {
				t.Errorf("UpsertTask() labels = %#v; want empty and non-nil", task.Labels)
			}
		}},
		{name: "upsert batch/store fills the defaults of a new entry", store: func(t *testing.T, s *boardengine.Store) {
			if err := s.UpsertTasksBatch([]map[string]any{{"slug": "task2"}}); err != nil {
				t.Fatalf("UpsertTasksBatch() error = %v; want nil", err)
			}
			batched, _ := s.GetTask("task2")
			if batched.Kind != boardengine.KindNote || len(batched.Labels) != 0 {
				t.Errorf("batch defaults: kind %q, labels %v; want note and no labels", batched.Kind, batched.Labels)
			}
		}},
		{name: "upsert/store keeps the fields an update does not name", store: func(t *testing.T, s *boardengine.Store) {
			upsertAll(t, s, map[string]any{"slug": "task1", "title": "Original", "brief": "Original brief", "body": "Original body"})
			task, err := s.UpsertTask(map[string]any{"slug": "task1", "title": "Updated"})
			if err != nil {
				t.Fatalf("UpsertTask() error = %v; want nil", err)
			}
			if task.Title != "Updated" || task.Brief != "Original brief" || task.Body != "Original body" {
				t.Errorf("UpsertTask() = title %q, brief %q, body %q; want Updated, Original brief, Original body", task.Title, task.Brief, task.Body)
			}
		}},
		{name: "upsert/store refuses the group key", store: func(t *testing.T, s *boardengine.Store) {
			_, err := s.UpsertTask(map[string]any{"slug": "task1", "group": "something"})
			if err == nil || err.Error() != `unknown field: "group"` {
				t.Errorf("UpsertTask(group) error = %v; want %q", err, `unknown field: "group"`)
			}
		}},
		{name: "upsert batch/store upserts every entry", store: func(t *testing.T, s *boardengine.Store) {
			if err := s.UpsertTasksBatch([]map[string]any{{"slug": "task1", "title": "Task 1"}, {"slug": "task2", "title": "Task 2"}}); err != nil {
				t.Fatalf("UpsertTasksBatch() error = %v; want nil", err)
			}
			tasks := s.Tasks()
			if len(tasks) != 2 || tasks[0].Slug != "task1" || tasks[1].Slug != "task2" {
				t.Errorf("Tasks() = %+v; want task1 and task2", tasks)
			}
		}},
		{name: "upsert batch/store refuses a beam payload", store: func(t *testing.T, s *boardengine.Store) {
			err := s.UpsertTasksBatch([]map[string]any{{"slug": "t", "title": "T"}, {"slug": "p", "kind": "project", "beam": true}})
			if err == nil || !strings.Contains(err.Error(), "lym beam create p") {
				t.Errorf("UpsertTasksBatch with beam true = %v; want a refusal naming lym beam create p", err)
			}
			if len(s.Tasks()) != 0 {
				t.Errorf("a refused batch changed the store: %+v", s.Tasks())
			}
		}},
		// A batch is validated against its full projected snapshot,
		// so an element may depend on one introduced later in the same batch.
		{name: "upsert batch/store admits a forward reference", store: func(t *testing.T, s *boardengine.Store) {
			err := s.UpsertTasksBatch([]map[string]any{
				{"slug": "task-a", "title": "A", "kind": "task", "depends_on": []string{"task-b"}},
				{"slug": "task-b", "title": "B", "kind": "task"},
			})
			if err != nil {
				t.Fatalf("forward-referencing batch error = %v; want nil", err)
			}
			taskA, found := s.GetTask("task-a")
			if !found || !slices.Equal(taskA.DependsOn, []string{"task-b"}) {
				t.Errorf("task-a after batch = %+v; want depends_on [task-b]", taskA)
			}
			if _, found := s.GetTask("task-b"); !found {
				t.Errorf("task-b missing after batch")
			}
		}},
		// The projection must not write through to the live store, so the patched title is rolled back too.
		{name: "upsert batch/store leaves the store untouched on a failure", store: func(t *testing.T, s *boardengine.Store) {
			upsertAll(t, s, map[string]any{"slug": "existing", "title": "Old title"})
			err := s.UpsertTasksBatch([]map[string]any{
				{"slug": "existing", "title": "Patched title"},
				{"slug": "broken", "depends_on": []string{"nonexistent"}},
			})
			if err == nil {
				t.Fatalf("expected error for invalid batch")
			}
			if existing, _ := s.GetTask("existing"); existing.Title != "Old title" {
				t.Errorf("existing.Title after failed batch = %q; want %q", existing.Title, "Old title")
			}
		}},
		{name: "upsert batch/store adds no entry of an invalid batch", store: func(t *testing.T, s *boardengine.Store) {
			upsertAll(t, s, map[string]any{"slug": "existing"})
			err := s.UpsertTasksBatch([]map[string]any{
				{"slug": "task1", "depends_on": []string{"nonexistent"}},
				{"slug": "task2", "title": "Task 2"},
			})
			if err == nil {
				t.Fatalf("expected error for invalid batch")
			}
			if count := len(s.Tasks()); count != 1 {
				t.Errorf("entries after a refused batch = %d; want 1", count)
			}
		}},
	})
	runVerbRows(t, actionVerbRows())
}

//testtiming:keep pins that promoting a task again changes no data file and leaves board.json's mtime unchanged and that a missing entry is refused, and that a promoted entry keeps its recipe and its labels in order and that an id selects it, which no covering test asserts
func TestPromoteVerbs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// seeded returns a case that upserts a note a and a task c ahead of the run it is given.
	seeded := func(run func(t *testing.T, s *boardengine.Store)) func(t *testing.T, s *boardengine.Store) {
		return func(t *testing.T, s *boardengine.Store) {
			upsertAll(t, s, map[string]any{"slug": "a", "kind": "note"}, map[string]any{"slug": "c", "kind": "task"})
			run(t, s)
		}
	}
	// keepsAccount returns a case that sets the account of the note a to 2 and promotes it with the account given.
	// The case checks that the promotion succeeds and that the task has the account want.
	keepsAccount := func(given, want string) func(t *testing.T, s *boardengine.Store) {
		return seeded(func(t *testing.T, s *boardengine.Store) {
			upsertAll(t, s, map[string]any{"slug": "a", "account": "2"})
			got, changed, err := s.PromoteWithAccount("a", given)
			if err != nil || !changed || got.Account != want {
				t.Errorf("PromoteWithAccount(a, %q) = account %q, changed %v, err %v; want account %q", given, got.Account, changed, err, want)
			}
		})
	}
	// keepsDeps returns a case that makes the note a depend on c and promotes it with the dependencies given.
	// The case checks that the promotion succeeds and that the note becomes a task depending on want.
	keepsDeps := func(given, want []string) func(t *testing.T, s *boardengine.Store) {
		return seeded(func(t *testing.T, s *boardengine.Store) {
			upsertAll(t, s, map[string]any{"slug": "d", "kind": "task"}, map[string]any{"slug": "a", "depends_on": []string{"c"}})
			got, changed, err := s.PromoteWithDeps("a", given)
			if err != nil || !changed || got.Kind != boardengine.KindTask || !slices.Equal(got.DependsOn, want) {
				t.Errorf("PromoteWithDeps(a, %v) = kind %q, depends_on %v, changed %v, err %v; want a task depending on %v",
					given, got.Kind, got.DependsOn, changed, err, want)
			}
		})
	}

	runVerbRows(t, []verbRow{
		{name: "promote/store makes a note a task", store: seeded(func(t *testing.T, s *boardengine.Store) {
			got, changed, err := s.Promote("a")
			if err != nil || !changed || got.Kind != boardengine.KindTask {
				t.Fatalf("Promote(a) = kind %q, changed %v, err %v; want a changed task", got.Kind, changed, err)
			}
			if stored, _ := s.GetTask("a"); stored.Kind != boardengine.KindTask {
				t.Errorf("stored kind = %q; want task", stored.Kind)
			}
		})},
		{name: "promote/store selects an entry by id", store: seeded(func(t *testing.T, s *boardengine.Store) {
			note, _ := s.GetTask("a")
			got, changed, err := s.Promote(note.ID)
			if err != nil || !changed || got.Slug != "a" {
				t.Errorf("Promote(id of a) = %+v, changed %v, err %v; want a changed", got, changed, err)
			}
		})},
		{name: "promote/store returns a task unchanged", store: seeded(func(t *testing.T, s *boardengine.Store) {
			got, changed, err := s.Promote("c")
			if err != nil || changed || got.Slug != "c" || got.Kind != boardengine.KindTask {
				t.Errorf("Promote(c) = %+v, changed %v, err %v; want c unchanged", got, changed, err)
			}
		})},
		{name: "promote/store keeps the note's account", store: keepsAccount("", "2")},
		{name: "promote/store replaces the account with a given one", store: keepsAccount("auto", "auto")},
		{name: "promote/store refuses a task another account", store: seeded(func(t *testing.T, s *boardengine.Store) {
			_, changed, err := s.PromoteWithAccount("c", "2")
			if err == nil || changed || !strings.Contains(err.Error(), "lym board upsert") {
				t.Errorf("PromoteWithAccount(c, 2) = changed %v, err %v; want a refusal naming lym board upsert", changed, err)
			}
		})},
		{name: "promote/store keeps the note's project", store: seeded(func(t *testing.T, s *boardengine.Store) {
			upsertAll(t, s, map[string]any{"slug": "proj", "kind": "project"}, map[string]any{"slug": "a", "project": "proj"})
			got, _, err := s.Promote("a")
			if err != nil || got.Project != "proj" {
				t.Errorf("Promote(a) = %+v, %v; want the promoted task to keep project proj", got, err)
			}
		})},
		{name: "promote/store keeps the note's depends_on", store: keepsDeps(nil, []string{"c"})},
		{name: "promote/store replaces depends_on with a given one", store: keepsDeps([]string{"d"}, []string{"d"})},
		{name: "promote/store clears depends_on with an empty one", store: keepsDeps([]string{}, []string{})},
		{name: "promote/store refuses a dangling dependency", store: seeded(func(t *testing.T, s *boardengine.Store) {
			_, changed, err := s.PromoteWithDeps("a", []string{"ghost"})
			if err == nil || changed || !strings.Contains(err.Error(), "dangling dependency") {
				t.Errorf("PromoteWithDeps(a, ghost) = changed %v, err %v; want a dangling dependency refusal", changed, err)
			}
			if stored, _ := s.GetTask("a"); stored.Kind != boardengine.KindNote || len(stored.DependsOn) != 0 {
				t.Errorf("a refused promote changed the note: kind %q, depends_on %v", stored.Kind, stored.DependsOn)
			}
		})},
		{name: "promote/store refuses a project", store: seeded(func(t *testing.T, s *boardengine.Store) {
			upsertAll(t, s, map[string]any{"slug": "proj", "kind": "project"})
			_, changed, err := s.Promote("proj")
			if err == nil || changed || !strings.Contains(err.Error(), `"proj"`) || !strings.Contains(err.Error(), "lym beam create proj") {
				t.Fatalf("Promote(proj) = changed %v, err %v; want a refusal naming proj and lym beam create", changed, err)
			}
			if stored, _ := s.GetTask("proj"); stored.Kind != boardengine.KindProject {
				t.Errorf("a refused promote changed the project: kind %q", stored.Kind)
			}
		})},
		{name: "promote/store refuses a missing entry", store: seeded(func(t *testing.T, s *boardengine.Store) {
			if _, _, err := s.Promote("nope"); err == nil || !strings.Contains(err.Error(), "not found") {
				t.Errorf("Promote(nope) error = %v; want not found", err)
			}
		})},
		{name: "promote/facade persists a task and a repeat writes nothing", facade: func(t *testing.T, b *boardengine.Board, boardPath string) {
			mustUpsertEntry(t, b, map[string]any{"slug": "idea", "title": "Idea", "labels": bugLabels})

			promoted, err := b.Promote("idea")
			if err != nil {
				t.Fatalf("Promote: %v", err)
			}
			if promoted.Kind != boardengine.KindTask {
				t.Errorf("promoted kind = %q; want task", promoted.Kind)
			}
			got, found, err := b.GetTask("idea")
			if err != nil || !found || got.Kind != boardengine.KindTask {
				t.Errorf("GetTask = %+v found=%v err=%v; want persisted kind task", got, found, err)
			}

			before := dataFiles(t, boardPath)
			boardJSON := filepath.Join(boardPath, "board.json")
			infoBefore, err := os.Stat(boardJSON)
			if err != nil {
				t.Fatalf("stat board.json: %v", err)
			}
			again, err := b.Promote("idea")
			if err != nil {
				t.Fatalf("second Promote: %v", err)
			}
			if again.Kind != boardengine.KindTask || again.Slug != "idea" {
				t.Errorf("second Promote = %+v; want idea unchanged as a task", again)
			}
			assertSameFiles(t, before, dataFiles(t, boardPath))
			infoAfter, err := os.Stat(boardJSON)
			if err != nil || !infoAfter.ModTime().Equal(infoBefore.ModTime()) {
				t.Errorf("board.json was rewritten by promoting a task: before %v, after %v, err %v", infoBefore.ModTime(), infoAfter.ModTime(), err)
			}

			if _, err := b.Promote("ghost"); err == nil {
				t.Errorf("Promote of a missing entry should fail")
			}
		}},
		{name: "promote/facade keeps the recipe and labels of an entry selected by id", facade: func(t *testing.T, b *boardengine.Board, _ string) {
			created, err := b.UpsertTask(map[string]any{"slug": "typed", "title": "Typed", "recipe": "batten", "labels": []string{"bug", "undecided"}})
			if err != nil {
				t.Fatalf("UpsertTask: %v", err)
			}
			promoted, err := b.Promote(created.ID)
			if err != nil {
				t.Fatalf("Promote: %v", err)
			}
			if promoted.Recipe != "batten" || promoted.Kind != boardengine.KindTask || !slices.Equal(promoted.Labels, []string{"bug", "undecided"}) {
				t.Errorf("promoted = recipe %q kind %q labels %v; want batten task [bug undecided]", promoted.Recipe, promoted.Kind, promoted.Labels)
			}
		}},
	})
}

func TestPruneVerbs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// raddleStore returns a case that prunes a board whose Sketch plan filed plan-a and plan-b,
	// with the done entries marked.
	raddleStore := func(done []string, apply bool, wantStores []string) func(t *testing.T, b *boardengine.Board, boardPath string) {
		return func(t *testing.T, _ *boardengine.Board, _ string) {
			b, boardPath := newTestBoard(t, withSketchVocabulary)
			// The entries are made before the store holds their slugs, which the store would refuse to make.
			for _, slug := range []string{"plan", "plan-a", "plan-b"} {
				mustUpsertEntry(t, b, map[string]any{"slug": slug, "title": slug, "kind": "task", "labels": bugLabels})
			}
			status := boardengine.StatusDone
			for _, slug := range done {
				if err := b.SetStatus(slug, &status); err != nil {
					t.Fatalf("SetStatus(%q) error = %v; want nil", slug, err)
				}
			}
			writeRaddleStore(t, boardPath, "plan", boardengine.RaddleStoreEntry{Hash: "h", Filed: []string{"plan-a", "plan-b"}})

			pruned, err := b.Prune(apply)

			if err != nil {
				t.Fatalf("Prune(%t) error = %v; want nil", apply, err)
			}
			if diff := cmp.Diff(wantStores, pruned.RaddleStores); diff != "" {
				t.Errorf("Prune(%t) raddle stores mismatch (-want +got):\n%s", apply, diff)
			}
			_, statErr := os.Stat(boardengine.RaddleStoreDir(boardPath, "plan"))
			wantGone := apply && len(wantStores) > 0
			if gone := os.IsNotExist(statErr); gone != wantGone {
				t.Errorf("store directory gone = %t (stat error %v); want %t", gone, statErr, wantGone)
			}
		}
	}

	runVerbRows(t, []verbRow{
		{name: "prune/store removes done entries and strips their slugs", store: func(t *testing.T, s *boardengine.Store) {
			upsertAll(t, s,
				map[string]any{"slug": "d1", "kind": "task"},
				map[string]any{"slug": "live", "kind": "task", "depends_on": []string{"d1"}},
				map[string]any{"slug": "waiting", "kind": "note", "depends_on": []string{"d1", "live"}},
				map[string]any{"slug": "d2"},
				map[string]any{"slug": "ab"},
			)
			done, abandoned := "done", "abandoned"
			for slug, status := range map[string]*string{"d1": &done, "d2": &done, "ab": &abandoned} {
				if err := s.SetStatus(slug, status); err != nil {
					t.Fatalf("SetStatus(%q) error = %v; want nil", slug, err)
				}
			}

			if removed := s.Prune(time.Time{}); !slices.Equal(removed, []string{"d1", "d2"}) {
				t.Errorf("removed = %v; want [d1 d2]", removed)
			}
			if _, ok := s.GetTask("d1"); ok {
				t.Errorf("d1 should be gone")
			}
			if _, ok := s.GetTask("ab"); !ok {
				t.Errorf("abandoned entry should survive")
			}
			if live, _ := s.GetTask("live"); len(live.DependsOn) != 0 {
				t.Errorf("depends_on not stripped: %v", live.DependsOn)
			}
			if waiting, _ := s.GetTask("waiting"); !slices.Equal(waiting.DependsOn, []string{"live"}) {
				t.Errorf("depends_on of note waiting = %v; want [live], the pruned d1 stripped", waiting.DependsOn)
			}
			if again := s.Prune(time.Time{}); len(again) != 0 {
				t.Errorf("second prune removed %v", again)
			}
		}},
		{name: "prune/store strips every order and keeps a done project a survivor names", store: func(t *testing.T, s *boardengine.Store) {
			upsertAll(t, s,
				map[string]any{"slug": "outer", "kind": "project"},
				map[string]any{"slug": "inner", "kind": "project", "project": "outer"},
				map[string]any{"slug": "kept-member", "kind": "task", "project": "inner"},
				map[string]any{"slug": "done-member", "kind": "task", "project": "inner", "status": "done"},
				map[string]any{"slug": "empty", "kind": "project", "status": "done"},
				map[string]any{"slug": "inner", "order": []string{"done-member", "kept-member"}},
				map[string]any{"slug": "outer", "status": "done"},
				map[string]any{"slug": "inner", "status": "done"},
			)
			if removed := s.Prune(time.Time{}); !slices.Equal(removed, []string{"done-member", "empty"}) {
				t.Errorf("removed = %v; want [done-member empty], the done projects outer and inner staying for kept-member", removed)
			}
			if inner, _ := s.GetTask("inner"); !slices.Equal(inner.Order, []string{"kept-member"}) {
				t.Errorf("order of inner = %v; want [kept-member]", inner.Order)
			}
		}},
		{name: "prune/facade keeps a done action for a week after it settled", facade: func(t *testing.T, _ *boardengine.Board, _ string) {
			b, boardPath := newTestBoard(t, func(cfg *boardengine.Config) {
				cfg.Clock = func() time.Time { return time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC) }
			})
			seedBoardJSON(t, boardPath,
				actionEntry(`"done"`, `,"action_settled":"2026-01-04T00:00:00Z"`),
				otherActionEntry(`"done"`, `,"action_settled":"2026-01-02T00:00:00Z"`))
			pruned, err := b.Prune(true)
			if err != nil || !slices.Equal(pruned.Removed, []string{"b"}) {
				t.Errorf("Prune = removed %v, error %v; want [b], the action that settled more than a week ago", pruned.Removed, err)
			}
		}},
		{name: "prune/facade removes a done entry and its design doc and keeps an abandoned one", facade: func(t *testing.T, b *boardengine.Board, boardPath string) {
			for _, slug := range []string{"finished", "dropped"} {
				mustUpsertEntry(t, b, map[string]any{"slug": slug, "title": slug, "labels": bugLabels, "body": "design of " + slug})
			}
			done, abandoned := "done", "abandoned"
			if err := b.SetStatus("finished", &done); err != nil {
				t.Fatalf("SetStatus done: %v", err)
			}
			if err := b.SetStatus("dropped", &abandoned); err != nil {
				t.Fatalf("SetStatus abandoned: %v", err)
			}
			if _, err := os.Stat(filepath.Join(boardPath, "proposal-finished.md")); err != nil {
				t.Fatalf("design doc missing before prune: %v", err)
			}

			boardJSONBefore, err := os.ReadFile(filepath.Join(boardPath, "board.json"))
			if err != nil {
				t.Fatalf("read board.json: %v", err)
			}
			dry, err := b.Prune(false)
			if err != nil {
				t.Fatalf("Prune(false): %v", err)
			}
			if !slices.Equal(dry.Removed, []string{"finished"}) {
				t.Errorf("dry run reported %v; want [finished]", dry.Removed)
			}
			if _, found, _ := b.GetTask("finished"); !found {
				t.Errorf("dry run removed the done entry")
			}
			if _, err := os.Stat(filepath.Join(boardPath, "proposal-finished.md")); err != nil {
				t.Errorf("dry run removed the design doc: %v", err)
			}
			if boardJSONAfter, err := os.ReadFile(filepath.Join(boardPath, "board.json")); err != nil || string(boardJSONAfter) != string(boardJSONBefore) {
				t.Errorf("dry run changed board.json (read err %v)", err)
			}

			pruned, err := b.Prune(true)
			if err != nil {
				t.Fatalf("Prune: %v", err)
			}
			if !slices.Equal(pruned.Removed, []string{"finished"}) {
				t.Errorf("removed = %v; want [finished]", pruned.Removed)
			}
			if _, err := os.Stat(filepath.Join(boardPath, "proposal-finished.md")); !os.IsNotExist(err) {
				t.Errorf("design doc of pruned entry must be gone; stat err = %v", err)
			}
			if _, err := os.Stat(filepath.Join(boardPath, "proposal-dropped.md")); err != nil {
				t.Errorf("design doc of abandoned entry must stay: %v", err)
			}
			if _, found, _ := b.GetTask("dropped"); !found {
				t.Errorf("abandoned entry must survive prune")
			}
		}},
		{name: "prune/facade removes a raddle store once every entry it names is done", facade: raddleStore([]string{"plan", "plan-a", "plan-b"}, true, []string{"plan"})},
		{name: "prune/facade keeps a raddle store while a filed entry is open", facade: raddleStore([]string{"plan", "plan-a"}, true, []string{})},
		{name: "prune/facade keeps a raddle store while the Sketch entry is open", facade: raddleStore([]string{"plan-a", "plan-b"}, true, []string{})},
		{name: "prune/facade dry run reports a raddle store and keeps it", facade: raddleStore([]string{"plan", "plan-a", "plan-b"}, false, []string{"plan"})},
	})
}
