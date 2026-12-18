// taskguard_test.go covers the refusal of a write that creates or promotes a task from a run agent's session,
// and the refusal of a write from the run relay's or the autonomy module's session that goes beyond its one write.
// The refusals live in taskguard.go, and these tests drive them through the Board facade.

package boardengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestTaskCreationGuard pins which writes a run agent's session may make, and that a run relay writes only a user note.
// It also pins that the operator, the hub orch and an orch thread may create a task.
// So may a run of a hub that owns the board's hub as a sandbox.
// It also pins that the autonomy module's session, scoped to a beam or not, writes only the removal of a note.
// That includes a note another entry's depends_on names.
// A refused row leaves board.json byte-identical.
// A note an agent of a run of the board's hub adds carries the slug its session name carries as filed_by,
// and no other note does.
func TestTaskCreationGuard(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const runAgent = "ly:some-task:webster"
	existingTask := map[string]any{"slug": "existing", "title": "Existing", "kind": "task", "labels": []string{"bug"}}
	existingNote := map[string]any{"slug": "idea", "title": "Idea", "kind": "note", "labels": []string{"bug"}}
	waiterOnNote := map[string]any{"slug": "waiter", "title": "Waiter", "kind": "task", "labels": []string{"bug"}, "depends_on": []string{"idea"}}
	newTask := map[string]any{"slug": "follow-up", "title": "Follow-up", "kind": "task", "labels": []string{"bug"}}
	upsertNewTask := func(b *boardengine.Board) error {
		_, err := b.UpsertTask(newTask)
		return err
	}

	tests := []struct {
		name       string
		strandName string
		// sandboxOwnerRun is the board's Config.SandboxOwnerRun; nil sets none.
		sandboxOwnerRun func() (bool, error)
		act             func(b *boardengine.Board) error
		// refused names the slug the refusal must name; empty means the write passes.
		refused string
		// moduleRefusal marks a refusal of the autonomy module's session, whose message differs from the others'.
		moduleRefusal bool
		// filedBy maps the slug of each entry a passed write leaves to the filed_by it must carry.
		filedBy map[string]string
	}{
		{name: "a run of a hub that does not own this hub upserts a new task", strandName: runAgent, refused: "follow-up",
			sandboxOwnerRun: func() (bool, error) { return false, nil }, act: upsertNewTask},
		{name: "a run whose hub's sandbox list does not read upserts a new task", strandName: runAgent, refused: "follow-up",
			sandboxOwnerRun: func() (bool, error) { return false, errors.New("creel.yaml does not read") }, act: upsertNewTask},
		{name: "upsert a new task", strandName: runAgent, refused: "follow-up", act: func(b *boardengine.Board) error {
			_, err := b.UpsertTask(newTask)
			return err
		}},
		{name: "upsert a note to kind task", strandName: runAgent, refused: "idea", act: func(b *boardengine.Board) error {
			_, err := b.UpsertTask(map[string]any{"slug": "idea", "kind": "task"})
			return err
		}},
		{name: "promote a note", strandName: runAgent, refused: "idea", act: func(b *boardengine.Board) error {
			_, err := b.Promote("idea")
			return err
		}},
		{name: "batch carrying a new task", strandName: runAgent, refused: "follow-up", act: func(b *boardengine.Board) error {
			_, err := b.UpsertTasksBatch([]map[string]any{{"slug": "existing", "body": "new"}, newTask})
			return err
		}},
		{name: "merge upserting a new task", strandName: runAgent, refused: "follow-up", act: func(b *boardengine.Board) error {
			_, _, err := b.MergeTasks([]string{"existing"}, newTask, nil)
			return err
		}},
		{name: "a triage session with no triage record reader upserts a new task", strandName: "ly:some-beam:triage", refused: "follow-up",
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(newTask)
				return err
			}},

		{name: "a run agent files a note", strandName: runAgent, filedBy: map[string]string{"finding": "some-task"}, act: func(b *boardengine.Board) error {
			_, err := b.UpsertTask(map[string]any{"slug": "finding", "title": "Finding", "kind": "note", "labels": []string{"bug"}})
			return err
		}},
		{name: "a run of another hub files a note", strandName: "ab:some-task:webster", filedBy: map[string]string{"finding": ""}, act: func(b *boardengine.Board) error {
			_, err := b.UpsertTask(map[string]any{"slug": "finding", "title": "Finding", "kind": "note", "labels": []string{"bug"}})
			return err
		}},
		{name: "a run agent edits an existing note", strandName: runAgent, filedBy: map[string]string{"idea": ""}, act: func(b *boardengine.Board) error {
			_, err := b.UpsertTask(map[string]any{"slug": "idea", "body": "new"})
			return err
		}},
		{name: "an orch thread files a note", strandName: "ly:some-task:orch", filedBy: map[string]string{"finding": ""}, act: func(b *boardengine.Board) error {
			_, err := b.UpsertTask(map[string]any{"slug": "finding", "title": "Finding", "kind": "note", "labels": []string{"bug"}})
			return err
		}},
		{name: "a run agent edits an existing task", strandName: runAgent, act: func(b *boardengine.Board) error {
			_, err := b.UpsertTask(map[string]any{"slug": "existing", "body": "new"})
			return err
		}},
		{name: "a run agent renames a task", strandName: runAgent, act: func(b *boardengine.Board) error {
			_, err := b.Rename("existing", "renamed")
			return err
		}},
		{name: "a run of a hub that owns this hub as a sandbox upserts a new task", strandName: runAgent,
			sandboxOwnerRun: func() (bool, error) { return true, nil }, act: upsertNewTask},
		{name: "a run of a hub that owns this hub as a sandbox promotes a note", strandName: runAgent,
			sandboxOwnerRun: func() (bool, error) { return true, nil }, act: func(b *boardengine.Board) error {
				_, err := b.Promote("idea")
				return err
			}},
		{name: "the operator creates a task", act: func(b *boardengine.Board) error {
			_, err := b.UpsertTask(newTask)
			return err
		}},
		{name: "the hub orch promotes a note", strandName: "ly:orch", act: func(b *boardengine.Board) error {
			_, err := b.Promote("idea")
			return err
		}},
		{name: "an orch thread creates a task", strandName: "ly:some-task:orch", act: func(b *boardengine.Board) error {
			_, err := b.UpsertTask(newTask)
			return err
		}},
		{name: "a numbered orch thread creates a task", strandName: "ly:some-task:orch-2", act: func(b *boardengine.Board) error {
			_, err := b.UpsertTask(newTask)
			return err
		}},
		{name: "a slug-free non-orch session creates a task", strandName: "ly:webster", act: func(b *boardengine.Board) error {
			_, err := b.UpsertTask(newTask)
			return err
		}},

		{name: "the run relay files a user note", strandName: "ly:RELAY", filedBy: map[string]string{"step-p": ""}, act: func(b *boardengine.Board) error {
			_, err := b.UpsertTask(map[string]any{"slug": "step-p", "title": "Step", "kind": "note", "labels": []string{boardengine.UserType}})
			return err
		}},
		{name: "a beam's run relay files a note of another type", strandName: "ly:some-beam:RELAY", refused: "finding", act: func(b *boardengine.Board) error {
			_, err := b.UpsertTask(map[string]any{"slug": "finding", "title": "Finding", "kind": "note", "labels": []string{"bug"}})
			return err
		}},
		{name: "the run relay edits a task", strandName: "ly:RELAY", refused: "existing", act: func(b *boardengine.Board) error {
			_, err := b.UpsertTask(map[string]any{"slug": "existing", "body": "new"})
			return err
		}},
		{name: "the run relay labels a note user", strandName: "ly:RELAY", refused: "idea", act: func(b *boardengine.Board) error {
			_, err := b.UpsertTask(map[string]any{"slug": "idea", "labels": []string{boardengine.UserType}})
			return err
		}},

		{name: "the autonomy module removes a note another entry depends on", strandName: "ly:AUTONOMY", act: func(b *boardengine.Board) error {
			return b.RemoveTask("idea")
		}},
		{name: "a beam's autonomy module removes a note another entry depends on", strandName: "ly:some-beam:AUTONOMY", act: func(b *boardengine.Board) error {
			return b.RemoveTask("idea")
		}},
		{name: "the autonomy module removes a task that is not done", strandName: "ly:AUTONOMY", refused: "existing", moduleRefusal: true,
			act: func(b *boardengine.Board) error {
				return b.RemoveTask("existing")
			}},
		{name: "a beam's autonomy module removes a task that is not done", strandName: "ly:some-beam:AUTONOMY", refused: "existing", moduleRefusal: true,
			act: func(b *boardengine.Board) error {
				return b.RemoveTask("existing")
			}},
		{name: "the autonomy module upserts a new note", strandName: "ly:AUTONOMY", refused: "finding", moduleRefusal: true,
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "finding", "title": "Finding", "kind": "note", "labels": []string{"bug"}})
				return err
			}},
		{name: "the autonomy module edits a note", strandName: "ly:AUTONOMY", refused: "idea", moduleRefusal: true,
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "idea", "body": "new"})
				return err
			}},
		{name: "a beam's autonomy module edits a note", strandName: "ly:some-beam:AUTONOMY", refused: "idea", moduleRefusal: true,
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "idea", "body": "new"})
				return err
			}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			boardPath := t.TempDir()
			types := append(slices.Clone(testTypes), boardengine.Label{Name: boardengine.UserType})
			config := boardengine.Config{Path: boardPath, Readme: "Home.md", DesignPrefix: "proposal-", Types: types, Labels: testLabels, SkipGit: true}
			seeder := boardengine.New(config)
			for _, seed := range []map[string]any{existingTask, existingNote, waiterOnNote} {
				if _, err := seeder.UpsertTask(seed); err != nil {
					t.Fatalf("seed %v: %v", seed["slug"], err)
				}
			}
			before, err := os.ReadFile(filepath.Join(boardPath, "board.json"))
			if err != nil {
				t.Fatalf("read board.json: %v", err)
			}
			config.StrandName, config.HubShortname = tt.strandName, "ly"
			config.SandboxOwnerRun = tt.sandboxOwnerRun

			err = tt.act(boardengine.New(config))

			if tt.refused == "" {
				if err != nil {
					t.Fatalf("write refused: %v", err)
				}
				tasks, err := boardengine.ReadTasks(boardPath)
				if err != nil {
					t.Fatalf("ReadTasks() = %v; want nil", err)
				}
				for _, task := range tasks {
					if want, checked := tt.filedBy[task.Slug]; checked && task.FiledBy != want {
						t.Errorf("%s filed_by = %q; want %q", task.Slug, task.FiledBy, want)
					}
				}
				return
			}
			if err == nil {
				t.Fatal("write passed; want it refused")
			}
			refusalMark := `"kind":"note"`
			if tt.moduleRefusal {
				refusalMark = "the autonomy module"
			}
			for _, want := range []string{tt.strandName, `"` + tt.refused + `"`, refusalMark} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("message %q lacks %q", err.Error(), want)
				}
			}
			after, err := os.ReadFile(filepath.Join(boardPath, "board.json"))
			if err != nil {
				t.Fatalf("read board.json: %v", err)
			}
			if string(after) != string(before) {
				t.Error("board.json changed on a refused write")
			}
		})
	}
}
