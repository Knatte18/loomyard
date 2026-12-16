// task_test.go holds unit tests for Task construction in task.go.
//
// It covers NewTask's defaults and kind validation, and ApplyPatch's field overlay.

package boardengine_test

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestNewTask(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("creates task with correct defaults when only slug provided", func(t *testing.T) {
		fields := map[string]any{
			"slug": "my-task",
		}
		task, err := boardengine.NewTask(fields, 1)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if task.Slug != "my-task" {
			t.Errorf("expected slug 'my-task', got %q", task.Slug)
		}
		if len(task.DependsOn) != 0 {
			t.Errorf("expected empty DependsOn, got %v", task.DependsOn)
		}
		if task.Isolated != false {
			t.Errorf("expected Isolated=false, got %v", task.Isolated)
		}
		if task.Kind != boardengine.KindNote || task.Labels == nil || len(task.Labels) != 0 {
			t.Errorf("expected Kind=note and empty non-nil Labels, got %q %#v", task.Kind, task.Labels)
		}
		if task.Status != nil {
			t.Errorf("expected Status=nil, got %v", task.Status)
		}
	})

	t.Run("ID is set to the provided nextID", func(t *testing.T) {
		fields := map[string]any{
			"slug": "test-task",
		}
		task, err := boardengine.NewTask(fields, 42)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if task.ID != 42 {
			t.Errorf("expected ID=42, got %d", task.ID)
		}
	})

	t.Run("missing slug returns error", func(t *testing.T) {
		fields := map[string]any{}
		_, err := boardengine.NewTask(fields, 1)
		if err == nil {
			t.Fatalf("expected error for missing slug, got nil")
		}
	})

	t.Run("explicit DependsOn provided in fields is stored correctly", func(t *testing.T) {
		fields := map[string]any{
			"slug":       "test-task",
			"depends_on": []string{"task-a", "task-b"},
		}
		task, err := boardengine.NewTask(fields, 1)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(task.DependsOn) != 2 {
			t.Errorf("expected 2 dependencies, got %d", len(task.DependsOn))
		}
		if task.DependsOn[0] != "task-a" || task.DependsOn[1] != "task-b" {
			t.Errorf("expected [task-a task-b], got %v", task.DependsOn)
		}
	})

	t.Run("slug exceeding MaxSlugLength is rejected", func(t *testing.T) {
		fields := map[string]any{
			"slug": strings.Repeat("a", 33),
		}
		_, err := boardengine.NewTask(fields, 1)
		if err == nil {
			t.Fatalf("expected error for 33-character slug, got nil")
		}
		if !strings.Contains(err.Error(), "exceeds max length") {
			t.Errorf("expected error containing 'exceeds max length', got: %v", err)
		}
	})

	t.Run("slug root is rejected as reserved", func(t *testing.T) {
		_, err := boardengine.NewTask(map[string]any{"slug": boardengine.RootSubject, "kind": boardengine.KindProject}, 1)
		if err == nil || !strings.Contains(err.Error(), "reserved for the root project") {
			t.Errorf("NewTask(slug root) error = %v; want one containing %q", err, "reserved for the root project")
		}
	})

	t.Run("slug that would name a file outside the board directory is rejected", func(t *testing.T) {
		for _, slug := range []string{"a/b", `a\b`, "a/../../README", "..", "a..b"} {
			_, err := boardengine.NewTask(map[string]any{"slug": slug, "kind": boardengine.KindNote}, 1)
			if err == nil || !strings.Contains(err.Error(), "path separator") {
				t.Errorf("NewTask(slug %q) error = %v; want one containing %q", slug, err, "path separator")
			}
		}
	})

	t.Run("slug at MaxSlugLength is accepted", func(t *testing.T) {
		fields := map[string]any{
			"slug": strings.Repeat("a", 32),
		}
		task, err := boardengine.NewTask(fields, 1)
		if err != nil {
			t.Fatalf("unexpected error for 32-character slug: %v", err)
		}
		if task.Slug != strings.Repeat("a", 32) {
			t.Errorf("expected slug to round-trip, got %q", task.Slug)
		}
	})

	t.Run("short_name field round-trips onto Task.ShortName", func(t *testing.T) {
		fields := map[string]any{
			"slug":       "my-task",
			"short_name": "mt",
		}
		task, err := boardengine.NewTask(fields, 1)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if task.ShortName != "mt" {
			t.Errorf("expected ShortName='mt', got %q", task.ShortName)
		}
	})

	t.Run("recipe field round-trips onto Task.Recipe", func(t *testing.T) {
		fields := map[string]any{
			"slug":   "my-task",
			"recipe": "batten",
		}
		task, err := boardengine.NewTask(fields, 1)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if task.Recipe != "batten" {
			t.Errorf("expected Recipe='batten', got %q", task.Recipe)
		}
	})

	t.Run("absent recipe field reads back as the empty string", func(t *testing.T) {
		fields := map[string]any{
			"slug": "my-task",
		}
		task, err := boardengine.NewTask(fields, 1)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if task.Recipe != "" {
			t.Errorf("expected Recipe='', got %q", task.Recipe)
		}
	})

	t.Run("kind and labels round-trip onto the task", func(t *testing.T) {
		task, err := boardengine.NewTask(map[string]any{"slug": "my-task", "kind": "task", "labels": []string{"bug", "area"}}, 1)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if task.Kind != boardengine.KindTask || len(task.Labels) != 2 || task.Labels[0] != "bug" || task.Labels[1] != "area" {
			t.Errorf("got kind %q labels %v, want task [bug area]", task.Kind, task.Labels)
		}
	})

	t.Run("a payload carrying owner_machine stores none on a note, a task or a grouping project, and a beam project keeps it", func(t *testing.T) {
		for _, tt := range []struct {
			name   string
			fields map[string]any
			want   string
		}{
			{"note", map[string]any{"slug": "n", "owner_machine": "neve"}, ""},
			{"task", map[string]any{"slug": "t", "kind": boardengine.KindTask, "labels": []string{"bug"}, "owner_machine": "neve"}, ""},
			{"grouping project", map[string]any{"slug": "g", "kind": boardengine.KindProject, "labels": []string{"bug"}, "owner_machine": "neve"}, ""},
			{"beam project", map[string]any{"slug": "b", "kind": boardengine.KindProject, "labels": []string{"bug"}, "beam": true, "owner_machine": "neve"}, "neve"},
		} {
			entry, err := boardengine.NewTask(tt.fields, 1)
			if err != nil {
				t.Fatalf("%s: unexpected error: %v", tt.name, err)
			}
			if entry.OwnerMachine != tt.want {
				t.Errorf("%s OwnerMachine = %q; want %q", tt.name, entry.OwnerMachine, tt.want)
			}
		}
	})

	t.Run("recipe pawl is accepted on a project, and another project recipe or pawl on a task is refused naming the fix", func(t *testing.T) {
		for _, tt := range []struct {
			name    string
			fields  map[string]any
			wantErr []string
		}{
			{"project pawl", map[string]any{"slug": "p", "kind": boardengine.KindProject, "labels": []string{"bug"}, "recipe": "pawl"}, nil},
			{"project tapestry", map[string]any{"slug": "p", "kind": boardengine.KindProject, "labels": []string{"bug"}, "recipe": "tapestry"}, []string{`project "p"`, `recipe "tapestry"`, "pawl"}},
			{"task pawl", map[string]any{"slug": "t", "kind": boardengine.KindTask, "labels": []string{"bug"}, "recipe": "pawl"}, []string{`task "t"`, "tapestry, motif, darn, hardener or sampler", "beam project"}},
		} {
			_, err := boardengine.NewTask(tt.fields, 1)
			if len(tt.wantErr) == 0 {
				if err != nil {
					t.Errorf("%s: NewTask error = %v; want none", tt.name, err)
				}
				continue
			}
			for _, want := range tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("%s: NewTask error = %v; want it to carry %q", tt.name, err, want)
				}
			}
		}
	})

	t.Run("a review branch is accepted on a sampler task alone and refused naming the field to correct", func(t *testing.T) {
		review := func(overrides map[string]any) map[string]any {
			fields := map[string]any{"slug": "login", "kind": boardengine.KindTask, "labels": []string{"bug"}, "recipe": "sampler", "origin_branch": "hanf/login"}
			maps.Copy(fields, overrides)
			return fields
		}
		for _, tt := range []struct {
			name    string
			fields  map[string]any
			wantErr string
		}{
			{"a branch alone", review(nil), ""},
			{"a branch with its pull request", review(map[string]any{"review_pull_request": 325}), ""},
			{"a note keeps it until its promotion", review(map[string]any{"kind": boardengine.KindNote, "recipe": ""}), ""},
			{"another recipe", review(map[string]any{"recipe": "darn"}), "set the recipe to sampler"},
			{"a pull request without its branch", review(map[string]any{"origin_branch": "", "review_pull_request": 325}), "`lym review 325`"},
			{"a negative pull request", review(map[string]any{"review_pull_request": -1}), "number is positive"},
			{"a branch git reads as an option", review(map[string]any{"origin_branch": "--all"}), "no branch name"},
			{"a project", review(map[string]any{"kind": boardengine.KindProject, "recipe": ""}), "only a task reviews a branch"},
		} {
			task, err := boardengine.NewTask(tt.fields, 1)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("%s: NewTask error = %v; want it to carry %q", tt.name, err, tt.wantErr)
				}
				continue
			}
			if err != nil || task.OriginBranch != "hanf/login" {
				t.Errorf("%s: NewTask origin branch = %q, %v; want hanf/login", tt.name, task.OriginBranch, err)
			}
		}
	})

	t.Run("an unknown kind is refused", func(t *testing.T) {
		_, err := boardengine.NewTask(map[string]any{"slug": "my-task", "kind": "epic"}, 1)
		if err == nil || !strings.Contains(err.Error(), "kind") {
			t.Errorf("expected refusal naming kind, got %v", err)
		}
	})

	t.Run("a null labels value reads back as an empty list", func(t *testing.T) {
		task, err := boardengine.NewTask(map[string]any{"slug": "my-task", "labels": nil}, 1)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if task.Labels == nil || len(task.Labels) != 0 {
			t.Errorf("expected empty non-nil Labels, got %#v", task.Labels)
		}
	})

	t.Run("priority is stored only when high or low", func(t *testing.T) {
		tests := []struct {
			priority string
			want     string
		}{
			{"high", `"priority":"high"`},
			{"low", `"priority":"low"`},
			{"normal", ""},
		}
		for _, tt := range tests {
			task, err := boardengine.NewTask(map[string]any{"slug": "my-task", "priority": tt.priority}, 1)
			if err != nil {
				t.Fatalf("NewTask(priority %q): %v", tt.priority, err)
			}
			got, err := json.Marshal(task)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if tt.want == "" && strings.Contains(string(got), `"priority"`) {
				t.Errorf("NewTask(priority %q) JSON = %s; want no priority key", tt.priority, got)
			}
			if tt.want != "" && !strings.Contains(string(got), tt.want) {
				t.Errorf("NewTask(priority %q) JSON = %s; want %s", tt.priority, got, tt.want)
			}
		}
	})

	t.Run("an unknown priority is refused naming the accepted values", func(t *testing.T) {
		_, err := boardengine.NewTask(map[string]any{"slug": "my-task", "priority": "urgent"}, 1)
		if err == nil {
			t.Fatal("NewTask(priority urgent) = nil error; want a refusal")
		}
		for _, want := range []string{`"my-task"`, `"urgent"`, "high", "normal", "low"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("refusal %q lacks %q", err.Error(), want)
			}
		}
	})

	t.Run("omitempty keeps a record with no recipe free of the key", func(t *testing.T) {
		task, err := boardengine.NewTask(map[string]any{"slug": "my-task"}, 1)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		got, err := json.Marshal(task)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if strings.Contains(string(got), `"recipe"`) {
			t.Errorf("expected no \"recipe\" key in JSON with empty Recipe, got: %s", got)
		}
	})
}

