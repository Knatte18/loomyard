// layer_test.go — unit tests for derived fields (layer.go).
//
// It covers the depth assignment of ComputeLayers and the order RenderOrder gives.

package boardengine_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestComputeLayers(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name      string
		tasks     []boardengine.Task
		foreign   boardengine.ForeignRecord
		want      map[string]string
		wantError bool
	}{
		{
			name: "an open wait on another hub's entry weighs as one on a ready task, and a met one adds nothing",
			tasks: []boardengine.Task{
				{ID: 1, Slug: "after-landed", DependsOn: []string{"ten:landed"}},
				{ID: 2, Slug: "after-open", DependsOn: []string{"ten:open"}},
				{ID: 3, Slug: "after-unread", DependsOn: []string{"ten:never-read"}},
				{ID: 4, Slug: "chained", DependsOn: []string{"after-open"}},
			},
			foreign: boardengine.ForeignRecord{Entries: map[string]boardengine.ForeignEntry{
				"ten:landed": {Handle: "T3", State: boardengine.ForeignDone},
				"ten:open":   {Handle: "T4", State: boardengine.ForeignOpen},
			}},
			want: map[string]string{"after-landed": "Ready", "after-open": "A", "after-unread": "A", "chained": "B"},
		},
		{
			name: "single task no deps",
			tasks: []boardengine.Task{
				{ID: 1, Slug: "a", Title: "Task A", DependsOn: []string{}},
			},
			want: map[string]string{"a": "Ready"},
		},
		{
			name: "A depends on B",
			tasks: []boardengine.Task{
				{ID: 1, Slug: "a", Title: "Task A", DependsOn: []string{"b"}},
				{ID: 2, Slug: "b", Title: "Task B", DependsOn: []string{}},
			},
			want: map[string]string{"a": "A", "b": "Ready"},
		},
		{
			name: "done task excluded from depth",
			tasks: []boardengine.Task{
				{ID: 1, Slug: "a", Title: "Task A", DependsOn: []string{"b"}},
				{ID: 2, Slug: "b", Title: "Task B", DependsOn: []string{}, Status: stringPtr("done")},
			},
			want: map[string]string{"a": "Ready", "b": "__done__"},
		},
		{
			name: "running task weighs as a ready one along a chain",
			tasks: []boardengine.Task{
				{ID: 1, Slug: "run", Title: "Running", Status: stringPtr(boardengine.RunStatus("plan", "burler"))},
				{ID: 2, Slug: "x", Title: "Task X", DependsOn: []string{"run"}},
				{ID: 3, Slug: "y", Title: "Task Y", DependsOn: []string{"x"}},
				{ID: 4, Slug: "free", Title: "Task Free"},
				{ID: 5, Slug: "word", Title: "Hand-set status", Status: stringPtr("running")},
			},
			want: map[string]string{"run": "Running", "x": "A", "y": "B", "free": "Ready", "word": "Ready"},
		},
		{
			name: "a draft task carrying the discussed flag stays Draft, the layer following the status",
			tasks: []boardengine.Task{
				{ID: 1, Slug: "released-again", Title: "Released again", Status: stringPtr(boardengine.StatusDraft), Discussed: true},
			},
			want: map[string]string{"released-again": "Draft"},
		},
		{
			name: "an open project is neither ready nor a letter and weighs on a dependent as its deepest open member",
			tasks: []boardengine.Task{
				{ID: 1, Slug: "open", Title: "Open", Kind: boardengine.KindProject},
				{ID: 2, Slug: "held", Title: "Held", Kind: boardengine.KindProject, Beam: true, Status: stringPtr(boardengine.RunStatus("running", "Webster"))},
				{ID: 3, Slug: "finished", Title: "Finished", Kind: boardengine.KindProject, Status: stringPtr("done")},
				{ID: 4, Slug: "task", Title: "Task", Kind: boardengine.KindTask, DependsOn: []string{"open"}},
				{ID: 5, Slug: "awaiting", Title: "Awaiting", Kind: boardengine.KindProject, Beam: true, Status: stringPtr(boardengine.RunStatus("running", "Beam-Await"))},
				{ID: 6, Slug: "landed-member", Title: "Landed member", Kind: boardengine.KindTask, Project: "awaiting", Status: stringPtr("done")},
				{ID: 7, Slug: "after-beam", Title: "After beam", Kind: boardengine.KindTask, DependsOn: []string{"awaiting"}},
				{ID: 8, Slug: "complete", Title: "Complete", Kind: boardengine.KindProject},
				{ID: 9, Slug: "complete-member", Title: "Complete member", Kind: boardengine.KindTask, Project: "complete", Status: stringPtr("done")},
				{ID: 10, Slug: "after-complete", Title: "After complete", Kind: boardengine.KindTask, DependsOn: []string{"complete"}},
				{ID: 11, Slug: "base", Title: "Base", Kind: boardengine.KindTask},
				{ID: 12, Slug: "deep", Title: "Deep", Kind: boardengine.KindProject},
				{ID: 13, Slug: "deep-member", Title: "Deep member", Kind: boardengine.KindTask, Project: "deep", DependsOn: []string{"base"}},
				{ID: 14, Slug: "after-deep", Title: "After deep", Kind: boardengine.KindTask, DependsOn: []string{"deep"}},
			},
			want: map[string]string{
				"open": "Project", "held": "Running", "finished": "__done__", "task": "A", "awaiting": "Project",
				"landed-member": "__done__", "after-beam": "A", "complete": "Project", "complete-member": "__done__", "after-complete": "Ready",
				"base": "Ready", "deep": "Project", "deep-member": "A", "after-deep": "B",
			},
		},
		{
			name: "cycle through a project and its member",
			tasks: []boardengine.Task{
				{ID: 1, Slug: "proj", Title: "Proj", Kind: boardengine.KindProject},
				{ID: 2, Slug: "member", Title: "Member", Kind: boardengine.KindTask, Project: "proj", DependsOn: []string{"outsider"}},
				{ID: 3, Slug: "outsider", Title: "Outsider", Kind: boardengine.KindTask, DependsOn: []string{"proj"}},
			},
			wantError: true,
		},
		{
			name: "two projects each naming the other as their project are a cycle, not a crash",
			tasks: []boardengine.Task{
				{ID: 1, Slug: "loop-a", Title: "Loop A", Kind: boardengine.KindProject, Project: "loop-b"},
				{ID: 2, Slug: "loop-b", Title: "Loop B", Kind: boardengine.KindProject, Project: "loop-a"},
			},
			wantError: true,
		},
		{
			name: "a project naming itself as its project is a cycle, not a crash",
			tasks: []boardengine.Task{
				{ID: 1, Slug: "self", Title: "Self", Kind: boardengine.KindProject, Project: "self"},
			},
			wantError: true,
		},
		{
			name: "a draft task is Draft whatever its dependencies or isolation, and weighs as a ready one",
			tasks: []boardengine.Task{
				{ID: 1, Slug: "free", Title: "Free", Status: stringPtr(boardengine.StatusDraft)},
				{ID: 2, Slug: "base", Title: "Base"},
				{ID: 3, Slug: "waiting", Title: "Waiting", DependsOn: []string{"base"}, Status: stringPtr(boardengine.StatusDraft)},
				{ID: 4, Slug: "alone", Title: "Alone", Isolated: true, Status: stringPtr(boardengine.StatusDraft)},
				{ID: 5, Slug: "after", Title: "After", DependsOn: []string{"free"}},
			},
			want: map[string]string{"free": "Draft", "base": "Ready", "waiting": "Draft", "alone": "Draft", "after": "A"},
		},
		{
			name: "isolated task",
			tasks: []boardengine.Task{
				{ID: 1, Slug: "a", Title: "Task A", Isolated: true},
			},
			want: map[string]string{"a": "Z"},
		},
		{
			name: "chain of 3",
			tasks: []boardengine.Task{
				{ID: 1, Slug: "a", Title: "Task A", DependsOn: []string{"b"}},
				{ID: 2, Slug: "b", Title: "Task B", DependsOn: []string{"c"}},
				{ID: 3, Slug: "c", Title: "Task C", DependsOn: []string{}},
			},
			want: map[string]string{"a": "B", "b": "A", "c": "Ready"},
		},
		{
			name: "cycle through a running task",
			tasks: []boardengine.Task{
				{ID: 1, Slug: "a", Title: "Task A", DependsOn: []string{"b"}, Status: stringPtr(boardengine.RunStatus("running", "Webster"))},
				{ID: 2, Slug: "b", Title: "Task B", DependsOn: []string{"a"}},
			},
			wantError: true,
		},
		{
			// Ready and the 25 letters A..Y hold a chain of 26; a 27th entry exceeds the cap.
			name: "depth exceeds A..Y cap",
			tasks: func() []boardengine.Task {
				var tasks []boardengine.Task
				for i := 0; i < 27; i++ {
					slug := fmt.Sprintf("t%02d", i)
					var deps []string
					if i > 0 {
						deps = []string{tasks[i-1].Slug}
					}
					tasks = append(tasks, boardengine.Task{
						ID:        i + 1,
						Slug:      slug,
						Title:     "Task " + slug,
						DependsOn: deps,
					})
				}
				return tasks
			}(),
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := boardengine.ComputeLayers(tt.tasks, tt.foreign)
			if (err != nil) != tt.wantError {
				t.Fatalf("ComputeLayers() error = %v, wantError %v", err, tt.wantError)
			}
			if err != nil {
				return
			}
			if len(got) != len(tt.want) {
				t.Fatalf("ComputeLayers() got %d entries, want %d", len(got), len(tt.want))
			}
			for slug, wantLayer := range tt.want {
				if gotLayer, ok := got[slug]; !ok {
					t.Errorf("ComputeLayers() missing slug %q", slug)
				} else if gotLayer != wantLayer {
					t.Errorf("ComputeLayers() for slug %q got %q, want %q", slug, gotLayer, wantLayer)
				}
			}
		})
	}
}

