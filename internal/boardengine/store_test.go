// store_test.go — unit tests for the Store (store.go).
//
// CRUD, sequential ID assignment, and every validation rule: dangling deps, isolated/kind/label constraints, cycle detection, and batch/merge atomicity.

package boardengine_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestUpsertTaskNewTaskSequentialID(t *testing.T) {
	tiergate.Require(t, 0)
	s := boardengine.NewStore("")

	task1, err := s.UpsertTask(map[string]any{
		"slug":  "task1",
		"title": "Task 1",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if task1.ID != 0 {
		t.Errorf("expected ID 0, got %d", task1.ID)
	}

	task2, err := s.UpsertTask(map[string]any{
		"slug":  "task2",
		"title": "Task 2",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if task2.ID != 1 {
		t.Errorf("expected ID 1, got %d", task2.ID)
	}
}

func TestUpsertTaskDefaults(t *testing.T) {
	tiergate.Require(t, 0)
	s := boardengine.NewStore("")

	task, err := s.UpsertTask(map[string]any{
		"slug": "task1",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(task.DependsOn) != 0 {
		t.Errorf("expected empty DependsOn, got %v", task.DependsOn)
	}
	if task.Isolated {
		t.Errorf("expected Isolated=false, got true")
	}
	if task.Kind != boardengine.KindNote {
		t.Errorf("expected Kind=note, got %q", task.Kind)
	}
	if task.Labels == nil || len(task.Labels) != 0 {
		t.Errorf("expected empty non-nil Labels, got %#v", task.Labels)
	}

	if err := s.UpsertTasksBatch([]map[string]any{{"slug": "task2"}}); err != nil {
		t.Fatalf("batch: %v", err)
	}
	batched, _ := s.GetTask("task2")
	if batched.Kind != boardengine.KindNote || len(batched.Labels) != 0 {
		t.Errorf("batch defaults: got kind=%q labels=%v", batched.Kind, batched.Labels)
	}
}

func TestUpsertKindAndRetiredKeys(t *testing.T) {
	tiergate.Require(t, 0)
	s := boardengine.NewStore("")

	_, err := s.UpsertTask(map[string]any{"slug": "a", "kind": "epic"})
	if err == nil || !stringContains(err.Error(), "kind") {
		t.Errorf("expected kind error, got %v", err)
	}
	if err := s.UpsertTasksBatch([]map[string]any{{"slug": "a", "kind": "epic"}}); err == nil {
		t.Errorf("expected batch kind error")
	}

	for key, wantHint := range map[string]string{"tier": `"kind"`, "type": `"labels"`, "deferred": `"kind": "note"`,
		"pull_request": `"pull_request": "<review|off|trail>"`, "notify_on_land": `"land_notice": "on"`} {
		_, err = s.UpsertTask(map[string]any{"slug": "a", key: 1})
		if err == nil || !stringContains(err.Error(), "unknown field") || !stringContains(err.Error(), wantHint) {
			t.Errorf("key %q: expected unknown-field refusal naming %s, got %v", key, wantHint, err)
		}
	}

	if _, err := s.UpsertTask(map[string]any{"slug": "b", "kind": "task", "labels": []string{"bug"}}); err != nil {
		t.Fatalf("valid kind and labels refused: %v", err)
	}
	if _, err := s.UpsertTask(map[string]any{"slug": "b", "kind": "epic"}); err == nil {
		t.Errorf("patch to kind epic should be refused")
	}
}

func TestKindDependencyRules(t *testing.T) {
	tiergate.Require(t, 0)
	// seed builds a task "dep" and a note "idea", with no vocabulary so labels are not checked.
	seed := func(t *testing.T) *boardengine.Store {
		t.Helper()
		s := boardengine.NewStore("")
		if _, err := s.UpsertTask(map[string]any{"slug": "dep", "kind": "task"}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.UpsertTask(map[string]any{"slug": "idea", "kind": "note"}); err != nil {
			t.Fatal(err)
		}
		return s
	}

	t.Run("a note carries depends_on through upsert, set-deps and a demotion", func(t *testing.T) {
		s := seed(t)
		if _, err := s.UpsertTask(map[string]any{"slug": "n", "kind": "note", "depends_on": []string{"dep"}}); err != nil {
			t.Fatalf("UpsertTask(note n depending on dep) error = %v; want nil", err)
		}
		if err := s.SetDeps("idea", []string{"dep"}); err != nil {
			t.Fatalf("SetDeps(idea, [dep]) error = %v; want nil", err)
		}
		if _, err := s.UpsertTask(map[string]any{"slug": "x", "kind": "task", "depends_on": []string{"dep"}}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.UpsertTask(map[string]any{"slug": "x", "kind": "note"}); err != nil {
			t.Fatalf("demoting task x that has depends_on: error = %v; want nil", err)
		}
		for _, slug := range []string{"n", "idea", "x"} {
			if got, _ := s.GetTask(slug); got.Kind != boardengine.KindNote || !slices.Equal(got.DependsOn, []string{"dep"}) {
				t.Errorf("GetTask(%s) = kind %q, depends_on %v; want a note depending on [dep]", slug, got.Kind, got.DependsOn)
			}
		}
	})

	t.Run("a task and a note each take a note as a dependency", func(t *testing.T) {
		s := seed(t)
		if _, err := s.UpsertTask(map[string]any{"slug": "x", "kind": "task", "depends_on": []string{"dep", "idea"}}); err != nil {
			t.Fatalf("UpsertTask(task x depending on note idea) error = %v; want nil", err)
		}
		if _, err := s.UpsertTask(map[string]any{"slug": "n", "kind": "note", "depends_on": []string{"idea"}}); err != nil {
			t.Fatalf("UpsertTask(note n depending on note idea) error = %v; want nil", err)
		}
		if got, _ := s.GetTask("x"); !slices.Equal(got.DependsOn, []string{"dep", "idea"}) {
			t.Errorf("GetTask(x) depends_on = %v; want [dep idea]", got.DependsOn)
		}
		if got, _ := s.GetTask("n"); !slices.Equal(got.DependsOn, []string{"idea"}) {
			t.Errorf("GetTask(n) depends_on = %v; want [idea]", got.DependsOn)
		}
	})

	t.Run("a cycle through a note is refused", func(t *testing.T) {
		s := seed(t)
		if _, err := s.UpsertTask(map[string]any{"slug": "x", "kind": "task", "depends_on": []string{"idea"}}); err != nil {
			t.Fatal(err)
		}
		err := s.SetDeps("idea", []string{"x"})
		if err == nil || !stringContains(err.Error(), "cycle detected") {
			t.Errorf("SetDeps(idea, [x]) error = %v; want a cycle refusal", err)
		}
	})

	t.Run("demoting a task another entry depends on is allowed", func(t *testing.T) {
		s := seed(t)
		if _, err := s.UpsertTask(map[string]any{"slug": "x", "kind": "task", "depends_on": []string{"dep"}}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.UpsertTask(map[string]any{"slug": "dep", "kind": "note"}); err != nil {
			t.Fatalf("demoting dep to a note error = %v; want nil", err)
		}
		if got, _ := s.GetTask("dep"); got.Kind != boardengine.KindNote {
			t.Errorf("GetTask(dep) kind = %q; want note", got.Kind)
		}
	})

	t.Run("a dependency on a note stays pending even when the note is done", func(t *testing.T) {
		s := seed(t)
		if _, err := s.UpsertTask(map[string]any{"slug": "x", "kind": "task", "depends_on": []string{"idea"}}); err != nil {
			t.Fatal(err)
		}
		if err := s.SetStatus("idea", stringPtr("done")); err != nil {
			t.Fatal(err)
		}
		for _, brief := range s.ListTasksBrief(nil) {
			if brief.Slug == "x" && !slices.Equal(brief.Pending, []string{"idea"}) {
				t.Errorf("ListTasksBrief() x pending = %v; want [idea]", brief.Pending)
			}
		}
	})

	t.Run("a project carrying a task-only field refused naming the field", func(t *testing.T) {
		for field, value := range map[string]any{
			"depends_on":   []string{"dep"},
			"recipe":       "darn",
			"profile":      "light",
			"run_settings": map[string]any{"loom": map[string]any{"code_max_bounces": 1}},
			"priority":     "high",
		} {
			s := seed(t)
			_, err := s.UpsertTask(map[string]any{"slug": "p", "kind": "project", field: value})
			if err == nil || !stringContains(err.Error(), `"p"`) || !stringContains(err.Error(), field) {
				t.Errorf("project with %s: expected refusal naming p and the field, got %v", field, err)
			}
		}
		if _, err := seed(t).UpsertTask(map[string]any{"slug": "p", "kind": "project", "title": "P"}); err != nil {
			t.Errorf("a bare project refused: %v", err)
		}
	})

	t.Run("a task or a note carrying order or beam is refused naming the field", func(t *testing.T) {
		for _, kind := range []string{"task", "note"} {
			for field, value := range map[string]any{"order": []string{"dep"}, "beam": true} {
				fields := map[string]any{"slug": "x", "kind": kind, field: value}
				if _, err := boardengine.NewTask(fields, 1); err == nil || !stringContains(err.Error(), field) {
					t.Errorf("%s with %s: expected refusal naming the field, got %v", kind, field, err)
				}
			}
		}
	})
}

func TestRemoveTaskStripsTheSlugFromDependsOn(t *testing.T) {
	tiergate.Require(t, 0)
	seed := func(t *testing.T) *boardengine.Store {
		t.Helper()
		s := boardengine.NewStore("")
		for _, fields := range []map[string]any{
			{"slug": "gone", "kind": "task"},
			{"slug": "stays", "kind": "task"},
			{"slug": "waiting-task", "kind": "task", "depends_on": []string{"gone", "stays"}},
			{"slug": "waiting-note", "kind": "note", "depends_on": []string{"stays", "gone"}},
		} {
			if _, err := s.UpsertTask(fields); err != nil {
				t.Fatalf("seed %v: %v", fields["slug"], err)
			}
		}
		return s
	}

	t.Run("a removed entry leaves the depends_on of a task and a note and their other dependencies stay", func(t *testing.T) {
		s := seed(t)
		if err := s.RemoveTask("gone"); err != nil {
			t.Fatalf("RemoveTask(gone) error = %v; want nil", err)
		}
		for _, slug := range []string{"waiting-task", "waiting-note"} {
			if got, _ := s.GetTask(slug); !slices.Equal(got.DependsOn, []string{"stays"}) {
				t.Errorf("GetTask(%s) depends_on = %v; want [stays]", slug, got.DependsOn)
			}
		}
	})

	t.Run("a merge that upserts a removed slug again keeps the dependencies on it", func(t *testing.T) {
		s := seed(t)
		if _, err := s.MergeTasks([]string{"gone", "stays"}, map[string]any{"slug": "gone", "kind": "task"}, nil); err != nil {
			t.Fatalf("MergeTasks() error = %v; want nil", err)
		}
		for slug, want := range map[string][]string{"waiting-task": {"gone"}, "waiting-note": {"gone"}} {
			if got, _ := s.GetTask(slug); !slices.Equal(got.DependsOn, want) {
				t.Errorf("GetTask(%s) depends_on = %v; want %v, the merged-away stays stripped", slug, got.DependsOn, want)
			}
		}
	})
}

func TestUpsertTaskPreservesFields(t *testing.T) {
	tiergate.Require(t, 0)
	s := boardengine.NewStore("")

	// Create a task
	_, err := s.UpsertTask(map[string]any{
		"slug":  "task1",
		"title": "Original",
		"brief": "Original brief",
		"body":  "Original body",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// (c) update preserves unmentioned fields
	task, err := s.UpsertTask(map[string]any{
		"slug":  "task1",
		"title": "Updated",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if task.Title != "Updated" {
		t.Errorf("expected title Updated, got %s", task.Title)
	}
	if task.Brief != "Original brief" {
		t.Errorf("expected brief Original brief, got %s", task.Brief)
	}
	if task.Body != "Original body" {
		t.Errorf("expected body Original body, got %s", task.Body)
	}
}

func TestUpsertTaskGroupKeyError(t *testing.T) {
	tiergate.Require(t, 0)
	s := boardengine.NewStore("")

	// (d) The store allowlist rejects the `group` key.
	_, err := s.UpsertTask(map[string]any{
		"slug":  "task1",
		"group": "something",
	})
	if err == nil {
		t.Fatalf("expected error for group key")
	}
	if err.Error() != `unknown field: "group"` {
		t.Errorf("unexpected error message: %v", err)
	}
}

// TestUpsertRefusesTheArrasRecipe pins that a write giving an entry the arras recipe is refused with nothing written,
// and that the motif recipe its refusal names as the way forward is taken.
func TestUpsertRefusesTheArrasRecipe(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// prior is the entry upserted before the arras write, nil for none.
		prior      map[string]any
		wantRecipe string
	}{
		{name: "ANewEntry", prior: nil, wantRecipe: ""},
		{name: "AnEntryOfAnotherRecipe", prior: map[string]any{"slug": "design", "title": "Design", "kind": "task", "recipe": "darn"}, wantRecipe: "darn"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := boardengine.NewStore("")
			if tt.prior != nil {
				if _, err := s.UpsertTask(tt.prior); err != nil {
					t.Fatalf("UpsertTask(prior) = %v; want nil", err)
				}
			}

			_, err := s.UpsertTask(map[string]any{"slug": "design", "title": "Design", "kind": "task", "recipe": "arras"})
			if err == nil || !strings.Contains(err.Error(), `"recipe":"motif"`) {
				t.Fatalf("UpsertTask(recipe arras) = %v; want a refusal naming \"recipe\":\"motif\"", err)
			}
			task, _ := s.GetTask("design")
			if task.Recipe != tt.wantRecipe {
				t.Errorf("recipe after the refused write = %q; want %q", task.Recipe, tt.wantRecipe)
			}

			err = s.UpsertTasksBatch([]map[string]any{{"slug": "design", "title": "Design", "kind": "task", "recipe": "arras"}})
			if err == nil || !strings.Contains(err.Error(), `"recipe":"motif"`) {
				t.Fatalf("UpsertTasksBatch(recipe arras) = %v; want a refusal naming \"recipe\":\"motif\"", err)
			}
			task, _ = s.GetTask("design")
			if task.Recipe != tt.wantRecipe {
				t.Errorf("recipe after the refused batch = %q; want %q", task.Recipe, tt.wantRecipe)
			}

			if _, err := s.UpsertTask(map[string]any{"slug": "design", "title": "Design", "kind": "task", "recipe": "motif"}); err != nil {
				t.Fatalf("UpsertTask(recipe motif) = %v; want nil", err)
			}
			if task, _ := s.GetTask("design"); task.Recipe != "motif" {
				t.Errorf("recipe after the way forward = %q; want %q", task.Recipe, "motif")
			}
		})
	}
}

// TestUpsertFieldAllowlist verifies that the store rejects unknown upsert fields on all three entry points:
// UpsertTask, UpsertTasksBatch, and MergeTasks.
// It also verifies that `status` is in the allowed set and is persisted correctly.
func TestUpsertFieldAllowlist(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("upsert_stray_phase_key_errors", func(t *testing.T) {
		s := boardengine.NewStore("")
		_, err := s.UpsertTask(map[string]any{
			"slug":  "task1",
			"phase": "active",
		})
		if err == nil {
			t.Fatalf("expected error for stray phase key")
		}
		// The "phase" key gets a hint toward the "status" field.
		wantSubstr := `unknown field: "phase"`
		if !stringContains(err.Error(), wantSubstr) {
			t.Errorf("expected error containing %q, got %v", wantSubstr, err)
		}
		if !stringContains(err.Error(), "status") {
			t.Errorf("expected hint mentioning 'status', got %v", err)
		}
	})

	t.Run("upsert_typo_key_errors", func(t *testing.T) {
		s := boardengine.NewStore("")
		_, err := s.UpsertTask(map[string]any{
			"slug":  "task1",
			"titel": "A",
		})
		if err == nil {
			t.Fatalf("expected error for typo key 'titel'")
		}
		if !stringContains(err.Error(), `"titel"`) {
			t.Errorf("expected error to name the offending key, got %v", err)
		}
	})

	t.Run("upsert_record_body_sha256_key_errors", func(t *testing.T) {
		s := boardengine.NewStore("")
		_, err := s.UpsertTask(map[string]any{
			"slug":               "task1",
			"record_body_sha256": "abc",
		})
		if err == nil || !stringContains(err.Error(), `unknown field: "record_body_sha256"`) {
			t.Errorf("expected unknown-field refusal naming record_body_sha256, got %v", err)
		}
	})

	t.Run("upsert_triage_skip_is_stored_trimmed_cleared_and_dropped_by_a_task", func(t *testing.T) {
		s := boardengine.NewStore("")
		steps := []struct {
			name   string
			fields map[string]any
			want   string
		}{
			{"set on a note", map[string]any{"slug": "n", "kind": "note", "triage_skip": "  needs the operator  "}, "needs the operator"},
			{"kept by an upsert not naming it", map[string]any{"slug": "n", "title": "N"}, "needs the operator"},
			{"cleared by an empty reason", map[string]any{"slug": "n", "triage_skip": ""}, ""},
			{"set again", map[string]any{"slug": "n", "triage_skip": "needs much manual input"}, "needs much manual input"},
			{"dropped when the entry becomes a task", map[string]any{"slug": "n", "kind": "task"}, ""},
		}
		for _, step := range steps {
			task, err := s.UpsertTask(step.fields)
			if err != nil {
				t.Fatalf("%s: UpsertTask: %v", step.name, err)
			}
			if task.TriageSkip != step.want {
				t.Errorf("%s: triage_skip = %q; want %q", step.name, task.TriageSkip, step.want)
			}
		}
	})

	t.Run("upsert_status_field_allowed_and_persisted", func(t *testing.T) {
		s := boardengine.NewStore("")
		task, err := s.UpsertTask(map[string]any{
			"slug":   "task1",
			"status": "active",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if task.Status == nil || *task.Status != "active" {
			t.Errorf("expected status=active, got %v", task.Status)
		}
		// Verify the value is persisted in the store.
		retrieved, found := s.GetTask("task1")
		if !found {
			t.Fatalf("task not found after upsert")
		}
		if retrieved.Status == nil || *retrieved.Status != "active" {
			t.Errorf("expected stored status=active, got %v", retrieved.Status)
		}
	})

	t.Run("upsert_project_and_order_fields_allowed_and_persisted", func(t *testing.T) {
		s := boardengine.NewStore("")
		for _, fields := range []map[string]any{
			{"slug": "proj", "kind": "project", "order": []string{"member"}},
			{"slug": "member", "kind": "task", "project": "proj"},
		} {
			if _, err := s.UpsertTask(fields); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		}
		member, _ := s.GetTask("member")
		proj, _ := s.GetTask("proj")
		if member.Project != "proj" || !sliceEqualStrings(proj.Order, []string{"member"}) {
			t.Errorf("stored member project %q, proj order %v; want proj and [member]", member.Project, proj.Order)
		}
	})

	t.Run("upsert_beam_field_allowed_only_as_the_stored_value", func(t *testing.T) {
		dir := t.TempDir()
		stored := `{"version":1,"entries":[` +
			`{"id":0,"slug":"beamer","title":"B","kind":"project","labels":["bug"],"beam":true},` +
			`{"id":1,"slug":"grouper","title":"G","kind":"project","labels":["bug"]},` +
			`{"id":2,"slug":"work","title":"W","kind":"task","labels":["bug"]}]}`
		if err := os.WriteFile(filepath.Join(dir, "board.json"), []byte(stored), 0o644); err != nil {
			t.Fatalf("write board.json: %v", err)
		}
		s := boardengine.NewStore(dir)
		if err := s.Load(); err != nil {
			t.Fatalf("Load() error = %v; want nil", err)
		}

		refused := []struct {
			name    string
			fields  map[string]any
			wantHas []string
			// wantNot lists the substrings the refusal must not carry.
			wantNot []string
		}{
			{"true on a project", map[string]any{"slug": "grouper", "beam": true}, []string{`"grouper"`, "lym beam create grouper"}, nil},
			{"true on a task", map[string]any{"slug": "work", "beam": true}, []string{`"work"`, "lym board upsert", "lym beam create <that slug>"}, []string{"lym beam promote", "lym beam create work"}},
			{"true on a new project", map[string]any{"slug": "fresh", "kind": "project", "beam": true}, []string{`"fresh"`, "lym beam create fresh"}, nil},
			{"true on a new task", map[string]any{"slug": "fresh", "kind": "task", "beam": true}, []string{`"fresh"`, "lym board upsert", "lym beam create <that slug>"}, []string{"lym beam promote", "lym beam create fresh"}},
			{"false on a beam", map[string]any{"slug": "beamer", "beam": false}, []string{`"beamer"`, "stays set for the beam's life", "lym beam land beamer"}, nil},
			{"not a boolean", map[string]any{"slug": "work", "beam": "yes"}, []string{`"work"`, "true or false"}, nil},
		}
		for _, tt := range refused {
			_, err := s.UpsertTask(tt.fields)
			if err == nil {
				t.Errorf("%s: error = nil; want a refusal", tt.name)
				continue
			}
			for _, want := range tt.wantHas {
				if !stringContains(err.Error(), want) {
					t.Errorf("%s: error = %q; want it to contain %q", tt.name, err, want)
				}
			}
			for _, unwanted := range tt.wantNot {
				if stringContains(err.Error(), unwanted) {
					t.Errorf("%s: error = %q; want it not to contain %q", tt.name, err, unwanted)
				}
			}
		}

		for _, fields := range []map[string]any{
			{"slug": "beamer", "beam": true, "title": "Renamed title"},
			{"slug": "grouper", "beam": false, "title": "G2"},
			{"slug": "fresh", "kind": "project", "beam": false},
		} {
			if _, err := s.UpsertTask(fields); err != nil {
				t.Errorf("UpsertTask(%v) error = %v; want nil, since the beam value is the stored one", fields, err)
			}
		}
		if beamer, _ := s.GetTask("beamer"); !beamer.Beam || beamer.Title != "Renamed title" {
			t.Errorf("beamer after a write carrying its stored beam = %+v; want the flag kept and the title changed", beamer)
		}
	})

	t.Run("upsert_short_name_field_allowed_and_persisted", func(t *testing.T) {
		s := boardengine.NewStore("")
		task, err := s.UpsertTask(map[string]any{
			"slug":       "task1",
			"short_name": "t1",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if task.ShortName != "t1" {
			t.Errorf("expected short_name=t1, got %v", task.ShortName)
		}
		// Verify the value is persisted in the store.
		retrieved, found := s.GetTask("task1")
		if !found {
			t.Fatalf("task not found after upsert")
		}
		if retrieved.ShortName != "t1" {
			t.Errorf("expected stored short_name=t1, got %v", retrieved.ShortName)
		}
	})

	t.Run("upsert_run_settings_field_allowed_and_persisted", func(t *testing.T) {
		s := boardengine.NewStore("")
		task, err := s.UpsertTask(map[string]any{
			"slug":         "task1",
			"run_settings": map[string]any{"loom": map[string]any{"review_max_bounces": 2}},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		retrieved, found := s.GetTask("task1")
		if !found {
			t.Fatalf("task not found after upsert")
		}
		loom, _ := retrieved.RunSettings["loom"].(map[string]any)
		if loom["review_max_bounces"] != float64(2) || task.RunSettings["loom"] == nil {
			t.Errorf("expected stored run_settings loom.review_max_bounces=2, got %v", retrieved.RunSettings)
		}
	})

	t.Run("upsert_recipe_field_allowed_and_persisted", func(t *testing.T) {
		s := boardengine.NewStore("")
		task, err := s.UpsertTask(map[string]any{
			"slug":   "task1",
			"recipe": "batten",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if task.Recipe != "batten" {
			t.Errorf("expected recipe=batten, got %v", task.Recipe)
		}
		// Verify the value is persisted in the store.
		retrieved, found := s.GetTask("task1")
		if !found {
			t.Fatalf("task not found after upsert")
		}
		if retrieved.Recipe != "batten" {
			t.Errorf("expected stored recipe=batten, got %v", retrieved.Recipe)
		}
	})

	t.Run("upsert_batch_stray_phase_errors", func(t *testing.T) {
		s := boardengine.NewStore("")
		err := s.UpsertTasksBatch([]map[string]any{
			{"slug": "task1", "phase": "done"},
		})
		if err == nil {
			t.Fatalf("expected error for batch with stray phase key")
		}
		if !stringContains(err.Error(), `"phase"`) {
			t.Errorf("expected error naming 'phase', got %v", err)
		}
	})

	t.Run("merge_upsert_stray_phase_errors", func(t *testing.T) {
		s := boardengine.NewStore("")
		_, err := s.MergeTasks(
			nil,
			map[string]any{"slug": "task1", "phase": "done"},
			nil,
		)
		if err == nil {
			t.Fatalf("expected error for merge-upsert with stray phase key")
		}
		if !stringContains(err.Error(), `"phase"`) {
			t.Errorf("expected error naming 'phase', got %v", err)
		}
	})

	t.Run("group_still_errors_via_allowlist", func(t *testing.T) {
		s := boardengine.NewStore("")
		err := s.UpsertTasksBatch([]map[string]any{
			{"slug": "task1", "group": "G"},
		})
		if err == nil {
			t.Fatalf("expected error for group key via allowlist")
		}
		if !stringContains(err.Error(), `"group"`) {
			t.Errorf("expected error naming 'group', got %v", err)
		}
	})

	t.Run("beam_color_is_output_only_and_refused_as_an_unknown_field", func(t *testing.T) {
		s := boardengine.NewStore("")
		err := s.UpsertTasksBatch([]map[string]any{
			{"slug": "beamer", "beam_color": "#7d2d6b"},
		})
		if err == nil {
			t.Fatalf("expected error for the beam_color key")
		}
		if !stringContains(err.Error(), `"beam_color"`) {
			t.Errorf("expected error naming 'beam_color', got %v", err)
		}
	})

	t.Run("owner_machine_is_accepted_only_as_the_effective_owner", func(t *testing.T) {
		entryPoints := []struct {
			name  string
			write func(s *boardengine.Store, fields map[string]any) error
		}{
			{"upsert", func(s *boardengine.Store, fields map[string]any) error {
				_, err := s.UpsertTask(fields)
				return err
			}},
			{"batch_element", func(s *boardengine.Store, fields map[string]any) error {
				return s.UpsertTasksBatch([]map[string]any{fields})
			}},
			{"merge_upsert", func(s *boardengine.Store, fields map[string]any) error {
				_, err := s.MergeTasks(nil, fields, nil)
				return err
			}},
		}
		for _, entryPoint := range entryPoints {
			for _, tt := range []struct {
				name    string
				owner   string
				wantErr bool
			}{
				{"the_effective_owner_is_a_noop", "neve", false},
				{"another_value_is_refused", "box", true},
			} {
				t.Run(entryPoint.name+"_"+tt.name, func(t *testing.T) {
					dir := t.TempDir()
					board := `{"version":1,"prime_owner":"neve","entries":[{"id":0,"slug":"t1","title":"T","kind":"task","labels":["bug"]}]}`
					if err := os.WriteFile(filepath.Join(dir, "board.json"), []byte(board), 0o644); err != nil {
						t.Fatalf("write board.json: %v", err)
					}
					s := boardengine.NewStore(dir)
					if err := s.Load(); err != nil {
						t.Fatalf("Load() error = %v", err)
					}
					err := entryPoint.write(s, map[string]any{"slug": "t1", "title": "T2", "owner_machine": tt.owner})
					if tt.wantErr {
						if err == nil || !stringContains(err.Error(), "lym adopt") || !stringContains(err.Error(), `"neve"`) {
							t.Fatalf("write error = %v; want a refusal naming the owner and `lym adopt`", err)
						}
						return
					}
					if err != nil {
						t.Fatalf("write error = %v; want nil", err)
					}
					got, _ := s.GetTask("t1")
					if got.Title != "T2" || got.OwnerMachine != "" {
						t.Errorf("entry after the write = title %q, owner %q; want title %q and no recorded owner", got.Title, got.OwnerMachine, "T2")
					}
				})
			}
		}
	})
}

// TestValidateDependencyGraph verifies that UpsertTask rejects bad dependency graphs.
// It rejects a dangling dependency, a dependency on an isolated task, and a cycle;
// it accepts a chain without a cycle.
func TestValidateDependencyGraph(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// seed holds the upserts that must succeed before the checked one.
		seed   []map[string]any
		upsert map[string]any
		// wantErr is the exact error message; wantErrContains is a substring of it; both empty means the upsert succeeds.
		wantErr         string
		wantErrContains string
		wantTasks       int
	}{
		{
			name:    "a dangling dependency is rejected",
			upsert:  map[string]any{"slug": "task1", "depends_on": []string{"nonexistent"}},
			wantErr: `dangling dependency: "nonexistent" does not exist`,
		},
		{
			name:    "a dependency on an isolated task is rejected",
			seed:    []map[string]any{{"slug": "isolated", "isolated": true}},
			upsert:  map[string]any{"slug": "task1", "depends_on": []string{"isolated"}},
			wantErr: `cannot depend on isolated task "isolated"`,
		},
		{
			name: "a cycle is detected",
			seed: []map[string]any{
				{"slug": "a", "title": "A", "kind": "task"},
				{"slug": "b", "title": "B", "kind": "task", "depends_on": []string{"a"}},
			},
			upsert:          map[string]any{"slug": "a", "depends_on": []string{"b"}},
			wantErrContains: "cycle detected",
		},
		{
			name: "a chain without a cycle is accepted",
			seed: []map[string]any{
				{"slug": "c", "kind": "task"},
				{"slug": "b", "kind": "task", "depends_on": []string{"c"}},
			},
			upsert:    map[string]any{"slug": "a", "kind": "task", "depends_on": []string{"b"}},
			wantTasks: 3,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := boardengine.NewStore("")
			for _, fields := range tt.seed {
				if _, err := s.UpsertTask(fields); err != nil {
					t.Fatalf("seed %v: %v", fields, err)
				}
			}

			_, err := s.UpsertTask(tt.upsert)

			switch {
			case tt.wantErr != "":
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("error = %v; want %q", err, tt.wantErr)
				}
			case tt.wantErrContains != "":
				if err == nil || !strings.Contains(err.Error(), tt.wantErrContains) {
					t.Fatalf("error = %v; want one containing %q", err, tt.wantErrContains)
				}
			default:
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if got := len(s.Tasks()); got != tt.wantTasks {
					t.Errorf("expected %d tasks, got %d", tt.wantTasks, got)
				}
			}
		})
	}
}

func TestRemoveTaskMissing(t *testing.T) {
	tiergate.Require(t, 0)
	s := boardengine.NewStore("")

	// (j) RemoveTask returns error for missing slug
	err := s.RemoveTask("nonexistent")
	if err == nil {
		t.Fatalf("expected error for missing task")
	}
	if err.Error() != "task not found: nonexistent" {
		t.Errorf("unexpected error: %v", err)
	}
}

// TestSetStatus verifies that SetStatus clears the status when given nil,
// and that it returns an error for a missing slug.
func TestSetStatus(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("TestSetPhaseNil", func(t *testing.T) {
		s := boardengine.NewStore("")

		task, err := s.UpsertTask(map[string]any{
			"slug": "task1",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		status := "in progress"
		task.Status = &status
		// Manually update via upsert so the store has the initial status set.
		s.UpsertTask(map[string]any{
			"slug":   "task1",
			"status": status,
		})

		// nil status clears the stored status field.
		err = s.SetStatus("task1", nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		retrieved, _ := s.GetTask("task1")
		if retrieved.Status != nil {
			t.Errorf("expected nil status, got %v", retrieved.Status)
		}
	})

	t.Run("TestSetPhaseMissing", func(t *testing.T) {
		s := boardengine.NewStore("")

		// A missing target returns "task not found".
		err := s.SetStatus("nonexistent", nil)
		if err == nil {
			t.Fatalf("expected error for missing task, got nil")
		}
		if err.Error() != "task not found: nonexistent" {
			t.Errorf("unexpected error message: %v", err)
		}
	})
}

// TestMergeTasks verifies both the happy path (atomic remove+upsert+set_status) and the rollback
// path (validation error leaves store unchanged).
func TestMergeTasks(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("TestMergeTasksAtomic", func(t *testing.T) {
		s := boardengine.NewStore("")

		// Create initial tasks
		_, err := s.UpsertTask(map[string]any{
			"slug":  "a",
			"title": "A",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		_, err = s.UpsertTask(map[string]any{
			"slug":  "b",
			"title": "B",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		// (l) remove + upsert + set_status all execute atomically
		phase := "done"
		result, err := s.MergeTasks(
			[]string{"a"},
			map[string]any{
				"slug":  "c",
				"title": "C",
			},
			&boardengine.MergeStatusUpdate{Selector: "c", Status: &phase},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		// Verify removed
		_, found := s.GetTask("a")
		if found {
			t.Errorf("expected task a to be removed")
		}

		// Verify upserted
		if result.Slug != "c" {
			t.Errorf("expected upserted task to be c, got %s", result.Slug)
		}

		// Verify phase set
		retrieved, _ := s.GetTask("c")
		if retrieved.Status == nil || *retrieved.Status != "done" {
			t.Errorf("expected status done, got %v", retrieved.Status)
		}

		// Verify b still exists
		_, found = s.GetTask("b")
		if !found {
			t.Errorf("expected task b to still exist")
		}
	})

	t.Run("TestMergeTasksCarriesMembership", func(t *testing.T) {
		seed := func(t *testing.T) *boardengine.Store {
			t.Helper()
			s := boardengine.NewStore("")
			for _, fields := range []map[string]any{
				{"slug": "p", "kind": "project"},
				{"slug": "x", "kind": "task", "project": "p"},
				{"slug": "y", "kind": "task", "project": "p"},
				{"slug": "p", "order": []string{"x", "y"}},
			} {
				if _, err := s.UpsertTask(fields); err != nil {
					t.Fatal(err)
				}
			}
			return s
		}

		s := seed(t)
		merged, err := s.MergeTasks([]string{"x"}, map[string]any{"slug": "z", "kind": "task"}, nil)
		if err != nil || merged.Project != "p" {
			t.Fatalf("MergeTasks(x into z) = %+v, %v; want z to take the removed member's project p", merged, err)
		}
		if p, _ := s.GetTask("p"); !slices.Equal(p.Order, []string{"z", "y"}) {
			t.Errorf("order of p = %v; want [z y], the upserted slug in the removed slug's place", p.Order)
		}

		s = seed(t)
		if _, err := s.MergeTasks([]string{"x", "y"}, map[string]any{"slug": "z", "kind": "task"}, nil); err != nil {
			t.Fatalf("MergeTasks(x and y into z) error = %v; want nil", err)
		}
		if p, _ := s.GetTask("p"); !slices.Equal(p.Order, []string{"z"}) {
			t.Errorf("order of p = %v; want [z], the upserted slug once", p.Order)
		}

		s = seed(t)
		explicit, err := s.MergeTasks([]string{"x"}, map[string]any{"slug": "y", "body": "merged"}, nil)
		if err != nil || explicit.Project != "p" {
			t.Fatalf("MergeTasks(x into y) = %+v, %v; want y to keep p", explicit, err)
		}
		if p, _ := s.GetTask("p"); !slices.Equal(p.Order, []string{"y"}) {
			t.Errorf("order of p = %v; want [y], the upserted slug that the order already names kept once", p.Order)
		}

		s = seed(t)
		_, err = s.MergeTasks([]string{"p"}, map[string]any{"slug": "z", "kind": "task"}, nil)
		if err == nil || !stringContains(err.Error(), `"p"`) || !stringContains(err.Error(), "x, y") {
			t.Errorf("MergeTasks removing p = %v; want a refusal naming p and the members x, y to move first", err)
		}
		if _, found := s.GetTask("p"); !found || len(s.Tasks()) != 3 {
			t.Errorf("a refused merge changed the store: %+v", s.Tasks())
		}
	})

	t.Run("TestMergeTasksRefusesABeamPayload", func(t *testing.T) {
		s := boardengine.NewStore("")
		if _, err := s.UpsertTask(map[string]any{"slug": "gone", "title": "G"}); err != nil {
			t.Fatal(err)
		}
		_, err := s.MergeTasks([]string{"gone"}, map[string]any{"slug": "p", "kind": "project", "beam": true}, nil)
		if err == nil || !stringContains(err.Error(), "lym beam create p") {
			t.Errorf("MergeTasks with beam true = %v; want a refusal naming lym beam create p", err)
		}
		if _, found := s.GetTask("gone"); !found || len(s.Tasks()) != 1 {
			t.Errorf("a refused merge changed the store: %+v", s.Tasks())
		}
	})

	t.Run("TestMergeTasksNonStringSlugErrors", func(t *testing.T) {
		s := boardengine.NewStore("")

		// A JSON payload can carry any type as slug; a number must produce an
		// envelope-able error, not an interface-conversion panic.
		_, err := s.MergeTasks(nil, map[string]any{"slug": float64(123), "title": "num"}, nil)
		if err == nil {
			t.Fatalf("MergeTasks with numeric slug should error")
		}
		if got, want := err.Error(), "slug must be a non-empty string"; got != want {
			t.Errorf("MergeTasks numeric slug error = %q; want %q", got, want)
		}
	})

	t.Run("TestMergeTasksValidationRollback", func(t *testing.T) {
		s := boardengine.NewStore("")

		// Create tasks
		_, err := s.UpsertTask(map[string]any{
			"slug":     "a",
			"isolated": true,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		_, err = s.UpsertTask(map[string]any{
			"slug":  "b",
			"title": "B",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		// (m) validation error on upsert rolls back — nothing is mutated
		before := len(s.Tasks())
		_, err = s.MergeTasks(
			[]string{"b"},
			map[string]any{
				"slug":       "c",
				"depends_on": []string{"nonexistent"},
			},
			nil,
		)
		if err == nil {
			t.Fatalf("expected validation error")
		}

		// Verify nothing changed
		after := len(s.Tasks())
		if before != after {
			t.Errorf("expected store to be unchanged, but length changed from %d to %d", before, after)
		}

		// Verify b still exists
		_, found := s.GetTask("b")
		if !found {
			t.Errorf("expected task b to still exist after rollback")
		}
	})
}

// TestMergeTasksSetStatusRollback verifies that a merge whose set_status targets a non-existent
// slug returns an error and leaves the store unchanged.
// The remove and upsert steps are applied in memory,
// and the unsaved store discards them when the merge fails.
// Loading a fresh store from disk confirms that the task list is identical.
func TestMergeTasksSetStatusRollback(t *testing.T) {
	tiergate.Require(t, 0)
	taskPath := t.TempDir()

	// Create an initial store with one task.
	s := boardengine.NewStore(taskPath)
	if err := s.Load(); err != nil {
		t.Fatalf("load: %v", err)
	}
	if _, err := s.UpsertTask(map[string]any{"slug": "existing", "title": "Existing"}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if err := s.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}

	// Reload to simulate a fresh write cycle.
	s2 := boardengine.NewStore(taskPath)
	if err := s2.Load(); err != nil {
		t.Fatalf("load s2: %v", err)
	}

	// MergeTasks with a set_status that targets a non-existent slug. The remove +
	// upsert steps execute in-memory, but set_status errors so MergeTasks returns an
	// error. The caller must not call Save() on error.
	status := "active"
	_, err := s2.MergeTasks(
		nil,
		map[string]any{"slug": "new-task", "title": "New"},
		&boardengine.MergeStatusUpdate{Selector: "ghost", Status: &status},
	)
	if err == nil {
		t.Fatalf("expected error when set_status targets non-existent slug")
	}
	if !stringContains(err.Error(), "task not found") {
		t.Errorf("expected 'task not found' error, got %v", err)
	}

	// Load a fresh store from disk, as a caller does after not calling Save.
	// The on-disk task list must be identical to before the failed merge.
	s3 := boardengine.NewStore(taskPath)
	if err := s3.Load(); err != nil {
		t.Fatalf("load s3: %v", err)
	}
	tasks := s3.Tasks()
	if len(tasks) != 1 || tasks[0].Slug != "existing" {
		t.Errorf("expected on-disk store to be unchanged (1 task 'existing'), got %v", tasks)
	}
}

func TestListTasksBriefLayerAndProposal(t *testing.T) {
	tiergate.Require(t, 0)
	s := boardengine.NewStore("")

	// Create tasks
	_, err := s.UpsertTask(map[string]any{
		"slug": "task1",
		"body": "Some body content",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	_, err = s.UpsertTask(map[string]any{
		"slug": "task2",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// (n) ListTasksBrief returns Layer and HasProposal computed correctly
	brief := s.ListTasksBrief(nil)
	if len(brief) != 2 {
		t.Errorf("expected 2 brief tasks, got %d", len(brief))
	}

	task1 := brief[0]
	if !task1.HasProposal {
		t.Errorf("expected HasProposal=true for task1 (has body)")
	}

	task2 := brief[1]
	if task2.HasProposal {
		t.Errorf("expected HasProposal=false for task2 (no body)")
	}

	// Both should have a layer assigned (even if empty or a letter)
	if task1.Layer == "" || task2.Layer == "" {
		t.Logf("task1 layer: %s, task2 layer: %s", task1.Layer, task2.Layer)
	}

	// A project lists the Project layer, and an open task beside it keeps its own.
	withProject := boardengine.NewStore("")
	for _, fields := range []map[string]any{{"slug": "proj", "kind": "project"}, {"slug": "work", "kind": "task"}} {
		if _, err := withProject.UpsertTask(fields); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	layers := map[string]string{}
	for _, b := range withProject.ListTasksBrief(nil) {
		layers[b.Slug] = b.Layer
	}
	if want := map[string]string{"proj": "Project", "work": "Ready"}; !maps.Equal(layers, want) {
		t.Errorf("listed layers = %v; want %v", layers, want)
	}

	// An entry lists its dependencies not yet met as pending, a note's included, and leaves out a done one.
	waiting := boardengine.NewStore("")
	for _, fields := range []map[string]any{
		{"slug": "open", "kind": "task"},
		{"slug": "landed", "kind": "task", "status": "done"},
		{"slug": "after-both", "kind": "task", "depends_on": []string{"landed", "open"}},
		{"slug": "waits", "kind": "note", "depends_on": []string{"open", "landed"}},
	} {
		if _, err := waiting.UpsertTask(fields); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	pending := map[string][]string{}
	for _, b := range waiting.ListTasksBrief(nil) {
		if b.Pending != nil {
			pending[b.Slug] = b.Pending
		}
	}
	if want := map[string][]string{"after-both": {"open"}, "waits": {"open"}}; !maps.EqualFunc(pending, want, slices.Equal[[]string]) {
		t.Errorf("listed pending = %v; want %v", pending, want)
	}

	// With no parent seam, each listed entry's parent beam is computed from the store's own entries,
	// and the prime lists as RootSubject.
	beamDir := t.TempDir()
	beamBoard := `{"version":1,"entries":[` +
		`{"id":0,"slug":"beamer","title":"B","kind":"project","labels":["bug"],"beam":true},` +
		`{"id":1,"slug":"member","title":"M","kind":"task","labels":["bug"],"project":"beamer"},` +
		`{"id":2,"slug":"loose","title":"L","kind":"task","labels":["bug"]}]}`
	if err := os.WriteFile(filepath.Join(beamDir, "board.json"), []byte(beamBoard), 0o644); err != nil {
		t.Fatalf("write board.json: %v", err)
	}
	beamStore := boardengine.NewStore(beamDir)
	if err := beamStore.Load(); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	parentBeams := map[string]string{}
	for _, b := range beamStore.ListTasksBrief(nil) {
		parentBeams[b.Slug] = b.ParentBeam
	}
	if want := map[string]string{"beamer": boardengine.RootSubject, "member": "beamer", "loose": boardengine.RootSubject}; !maps.Equal(parentBeams, want) {
		t.Errorf("listed parent beams = %v; want %v", parentBeams, want)
	}

	// The owner a task lists is its beam's, else the prime's, whatever owner the task carries.
	// A note lists no owner.
	// A parent resolver that fails empties the owner of an entry that reads its parent's, and the list still succeeds.
	dir := t.TempDir()
	owned := `{"version":1,"prime_owner":"neve","entries":[` +
		`{"id":0,"slug":"owned","title":"O","kind":"task","labels":["bug"],"owner_machine":"stray","project":"beamer"},` +
		`{"id":1,"slug":"plain","title":"P","kind":"task","labels":["bug"]},` +
		`{"id":2,"slug":"idea","title":"I","kind":"note","labels":["bug"]},` +
		`{"id":3,"slug":"beamer","title":"B","kind":"project","labels":["bug"],"beam":true,"owner_machine":"box"}]}`
	parentOfBeam := func(slug string) (string, error) {
		if slug == "owned" {
			return "beamer", nil
		}
		return "", nil
	}
	if err := os.WriteFile(filepath.Join(dir, "board.json"), []byte(owned), 0o644); err != nil {
		t.Fatalf("write board.json: %v", err)
	}
	ownersOf := func(brief []boardengine.BriefTask) map[string]string {
		owners := map[string]string{}
		for _, b := range brief {
			owners[b.Slug] = b.OwnerMachine
		}
		return owners
	}
	withPrime := boardengine.New(boardengine.Config{Path: dir, ParentOf: parentOfBeam})
	listedWithPrime, err := withPrime.ListTasksBrief(nil)
	if err != nil {
		t.Fatalf("ListTasksBrief() error = %v; want nil", err)
	}
	if got, want := ownersOf(listedWithPrime), map[string]string{"owned": "box", "plain": "neve", "idea": "", "beamer": "box"}; !maps.Equal(got, want) {
		t.Errorf("listed owners = %v; want %v", got, want)
	}
	failing := boardengine.New(boardengine.Config{Path: dir, ParentOf: func(string) (string, error) { return "", errors.New("origin record unreadable") }})
	listed, err := failing.ListTasksBrief(nil)
	if err != nil {
		t.Fatalf("ListTasksBrief() with a failing parent resolver error = %v; want nil", err)
	}
	if got, want := ownersOf(listed), map[string]string{"owned": "", "plain": "", "idea": "", "beamer": "box"}; !maps.Equal(got, want) {
		t.Errorf("listed owners with a failing parent resolver = %v; want %v", got, want)
	}
}

// TestListAndFindReadmeOrder verifies ListTasksBrief and Find return entries in README order:
// open tasks first, then open notes, done last, and that each listed entry carries its priority.
func TestListAndFindReadmeOrder(t *testing.T) {
	tiergate.Require(t, 0)
	s := boardengine.NewStore("")
	for _, f := range []map[string]any{
		{"slug": "x-first", "kind": "task"},
		{"slug": "x-note", "kind": "note"},
		{"slug": "x-task", "kind": "task"},
		{"slug": "x-note2", "kind": "note", "priority": "high"},
		{"slug": "x-done", "kind": "task"},
	} {
		if _, err := s.UpsertTask(f); err != nil {
			t.Fatalf("UpsertTask %v: %v", f, err)
		}
	}
	if err := s.SetStatus("x-done", stringPtr("done")); err != nil {
		t.Fatalf("SetStatus: %v", err)
	}

	want := "x-first,x-task,x-note,x-note2:high,x-done"
	slugs := func(bs []boardengine.BriefTask) string {
		var out []string
		for _, b := range bs {
			if b.Priority != "" {
				out = append(out, b.Slug+":"+b.Priority)
				continue
			}
			out = append(out, b.Slug)
		}
		return strings.Join(out, ",")
	}
	if got := slugs(s.ListTasksBrief(nil)); got != want {
		t.Errorf("ListTasksBrief order = %s, want %s", got, want)
	}
	if got := slugs(s.Find("x-", nil)); got != want {
		t.Errorf("Find order = %s, want %s", got, want)
	}
}

// TestListAndFindLabelFilter verifies the label filter keeps only entries carrying every named label, in README order.
func TestListAndFindLabelFilter(t *testing.T) {
	tiergate.Require(t, 0)
	s := boardengine.NewStore("")
	for _, f := range []map[string]any{
		{"slug": "x-a", "kind": "note", "labels": []string{"a"}},
		{"slug": "x-ab", "kind": "task", "labels": []string{"a", "b"}},
		{"slug": "x-b", "kind": "note", "labels": []string{"b"}},
	} {
		if _, err := s.UpsertTask(f); err != nil {
			t.Fatalf("UpsertTask %v: %v", f, err)
		}
	}
	slugs := func(bs []boardengine.BriefTask) string {
		var out []string
		for _, b := range bs {
			out = append(out, b.Slug)
		}
		return strings.Join(out, ",")
	}

	if got := slugs(s.ListTasksBrief([]string{"a"})); got != "x-ab,x-a" {
		t.Errorf("list --label a = %s, want x-ab,x-a", got)
	}
	if got := slugs(s.ListTasksBrief([]string{"a", "b"})); got != "x-ab" {
		t.Errorf("list --label a --label b = %s, want x-ab", got)
	}
	if got := slugs(s.Find("x-", []string{"b"})); got != "x-ab,x-b" {
		t.Errorf("find --label b = %s, want x-ab,x-b", got)
	}
	if got := slugs(s.Find("x-", []string{"a", "b"})); got != "x-ab" {
		t.Errorf("find --label a --label b = %s, want x-ab", got)
	}
}

// TestSetDeps verifies both the valid update path and the cycle-detection rollback for SetDeps.
//
// Folds: TestSetDepsValid, TestSetDepsCycleRollback
func TestSetDeps(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("TestSetDepsValid", func(t *testing.T) {
		s := boardengine.NewStore("")

		_, err := s.UpsertTask(map[string]any{
			"slug": "a",
			"kind": "task",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		_, err = s.UpsertTask(map[string]any{
			"slug": "b",
			"kind": "task",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		// SetDeps accepts a dependency on an existing task.
		err = s.SetDeps("b", []string{"a"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		retrieved, _ := s.GetTask("b")
		if len(retrieved.DependsOn) != 1 || retrieved.DependsOn[0] != "a" {
			t.Errorf("expected DependsOn [a], got %v", retrieved.DependsOn)
		}
	})

	t.Run("TestSetDepsCycleRollback", func(t *testing.T) {
		s := boardengine.NewStore("")

		// Create A and B, with B depending on A
		_, err := s.UpsertTask(map[string]any{
			"slug": "a",
			"kind": "task",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		_, err = s.UpsertTask(map[string]any{
			"slug":       "b",
			"kind":       "task",
			"depends_on": []string{"a"},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		// SetDeps rejects a dependency cycle and leaves the store unchanged.
		originalB, _ := s.GetTask("b")
		err = s.SetDeps("a", []string{"b"})
		if err == nil {
			t.Fatalf("expected error for cycle detection")
		}

		retrievedA, _ := s.GetTask("a")
		if len(retrievedA.DependsOn) != 0 {
			t.Errorf("expected a to have no deps, got %v", retrievedA.DependsOn)
		}

		retrievedB, _ := s.GetTask("b")
		if !sliceEqualStrings(retrievedB.DependsOn, originalB.DependsOn) {
			t.Errorf("expected b deps to be unchanged, got %v", retrievedB.DependsOn)
		}
	})
}

// TestUpsertTasksBatch verifies that a valid batch upserts all tasks.
// It also verifies that an invalid batch returns an error without mutating the store.
//
// Folds: TestUpsertTasksBatchValid, TestUpsertTasksBatchInvalid
func TestUpsertTasksBatch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("TestUpsertTasksBatchValid", func(t *testing.T) {
		s := boardengine.NewStore("")

		// A valid batch of two tasks upserts both.
		err := s.UpsertTasksBatch([]map[string]any{
			{
				"slug":  "task1",
				"title": "Task 1",
			},
			{
				"slug":  "task2",
				"title": "Task 2",
			},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		tasks := s.Tasks()
		if len(tasks) != 2 {
			t.Errorf("expected 2 tasks, got %d", len(tasks))
		}

		if tasks[0].Slug != "task1" || tasks[1].Slug != "task2" {
			t.Errorf("expected slugs task1 and task2, got %s and %s", tasks[0].Slug, tasks[1].Slug)
		}
	})

	t.Run("TestUpsertTasksBatchRefusesABeamPayload", func(t *testing.T) {
		s := boardengine.NewStore("")
		err := s.UpsertTasksBatch([]map[string]any{
			{"slug": "t", "title": "T"},
			{"slug": "p", "kind": "project", "beam": true},
		})
		if err == nil || !stringContains(err.Error(), "lym beam create p") {
			t.Errorf("UpsertTasksBatch with beam true = %v; want a refusal naming lym beam create p", err)
		}
		if len(s.Tasks()) != 0 {
			t.Errorf("a refused batch changed the store: %+v", s.Tasks())
		}
	})

	t.Run("TestUpsertTasksBatchForwardReference", func(t *testing.T) {
		s := boardengine.NewStore("")

		// A batch is validated against its full projected snapshot,
		// so an element may depend on one introduced later in the same batch.
		err := s.UpsertTasksBatch([]map[string]any{
			{"slug": "task-a", "title": "A", "kind": "task", "depends_on": []string{"task-b"}},
			{"slug": "task-b", "title": "B", "kind": "task"},
		})
		if err != nil {
			t.Fatalf("forward-referencing batch should succeed: %v", err)
		}

		taskA, found := s.GetTask("task-a")
		if !found || len(taskA.DependsOn) != 1 || taskA.DependsOn[0] != "task-b" {
			t.Errorf("task-a after batch = %+v; want depends_on [task-b]", taskA)
		}
		if _, found := s.GetTask("task-b"); !found {
			t.Errorf("task-b missing after batch")
		}
	})

	t.Run("TestUpsertTasksBatchFailureLeavesStoreUntouched", func(t *testing.T) {
		s := boardengine.NewStore("")
		if _, err := s.UpsertTask(map[string]any{"slug": "existing", "title": "Old title"}); err != nil {
			t.Fatalf("seed upsert: %v", err)
		}

		// The first element patches an existing task; the second fails validation.
		// The projection must not write through to the live store,
		// so the patched title must be rolled back too, not only the task count.
		err := s.UpsertTasksBatch([]map[string]any{
			{"slug": "existing", "title": "Patched title"},
			{"slug": "broken", "depends_on": []string{"nonexistent"}},
		})
		if err == nil {
			t.Fatalf("expected error for invalid batch")
		}

		existing, _ := s.GetTask("existing")
		if existing.Title != "Old title" {
			t.Errorf("existing.Title after failed batch = %q; want %q (in-memory rollback)", existing.Title, "Old title")
		}
	})

	t.Run("TestUpsertTasksBatchInvalid", func(t *testing.T) {
		s := boardengine.NewStore("")

		_, err := s.UpsertTask(map[string]any{
			"slug": "existing",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		// A batch with one invalid task returns an error and mutates neither task.
		beforeCount := len(s.Tasks())
		err = s.UpsertTasksBatch([]map[string]any{
			{
				"slug":       "task1",
				"depends_on": []string{"nonexistent"},
			},
			{
				"slug":  "task2",
				"title": "Task 2",
			},
		})
		if err == nil {
			t.Fatalf("expected error for invalid batch")
		}

		afterCount := len(s.Tasks())
		if beforeCount != afterCount {
			t.Errorf("expected store unchanged, but count changed from %d to %d", beforeCount, afterCount)
		}
	})
}

// keptValue decodes the saved board.json raw.
// It returns the compact value of key on the entry slug, or on the top level when slug is empty.
// It also reports whether key is present.
func keptValue(t *testing.T, raw []byte, slug, key string) (string, bool) {
	t.Helper()
	members := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &members); err != nil {
		t.Fatalf("decode board.json: %v", err)
	}
	if slug != "" {
		var entries []map[string]json.RawMessage
		if err := json.Unmarshal(members["entries"], &entries); err != nil {
			t.Fatalf("decode entries: %v", err)
		}
		members = nil
		for _, entry := range entries {
			var entrySlug string
			if err := json.Unmarshal(entry["slug"], &entrySlug); err != nil {
				t.Fatalf("decode slug: %v", err)
			}
			if entrySlug == slug {
				members = entry
				break
			}
		}
	}
	value, present := members[key]
	if !present {
		return "", false
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, value); err != nil {
		t.Fatalf("compact %s: %v", key, err)
	}
	return compact.String(), true
}

// keptBoardBody is a board.json body whose unknown keys the kept-key checks read.
// Task a carries a big integer, a nested value, and strings with an escaped quote and closing brackets.
// It also has a key spelled with an escape, listed unsorted.
// The body holds a task b, a note n, a done task fin, and a top-level key.
const keptBoardBody = `{"version":1,"entries":[` +
	`{"id":0,"slug":"a","title":"A","kind":"task","labels":["bug"],"zz_scalar":9007199254740993,"zz_nested":{"a":[1,{"b":"c"}]},` +
	`"zz_quote":"q\"}],x","zz_nested_quote":{"s":["q\"}],x",{"t":"\\}],"}]},"zz\u005fesc":1},` +
	`{"id":1,"slug":"b","title":"B","kind":"task","labels":["bug"],"zz_b":true},` +
	`{"id":2,"slug":"n","title":"N","kind":"note","labels":["bug"],"zz_n":"x"},` +
	`{"id":3,"slug":"fin","title":"Fin","kind":"task","labels":["bug"],"status":"done"}],` +
	`"zz_top":{"k":[1,2]}}`

// keptA lists the kept keys of task a and the top level in keptBoardBody, as slug, key and compact value.
var keptA = [][3]string{
	{"a", "zz_scalar", "9007199254740993"},
	{"a", "zz_nested", `{"a":[1,{"b":"c"}]}`},
	{"a", "zz_quote", `"q\"}],x"`},
	{"a", "zz_nested_quote", `{"s":["q\"}],x",{"t":"\\}],"}]}`},
	{"a", "zz_esc", "1"},
	{"", "zz_top", `{"k":[1,2]}`},
}

// TestLoad asserts Store.Load's handling of board.json.
// A missing file yields an empty store, and nil depends_on and labels normalize to empty slices.
// The version-1 shape loads, and a Save round-trips it.
// An unknown version or a corrupt file is an error.
// It also pins the kept keys:
// an entry key or top-level key this binary does not know survives every write path with its exact digits,
// and it sits after the known fields in key order.
func TestLoad(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// body is the board.json content; empty means no file.
		body string
		// wantErr is a substring the Load error must contain; empty means Load succeeds.
		wantErr string
		// check inspects the loaded entries; nil skips it.
		check func(t *testing.T, tasks []boardengine.Task)
		// act mutates the loaded store after check and before the save.
		act func(t *testing.T, store *boardengine.Store)
		// save writes the store back, as do act and wantKeys; saveContains, saveAbsent and saveExact check the saved file.
		save                     bool
		saveContains, saveAbsent []string
		saveExact                string
		// saveOrder lists whitespace-free substrings that must appear in this order in the saved file.
		saveOrder []string
		// wantKeys lists slug, key and compact value read back from the saved file; an empty value means the key must be absent.
		wantKeys [][3]string
	}{
		{
			name: "a missing file yields an empty store",
			check: func(t *testing.T, tasks []boardengine.Task) {
				if len(tasks) != 0 {
					t.Errorf("expected empty task list for missing file, got %d tasks", len(tasks))
				}
			},
		},
		{
			name: "a board carrying machines and holds round-trips them through Save",
			body: `{"version":1,"entries":[],"machines":{"m1":{"name":"osl46","former":["neve"]}},` +
				`"holds":[{"kind":"adopt-fix","machine":"osl46","at":"2026-01-02T03:04:05Z",` +
				`"subjects":[{"subject":"beam","prior_owner":"neve","tries":2}],"fix_task":"adopt-fix-beam"}]}`,
			save: true,
			saveContains: []string{
				`"machines":{"m1":{"name":"osl46","former":["neve"]}}`,
				`"holds":[{"kind":"adopt-fix","machine":"osl46","at":"2026-01-02T03:04:05Z",` +
					`"subjects":[{"subject":"beam","prior_owner":"neve","tries":2}],"fix_task":"adopt-fix-beam"}]`,
			},
		},
		{
			name: "an unknown key inside a machine entry and a hold survives the rewrite",
			body: `{"version":1,"entries":[],"machines":{"m1":{"name":"osl46","zz_entry":9007199254740993}},` +
				`"holds":[{"kind":"adopt","machine":"osl46","at":"2026-01-02T03:04:05Z","subjects":[],"zz_hold":{"k":[1]}}]}`,
			save:         true,
			saveContains: []string{`"zz_entry":9007199254740993`, `"zz_hold":{"k":[1]}`},
		},
		{
			name:       "a board without machines and holds reads and writes them empty",
			body:       `{"version":1,"entries":[]}`,
			save:       true,
			saveAbsent: []string{`"machines"`, `"holds"`},
		},
		{
			name: "a nil depends_on becomes an empty slice",
			body: `{"version":1,"entries":[{"id":0,"slug":"task1","title":"Task 1","kind":"task"}]}`,
			check: func(t *testing.T, tasks []boardengine.Task) {
				if len(tasks) != 1 || tasks[0].DependsOn == nil || len(tasks[0].DependsOn) != 0 {
					t.Errorf("want one entry with an empty non-nil DependsOn, got %+v", tasks)
				}
			},
		},
		{
			name: "a kind with no labels key becomes an empty labels list",
			body: `{"version":1,"entries":[{"id":0,"slug":"a","title":"A","kind":"note"}]}`,
			check: func(t *testing.T, tasks []boardengine.Task) {
				if len(tasks) != 1 || tasks[0].Labels == nil || len(tasks[0].Labels) != 0 {
					t.Errorf("want one entry with an empty non-nil labels list, got %+v", tasks)
				}
			},
		},
		{
			name: "a version-1 entry loads as stored",
			body: `{"version":1,"entries":[{"id":4,"slug":"a","title":"A","kind":"task","labels":["bug"],"depends_on":[]}]}`,
			check: func(t *testing.T, tasks []boardengine.Task) {
				if len(tasks) != 1 || tasks[0].Slug != "a" || tasks[0].Kind != boardengine.KindTask || len(tasks[0].Labels) != 1 || tasks[0].Labels[0] != "bug" {
					t.Errorf("loaded %+v; want entry a as a task labelled bug", tasks)
				}
			},
		},
		{
			name: "set-status keeps kept keys after the known fields in key order",
			body: keptBoardBody,
			act: func(t *testing.T, store *boardengine.Store) {
				status := "active"
				if err := store.SetStatus("a", &status); err != nil {
					t.Fatalf("SetStatus: %v", err)
				}
			},
			saveOrder: []string{`"status":`, `"zz_nested"`, `"zz_scalar"`},
			wantKeys:  keptA,
			saveExact: `{
  "version": 1,
  "entries": [
    {
      "id": 0,
      "handle": "T1",
      "slug": "a",
      "title": "A",
      "kind": "task",
      "labels": [
        "bug"
      ],
      "issues": [],
      "depends_on": [],
      "isolated": false,
      "brief": "",
      "body": "",
      "status": "active",
      "zz_esc": 1,
      "zz_nested": {
        "a": [
          1,
          {
            "b": "c"
          }
        ]
      },
      "zz_nested_quote": {
        "s": [
          "q\"}],x",
          {
            "t": "\\}],"
          }
        ]
      },
      "zz_quote": "q\"}],x",
      "zz_scalar": 9007199254740993
    },
    {
      "id": 1,
      "handle": "T2",
      "slug": "b",
      "title": "B",
      "kind": "task",
      "labels": [
        "bug"
      ],
      "issues": [],
      "depends_on": [],
      "isolated": false,
      "brief": "",
      "body": "",
      "zz_b": true
    },
    {
      "id": 2,
      "slug": "n",
      "title": "N",
      "kind": "note",
      "labels": [
        "bug"
      ],
      "issues": [],
      "depends_on": [],
      "isolated": false,
      "brief": "",
      "body": "",
      "zz_n": "x"
    },
    {
      "id": 3,
      "handle": "T3",
      "slug": "fin",
      "title": "Fin",
      "kind": "task",
      "labels": [
        "bug"
      ],
      "issues": [],
      "depends_on": [],
      "isolated": false,
      "brief": "",
      "body": "",
      "status": "done"
    }
  ],
  "zz_top": {
    "k": [
      1,
      2
    ]
  }
}`,
		},
		{
			name: "an upsert keeps kept keys",
			body: keptBoardBody,
			act: func(t *testing.T, store *boardengine.Store) {
				if _, err := store.UpsertTask(map[string]any{"slug": "a", "title": "A2"}); err != nil {
					t.Fatalf("UpsertTask: %v", err)
				}
			},
			wantKeys: keptA,
		},
		{
			name: "a batch upsert keeps kept keys",
			body: keptBoardBody,
			act: func(t *testing.T, store *boardengine.Store) {
				if err := store.UpsertTasksBatch([]map[string]any{{"slug": "a", "title": "A2"}, {"slug": "b", "title": "B2"}}); err != nil {
					t.Fatalf("UpsertTasksBatch: %v", err)
				}
			},
			wantKeys: append([][3]string{{"b", "zz_b", "true"}}, keptA...),
		},
		{
			name: "promote keeps kept keys",
			body: keptBoardBody,
			act: func(t *testing.T, store *boardengine.Store) {
				if _, _, err := store.Promote("n"); err != nil {
					t.Fatalf("Promote: %v", err)
				}
			},
			wantKeys: append([][3]string{{"n", "zz_n", `"x"`}}, keptA...),
		},
		{
			name: "prune keeps kept keys",
			body: keptBoardBody,
			act: func(t *testing.T, store *boardengine.Store) {
				store.Prune()
			},
			wantKeys: keptA,
		},
		{
			name: "set-deps keeps kept keys",
			body: keptBoardBody,
			act: func(t *testing.T, store *boardengine.Store) {
				if err := store.SetDeps("a", []string{"b"}); err != nil {
					t.Fatalf("SetDeps: %v", err)
				}
			},
			wantKeys: keptA,
		},
		{
			name: "a merge keeps the upserted entry's keys and drops the removed entry's",
			body: keptBoardBody,
			act: func(t *testing.T, store *boardengine.Store) {
				if _, err := store.MergeTasks([]string{"b"}, map[string]any{"slug": "a", "title": "A2"}, nil); err != nil {
					t.Fatalf("MergeTasks: %v", err)
				}
			},
			wantKeys: append([][3]string{{"a", "zz_b", ""}, {"", "zz_b", ""}}, keptA...),
		},
		{
			name: "a remove drops the removed entry's keys",
			body: keptBoardBody,
			act: func(t *testing.T, store *boardengine.Store) {
				if err := store.RemoveTask("b"); err != nil {
					t.Fatalf("RemoveTask: %v", err)
				}
			},
			wantKeys: append([][3]string{{"a", "zz_b", ""}, {"", "zz_b", ""}}, keptA...),
		},
		{
			name: "a top-level key survives the first entry added to an empty store",
			body: `{"version":1,"entries":[],"zz_top":"x"}`,
			act: func(t *testing.T, store *boardengine.Store) {
				if _, err := store.UpsertTask(map[string]any{"slug": "first"}); err != nil {
					t.Fatalf("UpsertTask: %v", err)
				}
			},
			wantKeys: [][3]string{{"", "zz_top", `"x"`}},
		},
		{
			name: "a case-variant of a known key fills the field and is not also kept",
			body: `{"version":1,"entries":[{"id":0,"slug":"a","Title":"A","kind":"note"}]}`,
			check: func(t *testing.T, tasks []boardengine.Task) {
				if len(tasks) != 1 || tasks[0].Title != "A" {
					t.Errorf("loaded %+v; want title A", tasks)
				}
			},
			save:         true,
			saveContains: []string{`"title":"A"`},
			saveAbsent:   []string{`"Title"`},
		},
		{
			name: "a legacy pull_request becomes beam.pull_request and the key is dropped",
			body: `{"version":1,"entries":[{"id":0,"slug":"a","title":"A","kind":"task","pull_request":"merge"}]}`,
			check: func(t *testing.T, tasks []boardengine.Task) {
				if tasks[0].Unknown != nil {
					t.Errorf("Unknown = %v; want nil once both legacy keys are folded", tasks[0].Unknown)
				}
			},
			wantKeys: [][3]string{
				{"a", "run_settings", `{"beam":{"pull_request":"merge"}}`},
				{"a", "pull_request", ""},
				{"a", "notify_on_land", ""},
			},
		},
		{
			name: "a legacy notify_on_land of true becomes beam.land_notice on",
			body: `{"version":1,"entries":[{"id":0,"slug":"a","title":"A","kind":"task","notify_on_land":true}]}`,
			wantKeys: [][3]string{
				{"a", "run_settings", `{"beam":{"land_notice":"on"}}`},
				{"a", "pull_request", ""},
				{"a", "notify_on_land", ""},
			},
		},
		{
			name: "a legacy notify_on_land of false is dropped and folds nothing",
			body: `{"version":1,"entries":[{"id":0,"slug":"a","title":"A","kind":"task","notify_on_land":false}]}`,
			wantKeys: [][3]string{
				{"a", "run_settings", ""},
				{"a", "notify_on_land", ""},
			},
		},
		{
			name: "a beam value the run settings already set wins over a legacy key",
			body: `{"version":1,"entries":[{"id":0,"slug":"a","title":"A","kind":"task","pull_request":"on","notify_on_land":true,` +
				`"run_settings":{"beam":{"pull_request":"off"},"loom":{"x":1}}}]}`,
			wantKeys: [][3]string{
				{"a", "run_settings", `{"beam":{"land_notice":"on","pull_request":"off"},"loom":{"x":1}}`},
				{"a", "pull_request", ""},
				{"a", "notify_on_land", ""},
			},
		},
		{
			name: "a beam run setting that is not a mapping is left as it is and the legacy key is dropped",
			body: `{"version":1,"entries":[{"id":0,"slug":"a","title":"A","kind":"task","pull_request":"on","run_settings":{"beam":"x"}}]}`,
			wantKeys: [][3]string{
				{"a", "run_settings", `{"beam":"x"}`},
				{"a", "pull_request", ""},
			},
		},
		{
			name: "a legacy pull_request of off is dropped and folds nothing beside a carried notify_on_land",
			body: `{"version":1,"entries":[{"id":0,"slug":"a","title":"A","kind":"task","pull_request":"off","notify_on_land":true}]}`,
			wantKeys: [][3]string{
				{"a", "run_settings", `{"beam":{"land_notice":"on"}}`},
				{"a", "pull_request", ""},
			},
		},
		{
			name: "a project's legacy keys stay with its other kept keys, folding nothing",
			body: `{"version":1,"entries":[{"id":0,"slug":"p","title":"P","kind":"project","pull_request":"on","notify_on_land":true,"zz_keep":1}]}`,
			wantKeys: [][3]string{
				{"p", "run_settings", ""},
				{"p", "pull_request", `"on"`},
				{"p", "notify_on_land", "true"},
				{"p", "zz_keep", "1"},
			},
		},
		{
			name:    "an unknown version is refused naming it",
			body:    `{"version":2,"entries":[]}`,
			wantErr: "version 2",
		},
		{
			name:    "a corrupt file is an error, not an empty store",
			body:    `{this is not valid json`,
			wantErr: "load store",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			boardDir := t.TempDir()
			if tt.body != "" {
				if err := os.WriteFile(filepath.Join(boardDir, "board.json"), []byte(tt.body), 0o644); err != nil {
					t.Fatalf("write board.json: %v", err)
				}
			}

			store := boardengine.NewStore(boardDir)
			err := store.Load()
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Load error = %v; want one containing %q", err, tt.wantErr)
				}
				if _, parseErr := boardengine.ParseBoardTasks([]byte(tt.body)); parseErr == nil {
					t.Errorf("ParseBoardTasks error = nil; want an error for %q", tt.body)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if tt.body != "" {
				parsed, parseErr := boardengine.ParseBoardTasks([]byte(tt.body))
				if parseErr != nil {
					t.Fatalf("ParseBoardTasks: %v", parseErr)
				}
				loaded := store.Tasks()
				if len(parsed) != len(loaded) {
					t.Fatalf("ParseBoardTasks returned %d entries; Load returned %d", len(parsed), len(loaded))
				}
				for i := range parsed {
					if parsed[i].Slug != loaded[i].Slug || !slices.Equal(parsed[i].Labels, loaded[i].Labels) {
						t.Errorf("ParseBoardTasks entry %d = (%q, %v); Load gave (%q, %v)", i, parsed[i].Slug, parsed[i].Labels, loaded[i].Slug, loaded[i].Labels)
					}
				}
			}
			if tt.check != nil {
				tt.check(t, store.Tasks())
			}
			if tt.act != nil {
				tt.act(t, store)
			}

			if !tt.save && tt.act == nil && tt.wantKeys == nil {
				return
			}
			if err := store.Save(); err != nil {
				t.Fatalf("Save: %v", err)
			}
			raw, err := os.ReadFile(filepath.Join(boardDir, "board.json"))
			if err != nil {
				t.Fatalf("read board.json: %v", err)
			}
			compact := strings.Join(strings.Fields(string(raw)), "")
			for _, want := range tt.saveContains {
				if !strings.Contains(compact, want) {
					t.Errorf("Save output lacks %s: %s", want, raw)
				}
			}
			for _, absent := range tt.saveAbsent {
				if strings.Contains(compact, absent) {
					t.Errorf("Save output must not contain %s: %s", absent, raw)
				}
			}
			if tt.saveExact != "" && string(raw) != tt.saveExact {
				t.Errorf("Save output = %q; want %q", raw, tt.saveExact)
			}
			position := 0
			for _, want := range tt.saveOrder {
				index := strings.Index(compact[position:], want)
				if index < 0 {
					t.Errorf("Save output lacks %s after offset %d: %s", want, position, compact)
					break
				}
				position += index + len(want)
			}
			for _, key := range tt.wantKeys {
				slug, name, want := key[0], key[1], key[2]
				got, present := keptValue(t, raw, slug, name)
				if want == "" {
					if present {
						t.Errorf("entry %q key %s = %s; want it absent", slug, name, got)
					}
					continue
				}
				if !present || got != want {
					t.Errorf("entry %q key %s = %q (present %v); want %q", slug, name, got, present, want)
				}
			}
		})
	}
}

func sliceEqualStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func stringContains(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

func TestPromote(t *testing.T) {
	tiergate.Require(t, 0)
	seed := func(t *testing.T) *boardengine.Store {
		t.Helper()
		s := boardengine.NewStore("")
		for _, f := range []map[string]any{
			{"slug": "a", "kind": "note"},
			{"slug": "c", "kind": "task"},
		} {
			if _, err := s.UpsertTask(f); err != nil {
				t.Fatal(err)
			}
		}
		return s
	}

	t.Run("a note becomes a task", func(t *testing.T) {
		s := seed(t)
		got, changed, err := s.Promote("a")
		if err != nil || !changed || got.Kind != boardengine.KindTask {
			t.Fatalf("got kind %q changed %v, err %v", got.Kind, changed, err)
		}
		stored, _ := s.GetTask("a")
		if stored.Kind != boardengine.KindTask {
			t.Errorf("store not updated: kind %q", stored.Kind)
		}
	})

	t.Run("an id selects the entry", func(t *testing.T) {
		s := seed(t)
		note, _ := s.GetTask("a")
		got, changed, err := s.Promote(note.ID)
		if err != nil || !changed || got.Slug != "a" {
			t.Fatalf("got %+v changed %v, err %v", got, changed, err)
		}
	})

	t.Run("a task is returned unchanged", func(t *testing.T) {
		s := seed(t)
		got, changed, err := s.Promote("c")
		if err != nil || changed || got.Slug != "c" || got.Kind != boardengine.KindTask {
			t.Fatalf("got %+v changed %v, err %v; want c unchanged", got, changed, err)
		}
	})

	t.Run("a note keeps its account, and a given account replaces it", func(t *testing.T) {
		tests := []struct {
			name, given, want string
		}{
			{"NoneGiven", "", "2"},
			{"Given", "auto", "auto"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				s := seed(t)
				if _, err := s.UpsertTask(map[string]any{"slug": "a", "account": "2"}); err != nil {
					t.Fatal(err)
				}
				got, changed, err := s.PromoteWithAccount("a", tt.given)
				if err != nil || !changed || got.Account != tt.want {
					t.Errorf("PromoteWithAccount(a, %q) = account %q, changed %v, err %v; want account %q", tt.given, got.Account, changed, err, tt.want)
				}
			})
		}
	})

	t.Run("a task refuses an account other than its own", func(t *testing.T) {
		s := seed(t)
		_, changed, err := s.PromoteWithAccount("c", "2")
		if err == nil || changed || !strings.Contains(err.Error(), "lym board upsert") {
			t.Errorf("PromoteWithAccount(c, 2) = changed %v, err %v; want a refusal naming lym board upsert", changed, err)
		}
	})

	t.Run("a note keeps its project", func(t *testing.T) {
		s := seed(t)
		if _, err := s.UpsertTask(map[string]any{"slug": "proj", "kind": "project"}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.UpsertTask(map[string]any{"slug": "a", "project": "proj"}); err != nil {
			t.Fatal(err)
		}
		got, _, err := s.Promote("a")
		if err != nil || got.Project != "proj" {
			t.Errorf("Promote(a) = %+v, %v; want the promoted task to keep project proj", got, err)
		}
	})

	t.Run("a note keeps its depends_on, and a given depends_on replaces it", func(t *testing.T) {
		tests := []struct {
			name  string
			given []string
			want  []string
		}{
			{"NoneGiven", nil, []string{"c"}},
			{"Given", []string{"d"}, []string{"d"}},
			{"EmptyGiven", []string{}, []string{}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				s := seed(t)
				for _, fields := range []map[string]any{{"slug": "d", "kind": "task"}, {"slug": "a", "depends_on": []string{"c"}}} {
					if _, err := s.UpsertTask(fields); err != nil {
						t.Fatal(err)
					}
				}
				got, changed, err := s.PromoteWithDeps("a", tt.given)
				if err != nil || !changed || got.Kind != boardengine.KindTask || !slices.Equal(got.DependsOn, tt.want) {
					t.Errorf("PromoteWithDeps(a, %v) = kind %q, depends_on %v, changed %v, err %v; want a task depending on %v",
						tt.given, got.Kind, got.DependsOn, changed, err, tt.want)
				}
			})
		}
	})

	t.Run("a project refused naming lym beam create", func(t *testing.T) {
		s := seed(t)
		if _, err := s.UpsertTask(map[string]any{"slug": "proj", "kind": "project"}); err != nil {
			t.Fatal(err)
		}
		_, changed, err := s.Promote("proj")
		if err == nil || changed || !stringContains(err.Error(), `"proj"`) || !stringContains(err.Error(), "lym beam create proj") {
			t.Fatalf("changed %v, err %v; want a refusal naming proj and lym beam create", changed, err)
		}
		if stored, _ := s.GetTask("proj"); stored.Kind != boardengine.KindProject {
			t.Errorf("a refused promote changed the project: kind %q", stored.Kind)
		}
	})

	t.Run("missing entry refused", func(t *testing.T) {
		s := seed(t)
		if _, _, err := s.Promote("nope"); err == nil || !stringContains(err.Error(), "not found") {
			t.Errorf("expected not found, got %v", err)
		}
	})
}

func TestPrune(t *testing.T) {
	tiergate.Require(t, 0)
	s := boardengine.NewStore("")
	if _, err := s.UpsertTask(map[string]any{"slug": "d1", "kind": "task"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertTask(map[string]any{"slug": "live", "kind": "task", "depends_on": []string{"d1"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertTask(map[string]any{"slug": "waiting", "kind": "note", "depends_on": []string{"d1", "live"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertTask(map[string]any{"slug": "d2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertTask(map[string]any{"slug": "ab"}); err != nil {
		t.Fatal(err)
	}
	done, abandoned := "done", "abandoned"
	if err := s.SetStatus("d1", &done); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStatus("d2", &done); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStatus("ab", &abandoned); err != nil {
		t.Fatal(err)
	}

	removed := s.Prune()
	if !sliceEqualStrings(removed, []string{"d1", "d2"}) {
		t.Errorf("removed = %v", removed)
	}
	if _, ok := s.GetTask("d1"); ok {
		t.Errorf("d1 should be gone")
	}
	if _, ok := s.GetTask("ab"); !ok {
		t.Errorf("abandoned entry should survive")
	}
	live, _ := s.GetTask("live")
	if len(live.DependsOn) != 0 {
		t.Errorf("depends_on not stripped: %v", live.DependsOn)
	}
	if waiting, _ := s.GetTask("waiting"); !slices.Equal(waiting.DependsOn, []string{"live"}) {
		t.Errorf("depends_on of note waiting = %v; want [live], the pruned d1 stripped", waiting.DependsOn)
	}
	if again := s.Prune(); len(again) != 0 {
		t.Errorf("second prune removed %v", again)
	}

	t.Run("a pruned slug leaves every order and a done project a surviving member names stays", func(t *testing.T) {
		s := boardengine.NewStore("")
		for _, fields := range []map[string]any{
			{"slug": "outer", "kind": "project"},
			{"slug": "inner", "kind": "project", "project": "outer"},
			{"slug": "kept-member", "kind": "task", "project": "inner"},
			{"slug": "done-member", "kind": "task", "project": "inner", "status": "done"},
			{"slug": "empty", "kind": "project", "status": "done"},
			{"slug": "inner", "order": []string{"done-member", "kept-member"}},
			{"slug": "outer", "status": "done"},
			{"slug": "inner", "status": "done"},
		} {
			if _, err := s.UpsertTask(fields); err != nil {
				t.Fatal(err)
			}
		}
		removed := s.Prune()
		if !sliceEqualStrings(removed, []string{"done-member", "empty"}) {
			t.Errorf("removed = %v; want [done-member empty], the done projects outer and inner staying for kept-member", removed)
		}
		if inner, _ := s.GetTask("inner"); !sliceEqualStrings(inner.Order, []string{"kept-member"}) {
			t.Errorf("order of inner = %v; want [kept-member]", inner.Order)
		}
	})
}

func TestFind(t *testing.T) {
	tiergate.Require(t, 0)
	s := boardengine.NewStore("")
	for _, f := range []map[string]any{
		{"slug": "alpha-slug", "title": "One"},
		{"slug": "b", "title": "Needle Title"},
		{"slug": "c", "title": "Three", "brief": "has a NEEDLE here"},
		{"slug": "d", "title": "Four", "body": "deep needle body"},
		{"slug": "e", "title": "Five"},
	} {
		if _, err := s.UpsertTask(f); err != nil {
			t.Fatal(err)
		}
	}
	done := "done"
	if err := s.SetStatus("d", &done); err != nil {
		t.Fatal(err)
	}

	slugs := func(bs []boardengine.BriefTask) []string {
		out := []string{}
		for _, b := range bs {
			out = append(out, b.Slug)
		}
		return out
	}

	if got := slugs(s.Find("NEEDLE", nil)); !sliceEqualStrings(got, []string{"b", "c", "d"}) {
		t.Errorf("title/brief/body match (done included) = %v", got)
	}
	if got := slugs(s.Find("ALPHA-SLUG", nil)); !sliceEqualStrings(got, []string{"alpha-slug"}) {
		t.Errorf("slug match = %v", got)
	}
	got := s.Find("zzz", nil)
	if got == nil || len(got) != 0 {
		t.Errorf("no match should be an empty slice, got %v", got)
	}
}

// TestUpsertIssues verifies that issues defaults to empty and is replaced as a whole.
// It also verifies that duplicate and non-positive numbers are refused.
func TestUpsertIssues(t *testing.T) {
	tiergate.Require(t, 0)
	s := boardengine.NewStore("")
	task, err := s.UpsertTask(map[string]any{"slug": "a"})
	if err != nil {
		t.Fatalf("UpsertTask: %v", err)
	}
	if task.Issues == nil || len(task.Issues) != 0 {
		t.Errorf("Issues = %#v, want an empty list", task.Issues)
	}

	if task, err = s.UpsertTask(map[string]any{"slug": "a", "issues": []int{4, 5}}); err != nil || len(task.Issues) != 2 {
		t.Fatalf("set issues: %v, %v", task.Issues, err)
	}
	if task, err = s.UpsertTask(map[string]any{"slug": "a", "issues": []int{6}}); err != nil || len(task.Issues) != 1 || task.Issues[0] != 6 {
		t.Errorf("issues must be replaced as a whole: %v, %v", task.Issues, err)
	}

	for name, issues := range map[string][]int{"duplicate": {2, 2}, "zero": {0}, "negative": {-3}} {
		if _, err := s.UpsertTask(map[string]any{"slug": "a", "issues": issues}); err == nil {
			t.Errorf("%s: want a refusal", name)
		}
	}
	if got := s.Tasks()[0].Issues; len(got) != 1 || got[0] != 6 {
		t.Errorf("a refused upsert changed issues to %v", got)
	}
}

// TestMergeTasksIssueCarry verifies that a merge records the removed entries' issues on the upserted entry.
func TestMergeTasksIssueCarry(t *testing.T) {
	tiergate.Require(t, 0)
	seed := func(t *testing.T) *boardengine.Store {
		t.Helper()
		s := boardengine.NewStore("")
		for _, fields := range []map[string]any{
			{"slug": "a", "title": "A", "issues": []int{3}},
			{"slug": "b", "title": "B", "issues": []int{3, 5}},
		} {
			if _, err := s.UpsertTask(fields); err != nil {
				t.Fatalf("seed: %v", err)
			}
		}
		return s
	}

	t.Run("carries removed issues after the existing ones", func(t *testing.T) {
		s := seed(t)
		if _, err := s.UpsertTask(map[string]any{"slug": "c", "title": "C", "issues": []int{1}}); err != nil {
			t.Fatalf("seed: %v", err)
		}
		// The payload does not name issues,
		// so the existing entry's own list leads.
		got, err := s.MergeTasks([]string{"a", "b"}, map[string]any{"slug": "c"}, nil)
		if err != nil {
			t.Fatalf("merge: %v", err)
		}
		if want := []int{1, 3, 5}; !slices.Equal(got.Issues, want) {
			t.Errorf("returned issues = %v; want %v", got.Issues, want)
		}
		saved, _ := s.GetTask("c")
		if want := []int{1, 3, 5}; !slices.Equal(saved.Issues, want) {
			t.Errorf("saved issues = %v; want %v", saved.Issues, want)
		}
	})

	t.Run("a payload that names issues keeps its own numbers first", func(t *testing.T) {
		s := seed(t)
		got, err := s.MergeTasks([]string{"a", "b"}, map[string]any{"slug": "c", "title": "C", "issues": []int{9, 3}}, nil)
		if err != nil {
			t.Fatalf("merge: %v", err)
		}
		if want := []int{9, 3, 5}; !slices.Equal(got.Issues, want) {
			t.Errorf("issues = %v; want %v", got.Issues, want)
		}
	})

	t.Run("a remove slug that matches nothing adds nothing", func(t *testing.T) {
		s := seed(t)
		got, err := s.MergeTasks([]string{"ghost"}, map[string]any{"slug": "c", "title": "C", "issues": []int{1}}, nil)
		if err != nil {
			t.Fatalf("merge: %v", err)
		}
		if want := []int{1}; !slices.Equal(got.Issues, want) {
			t.Errorf("issues = %v; want %v", got.Issues, want)
		}
	})

	t.Run("a set-status failure leaves the store unchanged", func(t *testing.T) {
		dir := t.TempDir()
		s := boardengine.NewStore(dir)
		if err := s.Load(); err != nil {
			t.Fatalf("load: %v", err)
		}
		if _, err := s.UpsertTask(map[string]any{"slug": "b", "title": "B", "issues": []int{3, 5}}); err != nil {
			t.Fatalf("seed: %v", err)
		}
		if err := s.Save(); err != nil {
			t.Fatalf("save: %v", err)
		}

		s2 := boardengine.NewStore(dir)
		if err := s2.Load(); err != nil {
			t.Fatalf("load s2: %v", err)
		}
		status := "active"
		_, err := s2.MergeTasks(
			[]string{"b"},
			map[string]any{"slug": "c", "title": "C"},
			&boardengine.MergeStatusUpdate{Selector: "ghost", Status: &status},
		)
		if err == nil {
			t.Fatalf("expected error when set_status targets a missing slug")
		}

		s3 := boardengine.NewStore(dir)
		if err := s3.Load(); err != nil {
			t.Fatalf("load s3: %v", err)
		}
		b, found := s3.GetTask("b")
		if !found || !slices.Equal(b.Issues, []int{3, 5}) {
			t.Errorf("on-disk b = %v (found %v); want issues [3 5]", b.Issues, found)
		}
		if _, found := s3.GetTask("c"); found {
			t.Errorf("c was saved despite the failed merge")
		}
	})
}