// TestNewTask_PlainProjectRunSettings pins which run_settings a plain project takes: the per-task beam keys alone.
// A refusal of any other key names the project, the key and the per-task keys.
// beam.task_account is refused naming the beam.yaml that sets it instead.
func TestNewTask_PlainProjectRunSettings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	perTaskKeys := []string{"pull_request", "land_notice", "autonomy", "run_watch", "window_placement", "plan_ahead"}
	tests := []struct {
		name     string
		settings map[string]any
		// offending is the text naming what is refused, empty for settings the project takes.
		offending string
		// wayForward is the text the refusal's way forward holds in place of the per-task keys, empty for those keys.
		wayForward string
	}{
		{"APerTaskBeamKeyIsTaken", map[string]any{"beam": map[string]any{"autonomy": "halts"}}, "", ""},
		{"ABeamKeyThatIsNoPerTaskKeyIsRefused", map[string]any{"beam": map[string]any{"max_runs": 2}}, "beam.max_runs", ""},
		{"AnotherModuleIsRefused", map[string]any{"loom": map[string]any{"autonomy": "halts"}}, `for "loom"`, ""},
		{"TheAccountIsRefused", map[string]any{"beam": map[string]any{"account": "2"}}, "beam.account", ""},
		{"TheTasksAccountIsRefused", map[string]any{"beam": map[string]any{"task_account": "B"}}, "beam.task_account",
			"lym config beam --set task_account=<value>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fields := map[string]any{"slug": "grp", "kind": boardengine.KindProject, "run_settings": tt.settings}
			_, err := boardengine.NewTask(fields, 1)
			if tt.offending == "" {
				if err != nil {
					t.Errorf("NewTask(%v) error = %v; want nil", tt.settings, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("NewTask(%v) error = nil; want a refusal", tt.settings)
			}
			wants := append([]string{`"grp"`, tt.offending}, perTaskKeys...)
			if tt.wayForward != "" {
				wants = []string{`"grp"`, tt.offending, tt.wayForward}
			}
			for _, want := range wants {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("NewTask(%v) error = %q; want it to contain %q", tt.settings, err, want)
				}
			}
		})
	}
}