// TestRenderOrder asserts the bucket order of RenderOrder, with tasks before notes and done entries last.
// It also asserts the priority order within a task layer, among open notes and among done entries;
// and the ID order within a bucket.
//
//testtiming:keep pins the bucket order, the task-before-note order and the ID sort within a bucket, which no other test asserts
func TestRenderOrder(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name  string
		tasks []boardengine.Task
		check func(t *testing.T, result []boardengine.TaskWithLayer)
	}{
		{
			name: "buckets in correct order",
			tasks: []boardengine.Task{
				{ID: 1, Slug: "done1", Title: "Done Task", Status: stringPtr("done")},
				{ID: 3, Slug: "z1", Title: "Isolated Task", Isolated: true},
				{ID: 4, Slug: "a1", Title: "Ready Task", DependsOn: []string{}},
				{ID: 5, Slug: "b1", Title: "Layer A Task", DependsOn: []string{"a1"}},
				{ID: 6, Slug: "r1", Title: "Running Task", Status: stringPtr(boardengine.RunStatus("running", "Webster"))},
				{ID: 7, Slug: "d1", Title: "Draft Task", Status: stringPtr(boardengine.StatusDraft)},
			},
			check: func(t *testing.T, result []boardengine.TaskWithLayer) {
				if len(result) != 6 {
					t.Fatalf("RenderOrder() got %d tasks, want 6", len(result))
				}
				wantOrder := []string{"r1", "a1", "b1", "z1", "d1", "done1"}
				wantLayers := []string{"Running", "Ready", "A", "Z", "Draft", "__done__"}
				for i, slug := range wantOrder {
					if result[i].Slug != slug {
						t.Errorf("RenderOrder() position %d got slug %q, want %q", i, result[i].Slug, slug)
					}
					if result[i].Layer != wantLayers[i] {
						t.Errorf("RenderOrder() position %d got layer %q, want %q", i, result[i].Layer, wantLayers[i])
					}
				}
			},
		},
		{
			name: "open tasks sort before open notes, then layer, and done goes last",
			tasks: []boardengine.Task{
				{ID: 1, Slug: "done1", Title: "Done", Kind: boardengine.KindTask, Status: stringPtr("done")},
				{ID: 2, Slug: "n2", Title: "Note 2", Kind: boardengine.KindNote},
				{ID: 3, Slug: "t1b", Title: "Task dependent", Kind: boardengine.KindTask, DependsOn: []string{"t1a"}},
				{ID: 4, Slug: "t1a", Title: "Task root", Kind: boardengine.KindTask},
				{ID: 5, Slug: "n1", Title: "Note 1", Kind: boardengine.KindNote},
				{ID: 6, Slug: "done-note", Title: "Done note", Kind: boardengine.KindNote, Status: stringPtr("done")},
			},
			check: func(t *testing.T, result []boardengine.TaskWithLayer) {
				var got []string
				for _, r := range result {
					got = append(got, r.Slug)
				}
				want := []string{"t1a", "t1b", "n2", "n1", "done1", "done-note"}
				if strings.Join(got, ",") != strings.Join(want, ",") {
					t.Errorf("RenderOrder() order = %v, want %v", got, want)
				}
			},
		},
		{
			name: "handle orders within a task layer, among notes regardless of layer and priority, and within done after tasks",
			tasks: []boardengine.Task{
				{ID: 1, Handle: "T3", Slug: "t3", Kind: boardengine.KindTask},
				{ID: 2, Handle: "T10", Slug: "t10", Kind: boardengine.KindTask},
				{ID: 3, Handle: "T1", Slug: "t1-after", Kind: boardengine.KindTask, DependsOn: []string{"t10"}},
				{ID: 4, Handle: "E2", Slug: "e2", Kind: boardengine.KindNote, Priority: boardengine.PriorityHigh},
				{ID: 5, Handle: "B5", Slug: "b5-isolated", Kind: boardengine.KindNote, Isolated: true, Priority: boardengine.PriorityLow},
				{ID: 6, Handle: "E1", Slug: "e1", Kind: boardengine.KindNote},
				{ID: 7, Handle: "B1", Slug: "b1-done", Kind: boardengine.KindNote, Status: stringPtr("done")},
				{ID: 8, Handle: "T9", Slug: "t9-done", Kind: boardengine.KindTask, Status: stringPtr("done")},
			},
			check: func(t *testing.T, result []boardengine.TaskWithLayer) {
				var got []string
				for _, r := range result {
					got = append(got, r.Slug)
				}
				want := []string{"t3", "t10", "t1-after", "b5-isolated", "e1", "e2", "t9-done", "b1-done"}
				if strings.Join(got, ",") != strings.Join(want, ",") {
					t.Errorf("RenderOrder() order = %v, want %v", got, want)
				}
			},
		},
		{
			name: "open projects sort by handle between open tasks and open notes, and a done project between done tasks and done notes",
			tasks: []boardengine.Task{
				{ID: 1, Handle: "B1", Slug: "done-note", Kind: boardengine.KindNote, Status: stringPtr("done")},
				{ID: 2, Handle: "P2", Slug: "p2", Kind: boardengine.KindProject},
				{ID: 3, Handle: "B2", Slug: "note", Kind: boardengine.KindNote},
				{ID: 4, Handle: "P1", Slug: "p1", Kind: boardengine.KindProject, Beam: true, Status: stringPtr(boardengine.RunStatus("running", "Webster"))},
				{ID: 5, Handle: "P3", Slug: "done-project", Kind: boardengine.KindProject, Status: stringPtr("done")},
				{ID: 6, Handle: "T1", Slug: "task", Kind: boardengine.KindTask},
				{ID: 7, Handle: "T2", Slug: "done-task", Kind: boardengine.KindTask, Status: stringPtr("done")},
			},
			check: func(t *testing.T, result []boardengine.TaskWithLayer) {
				var got []string
				for _, r := range result {
					got = append(got, r.Slug)
				}
				want := []string{"task", "p1", "p2", "note", "done-task", "done-project", "done-note"}
				if strings.Join(got, ",") != strings.Join(want, ",") {
					t.Errorf("RenderOrder() order = %v, want %v", got, want)
				}
			},
		},
		{
			name: "tasks within bucket sorted by ID",
			tasks: []boardengine.Task{
				{ID: 3, Slug: "c", Title: "Task C", DependsOn: []string{}},
				{ID: 1, Slug: "a", Title: "Task A", DependsOn: []string{}},
				{ID: 2, Slug: "b", Title: "Task B", DependsOn: []string{}},
			},
			check: func(t *testing.T, result []boardengine.TaskWithLayer) {
				if len(result) != 3 {
					t.Fatalf("RenderOrder() got %d tasks, want 3", len(result))
				}
				// All three are Ready, so only the ID orders them.
				for i, id := range []int{1, 2, 3} {
					if result[i].ID != id {
						t.Errorf("RenderOrder() position %d got ID %d, want %d", i, result[i].ID, id)
					}
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := boardengine.RenderOrder(tt.tasks, boardengine.ForeignRecord{})
			if err != nil {
				t.Fatalf("RenderOrder() error = %v", err)
			}
			tt.check(t, result)
		})
	}
}

func stringPtr(s string) *string {
	return &s
}
