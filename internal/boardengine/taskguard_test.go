// taskguard_test.go pins which board writes each kind of session may make, and which are refused.
// The refusals live in `taskguard.go`.
// A run agent may not create, promote or release a task, unless its hub owns the board's hub as a sandbox.
// Nor may it change a run status but to done.
// A run relay or the autonomy module may not write beyond its one write.
// It also pins the project a run agent's new note goes into.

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

func TestTaskCreationGuard(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const runAgent = "ly:some-task:weaver"
	seeds := []map[string]any{
		{"slug": "existing", "title": "Existing", "kind": "task", "labels": []string{"bug"}},
		{"slug": "idea", "title": "Idea", "kind": "note", "labels": []string{"bug"}},
		{"slug": "waiter", "title": "Waiter", "kind": "task", "labels": []string{"bug"}, "depends_on": []string{"idea"}},
		{"slug": "home", "title": "Home", "kind": "project", "labels": []string{"bug"}},
		{"slug": "other", "title": "Other", "kind": "project", "labels": []string{"bug"}},
		{"slug": "closed", "title": "Closed", "kind": "project", "labels": []string{"bug"}},
		{"slug": "home-task", "title": "Home task", "kind": "task", "labels": []string{"bug"}, "project": "home"},
		{"slug": "closed-task", "title": "Closed task", "kind": "task", "labels": []string{"bug"}, "project": "closed"},
		{"slug": "held", "title": "Held", "kind": "task", "labels": []string{"bug"}, "status": "running · Weave"},
		{"slug": "finished", "title": "Finished", "kind": "task", "labels": []string{"bug"}, "status": "done"},
	}
	setStatus := func(slug string, status *string) func(b *boardengine.Board) error {
		return func(b *boardengine.Board) error {
			_, _, err := b.SetStatusReleasingProject(slug, status)
			return err
		}
	}
	upsertFinding := func(b *boardengine.Board) error {
		_, err := b.UpsertTask(map[string]any{"slug": "finding", "title": "Finding", "kind": "note", "labels": []string{"bug"}})
		return err
	}
	newTask := map[string]any{"slug": "follow-up", "title": "Follow-up", "kind": "task", "labels": []string{"bug"}}
	upsertNewTask := func(b *boardengine.Board) error {
		_, err := b.UpsertTask(newTask)
		return err
	}

	tests := []struct {
		name       string
		strandName string
		// Reports whether the run's hub owns this board's hub as a sandbox; nil leaves that check unset.
		sandboxOwnerRun func() (bool, error)
		act             func(b *boardengine.Board) error
		// refused names the slug the refusal must name; empty means the write passes.
		refused string
		// moduleRefusal marks a refusal of the autonomy module's session, whose message differs from the others'.
		moduleRefusal bool
		// draftRefusal marks a refusal only the operator's word lifts, whose way forward is the orch and not a note.
		draftRefusal bool
		// filedBy maps the slug of each entry a passed write leaves to the filed_by it must carry.
		filedBy map[string]string
		// projects maps the slug of each entry a passed write leaves to the project it must name, "" for the root.
		projects map[string]string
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

		{name: "a run agent releases a draft task", strandName: runAgent, refused: "existing", draftRefusal: true, act: setStatus("existing", nil)},
		{name: "a run agent marks a draft task done", strandName: runAgent, refused: "existing", draftRefusal: true, act: setStatus("existing", strPtr("done"))},
		{name: "a run agent releases a project's draft member", strandName: runAgent, refused: "home-task", draftRefusal: true, act: setStatus("home", nil)},
		{name: "a run agent's batch releases a draft task", strandName: runAgent, refused: "existing", draftRefusal: true, act: func(b *boardengine.Board) error {
			_, err := b.UpsertTasksBatch([]map[string]any{{"slug": "idea", "body": "new"}, {"slug": "existing", "status": nil}})
			return err
		}},
		{name: "a run agent's merge releases a draft task", strandName: runAgent, refused: "existing", draftRefusal: true, act: func(b *boardengine.Board) error {
			_, _, err := b.MergeTasks(nil, map[string]any{"slug": "idea", "body": "new"}, &boardengine.MergeStatusUpdate{Selector: "existing"})
			return err
		}},
		{name: "a run agent clears its run status", strandName: "ly:held:weaver", refused: "held", act: setStatus("held", nil)},
		{name: "a run agent replaces its run status by a word", strandName: "ly:held:weaver", refused: "held", act: setStatus("held", strPtr("active"))},
		{name: "a run agent moves its run status to another row", strandName: "ly:held:weaver", refused: "held", act: setStatus("held", strPtr("running · Preflight"))},
		{name: "a run agent's upsert clears its run status", strandName: "ly:held:weaver", refused: "held", act: func(b *boardengine.Board) error {
			_, err := b.UpsertTask(map[string]any{"slug": "held", "status": nil})
			return err
		}},
		{name: "a run agent marks its entry done", strandName: "ly:held:weaver", act: setStatus("held", strPtr("done"))},
		{name: "a run agent releases a done task", strandName: runAgent, refused: "finished", draftRefusal: true, act: setStatus("finished", nil)},
		{name: "a run agent gives a done task a run status", strandName: runAgent, refused: "finished", draftRefusal: true,
			act: setStatus("finished", strPtr("running · Weave"))},
		{name: "a run agent makes a done task a note", strandName: runAgent, refused: "finished", draftRefusal: true,
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "finished", "kind": "note"})
				return err
			}},
		{name: "lym releases a draft task and ends a run in a run agent's session", strandName: runAgent, act: func(b *boardengine.Board) error {
			return errors.Join(b.SetStatus("existing", nil), b.SetStatus("held", nil))
		}},
		{name: "a run of a hub that owns this hub as a sandbox releases a draft task", strandName: runAgent,
			sandboxOwnerRun: func() (bool, error) { return true, nil }, act: setStatus("existing", nil)},
		{name: "an orch thread releases a draft task", strandName: "ly:some-task:orch", act: setStatus("existing", nil)},

		{name: "a run agent files a note", strandName: runAgent, filedBy: map[string]string{"finding": "some-task"}, act: func(b *boardengine.Board) error {
			_, err := b.UpsertTask(map[string]any{"slug": "finding", "title": "Finding", "kind": "note", "labels": []string{"bug"}})
			return err
		}},
		{name: "a run of another hub files a note", strandName: "ab:home-task:weaver",
			filedBy: map[string]string{"finding": ""}, projects: map[string]string{"finding": ""}, act: upsertFinding},
		{name: "a run agent edits an existing note", strandName: runAgent, filedBy: map[string]string{"idea": ""}, act: func(b *boardengine.Board) error {
			_, err := b.UpsertTask(map[string]any{"slug": "idea", "body": "new"})
			return err
		}},
		{name: "an orch thread files a note", strandName: "ly:home-task:orch",
			filedBy: map[string]string{"finding": ""}, projects: map[string]string{"finding": ""}, act: upsertFinding},
		{name: "a run of a task in a project batches notes with, without and with an empty project", strandName: "ly:home-task:weaver",
			projects: map[string]string{"unnamed": "home", "named": "other", "emptied": "", "idea": ""},
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTasksBatch([]map[string]any{
					{"slug": "unnamed", "title": "Unnamed", "labels": []string{"bug"}},
					{"slug": "named", "title": "Named", "labels": []string{"bug"}, "project": "other"},
					{"slug": "emptied", "title": "Emptied", "labels": []string{"bug"}, "project": ""},
					{"slug": "idea", "body": "new"},
				})
				return err
			}},
		{name: "a run on a project's own entry files a note", strandName: "ly:home:weaver", projects: map[string]string{"finding": "home"}, act: upsertFinding},
		{name: "a run of a task in a done project files a note", strandName: "ly:closed-task:weaver", projects: map[string]string{"finding": ""}, act: upsertFinding},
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
		{name: "a slug-free non-orch session creates a task", strandName: "ly:weaver", act: func(b *boardengine.Board) error {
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
			if _, err := seeder.UpsertTasksBatch(seeds); err != nil {
				t.Fatalf("seed the board: %v", err)
			}
			if tt.projects != nil {
				if _, err := seeder.UpsertTask(map[string]any{"slug": "closed", "status": "done"}); err != nil {
					t.Fatalf("close the project: %v", err)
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
					if want, checked := tt.projects[task.Slug]; checked && task.Project != want {
						t.Errorf("%s project = %q; want %q", task.Slug, task.Project, want)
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
			if tt.draftRefusal {
				refusalMark = "name it to the orch"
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