// TestCheckAccount pins which entry account values pass and which are refused.
// A number above 26 is refused naming the hub's letter list, and any other bad value names the forms.
func TestCheckAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		value string
		// wantErr is the text the refusal holds, empty for a value that passes.
		wantErr string
	}{
		{"TheEmptyClearPasses", "", ""},
		{"AutoPasses", "auto", ""},
		{"TheLegacyDefaultPasses", "default", ""},
		{"ALetterPasses", "B", ""},
		{"ALegacyNumberPasses", "26", ""},
		{"ANumberAbove26IsRefusedNamingTheLetterList", "27", "claude.account_letters"},
		{"ALowerCaseLetterIsRefusedNamingTheForms", "b", "a letter A to Z"},
		{"ANumberWithALeadingZeroIsRefused", "02", "a letter A to Z"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := boardengine.CheckAccount(tt.value)
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("CheckAccount(%q) = %v; want nil", tt.value, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("CheckAccount(%q) = %v; want an error containing %q", tt.value, err, tt.wantErr)
			}
		})
	}
}

func TestShortNameOrSlug(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("falls back to Slug when ShortName is empty", func(t *testing.T) {
		task := boardengine.Task{Slug: "x"}
		if got := task.ShortNameOrSlug(); got != "x" {
			t.Errorf("expected 'x', got %q", got)
		}
	})

	t.Run("prefers ShortName when set", func(t *testing.T) {
		task := boardengine.Task{Slug: "x", ShortName: "y"}
		if got := task.ShortNameOrSlug(); got != "y" {
			t.Errorf("expected 'y', got %q", got)
		}
	})
}

func TestApplyPatch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("overlays title onto existing task, other fields unchanged", func(t *testing.T) {
		existing := boardengine.Task{
			ID:        1,
			Slug:      "test",
			Title:     "Old Title",
			Kind:      boardengine.KindNote,
			Brief:     "Original brief",
			DependsOn: []string{"a"},
		}
		patch := map[string]any{
			"title": "New Title",
		}
		result, err := boardengine.ApplyPatch(existing, patch)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result.Title != "New Title" {
			t.Errorf("expected Title='New Title', got %q", result.Title)
		}
		if result.Brief != "Original brief" {
			t.Errorf("expected Brief='Original brief', got %q", result.Brief)
		}
		if len(result.DependsOn) != 1 || result.DependsOn[0] != "a" {
			t.Errorf("expected DependsOn=[a], got %v", result.DependsOn)
		}
	})

	t.Run("DependsOn is updated when provided", func(t *testing.T) {
		existing := boardengine.Task{
			ID:        1,
			Slug:      "test",
			Kind:      boardengine.KindTask,
			DependsOn: []string{"a"},
		}
		patch := map[string]any{
			"depends_on": []string{"x", "y", "z"},
		}
		result, err := boardengine.ApplyPatch(existing, patch)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(result.DependsOn) != 3 {
			t.Errorf("expected 3 dependencies, got %d", len(result.DependsOn))
		}
		if result.DependsOn[0] != "x" || result.DependsOn[1] != "y" || result.DependsOn[2] != "z" {
			t.Errorf("expected [x y z], got %v", result.DependsOn)
		}
	})

	t.Run("existing Status is preserved when not in patch", func(t *testing.T) {
		statusVal := "in-progress"
		existing := boardengine.Task{
			ID:     1,
			Slug:   "test",
			Kind:   boardengine.KindNote,
			Status: &statusVal,
		}
		patch := map[string]any{
			"title": "Updated",
		}
		result, err := boardengine.ApplyPatch(existing, patch)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result.Status == nil {
			t.Errorf("expected Status to be preserved, got nil")
		}
		if result.Status != nil && *result.Status != "in-progress" {
			t.Errorf("expected Status='in-progress', got %q", *result.Status)
		}
	})

	t.Run("Status can be cleared by patching with status: nil", func(t *testing.T) {
		statusVal := "in-progress"
		existing := boardengine.Task{
			ID:     1,
			Slug:   "test",
			Kind:   boardengine.KindNote,
			Status: &statusVal,
		}
		patch := map[string]any{
			"status": nil,
		}
		result, err := boardengine.ApplyPatch(existing, patch)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result.Status != nil {
			t.Errorf("expected Status=nil, got %v", result.Status)
		}
	})

	t.Run("priority survives a patch without it and normal clears it", func(t *testing.T) {
		existing := boardengine.Task{ID: 1, Slug: "test", Kind: boardengine.KindNote, Priority: boardengine.PriorityHigh}
		kept, err := boardengine.ApplyPatch(existing, map[string]any{"title": "Updated"})
		if err != nil || kept.Priority != boardengine.PriorityHigh {
			t.Errorf("ApplyPatch(title) priority = %q, err %v; want high", kept.Priority, err)
		}
		cleared, err := boardengine.ApplyPatch(existing, map[string]any{"priority": "normal"})
		if err != nil || cleared.Priority != "" {
			t.Errorf("ApplyPatch(priority normal) priority = %q, err %v; want empty", cleared.Priority, err)
		}
		if _, err := boardengine.ApplyPatch(existing, map[string]any{"priority": "HIGH"}); err == nil {
			t.Error("ApplyPatch(priority HIGH) = nil error; want a refusal")
		}
	})

	t.Run("run settings survive a patch without them and an empty object clears them", func(t *testing.T) {
		existing := boardengine.Task{ID: 1, Slug: "test", Kind: boardengine.KindNote, RunSettings: map[string]any{"loom": map[string]any{"review_max_bounces": 2.0}}}
		kept, err := boardengine.ApplyPatch(existing, map[string]any{"title": "Updated"})
		if err != nil || kept.RunSettings["loom"] == nil {
			t.Errorf("ApplyPatch(title) run settings = %v, err %v; want kept", kept.RunSettings, err)
		}
		cleared, err := boardengine.ApplyPatch(existing, map[string]any{"run_settings": map[string]any{}})
		if err != nil || cleared.RunSettings != nil {
			t.Errorf("ApplyPatch(run_settings {}) run settings = %v, err %v; want nil", cleared.RunSettings, err)
		}
	})

	t.Run("patching slug beyond MaxSlugLength is rejected", func(t *testing.T) {
		existing := boardengine.Task{ID: 1, Slug: "test"}
		patch := map[string]any{
			"slug": strings.Repeat("a", 33),
		}
		_, err := boardengine.ApplyPatch(existing, patch)
		if err == nil {
			t.Fatalf("expected error for 33-character slug patch, got nil")
		}
		if !strings.Contains(err.Error(), "exceeds max length") {
			t.Errorf("expected error containing 'exceeds max length', got: %v", err)
		}
	})

	t.Run("patching slug to root is rejected as reserved", func(t *testing.T) {
		existing := boardengine.Task{ID: 1, Slug: "test", Kind: boardengine.KindNote}
		_, err := boardengine.ApplyPatch(existing, map[string]any{"slug": boardengine.RootSubject})
		if err == nil || !strings.Contains(err.Error(), "reserved for the root project") {
			t.Errorf("ApplyPatch(slug root) error = %v; want one containing %q", err, "reserved for the root project")
		}
	})

	t.Run("patching an entry already named root leaves it patchable", func(t *testing.T) {
		existing := boardengine.Task{ID: 1, Slug: boardengine.RootSubject, Kind: boardengine.KindNote}
		result, err := boardengine.ApplyPatch(existing, map[string]any{"title": "Renamed"})
		if err != nil {
			t.Fatalf("ApplyPatch(title on slug root) error = %v; want nil", err)
		}
		if result.Slug != boardengine.RootSubject {
			t.Errorf("ApplyPatch(title on slug root) slug = %q; want %q", result.Slug, boardengine.RootSubject)
		}
	})

	t.Run("patching slug at MaxSlugLength is accepted", func(t *testing.T) {
		existing := boardengine.Task{ID: 1, Slug: "test", Kind: boardengine.KindNote}
		patch := map[string]any{
			"slug": strings.Repeat("a", 32),
		}
		result, err := boardengine.ApplyPatch(existing, patch)
		if err != nil {
			t.Fatalf("unexpected error for 32-character slug patch: %v", err)
		}
		if result.Slug != strings.Repeat("a", 32) {
			t.Errorf("expected slug to round-trip, got %q", result.Slug)
		}
	})
}
