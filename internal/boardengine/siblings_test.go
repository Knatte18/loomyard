// siblings_test.go — the sibling check of a depends_on write (siblings.go), driven through the Board facade.

package boardengine_test

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// siblingEntry returns the upsert fields of a task carrying the type label bug and the given module labels,
// with extra overriding any field of the same name.
func siblingEntry(slug string, moduleLabels []string, extra map[string]any) map[string]any {
	fields := map[string]any{
		"slug": slug, "title": slug, "kind": "task",
		"labels": append([]string{"bug"}, moduleLabels...),
	}
	maps.Copy(fields, extra)
	return fields
}

// onLabels returns the sibling of a pair judged on module labels because neither task has paths.
func onLabels(task, sibling string, deps, labels []string) boardengine.Sibling {
	return boardengine.Sibling{Task: task, Sibling: sibling, Deps: deps, Labels: labels, Unpathed: []string{task, sibling}}
}

func TestWriteSiblings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	board := []string{"board"}
	waitsOnD := map[string]any{"depends_on": []string{"D"}}
	running := "running · Weave"
	pair := onLabels("X", "Y", []string{"D"}, board)
	touching := func(extra map[string]any, paths ...string) map[string]any {
		fields := map[string]any{"touches": paths}
		maps.Copy(fields, extra)
		return fields
	}

	setDeps := func(selector string, deps ...string) func(b *boardengine.Board) ([]boardengine.Sibling, error) {
		return func(b *boardengine.Board) ([]boardengine.Sibling, error) {
			report, err := b.SetDeps(selector, deps)
			return report.Siblings, err
		}
	}
	upsert := func(fields map[string]any) func(b *boardengine.Board) ([]boardengine.Sibling, error) {
		return func(b *boardengine.Board) ([]boardengine.Sibling, error) {
			result, err := b.UpsertTaskReporting(fields)
			return result.Siblings, err
		}
	}
	merge := func(remove []string, fields map[string]any, status *boardengine.MergeStatusUpdate) func(b *boardengine.Board) ([]boardengine.Sibling, error) {
		return func(b *boardengine.Board) ([]boardengine.Sibling, error) {
			_, report, err := b.MergeTasks(remove, fields, status)
			return report.Siblings, err
		}
	}

	promote := func(selector string, deps ...string) func(b *boardengine.Board) ([]boardengine.Sibling, error) {
		return func(b *boardengine.Board) ([]boardengine.Sibling, error) {
			result, err := b.PromoteTo(selector, "", "", deps)
			return result.Siblings, err
		}
	}

	rows := []struct {
		name string
		seed []map[string]any
		// runPaths maps a slug to the paths its started run reads.
		runPaths map[string][]string
		act      func(b *boardengine.Board) ([]boardengine.Sibling, error)
		want     []boardengine.Sibling
		// stored maps a slug to the depends_on the board must hold after a successful write.
		stored map[string][]string
		// refused expects a non-nil error and no siblings; refusedWith, when set, must also match through errors.Is.
		refused     bool
		refusedWith error
	}{
		{
			name: "set-deps adding a dependency an open sibling waits on",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("X", board, nil), siblingEntry("Y", board, waitsOnD)},
			act:  setDeps("X", "D"), want: []boardengine.Sibling{pair}, stored: map[string][]string{"X": {"D"}},
		},
		{
			name: "upsert adding a dependency an open sibling waits on",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("X", board, nil), siblingEntry("Y", board, waitsOnD)},
			act:  upsert(map[string]any{"slug": "X", "depends_on": []string{"D"}}), want: []boardengine.Sibling{pair},
		},
		{
			name: "merge upserting a dependency an open sibling waits on",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("X", board, nil), siblingEntry("Y", board, waitsOnD)},
			act:  merge(nil, map[string]any{"slug": "X", "depends_on": []string{"D"}}, nil), want: []boardengine.Sibling{pair},
		},
		{
			name: "promote of a note giving a dependency an open sibling waits on",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("X", board, map[string]any{"kind": "note"}), siblingEntry("Y", board, waitsOnD)},
			act:  promote("X", "D"), want: []boardengine.Sibling{pair}, stored: map[string][]string{"X": {"D"}},
		},
		{
			name: "promote of a note keeping a dependency an open sibling waits on",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("X", board, map[string]any{"kind": "note", "depends_on": []string{"D"}}), siblingEntry("Y", board, waitsOnD)},
			act:  promote("X"), want: []boardengine.Sibling{pair}, stored: map[string][]string{"X": {"D"}},
		},
		{
			name: "a note waiting on the dependency is no sibling",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("X", board, nil), siblingEntry("Y", board, map[string]any{"kind": "note", "depends_on": []string{"D"}})},
			act:  setDeps("X", "D"),
		},
		{
			name: "two siblings come in board order",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("X", board, nil), siblingEntry("Y1", board, waitsOnD), siblingEntry("Y2", board, waitsOnD)},
			act:  setDeps("X", "D"),
			want: []boardengine.Sibling{onLabels("X", "Y1", []string{"D"}, board), onLabels("X", "Y2", []string{"D"}, board)},
		},
		{
			name: "touches one under the other make siblings on the narrower path whatever the labels",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("X", nil, touching(nil, "internal/board")), siblingEntry("Y", []string{"cli"}, touching(waitsOnD, "docs", "internal/board/siblings.go"))},
			act:  setDeps("X", "D"),
			want: []boardengine.Sibling{{Task: "X", Sibling: "Y", Deps: []string{"D"}, Paths: []string{"internal/board/siblings.go"}}},
		},
		{
			name: "touches apart make no sibling though a module label is shared",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("X", board, touching(nil, "internal/board")), siblingEntry("Y", board, touching(waitsOnD, "internal/boardcli"))},
			act:  setDeps("X", "D"),
		},
		{
			name: "one side without touches falls back to the shared module label",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("X", board, touching(nil, "internal/board")), siblingEntry("Y", board, waitsOnD)},
			act:  setDeps("X", "D"),
			want: []boardengine.Sibling{{Task: "X", Sibling: "Y", Deps: []string{"D"}, Labels: board, Unpathed: []string{"Y"}}},
		},
		{
			name: "a started run's paths stand over its touches",
			seed: []map[string]any{
				siblingEntry("D", nil, nil), siblingEntry("X", board, touching(nil, "internal/board")),
				siblingEntry("Y", board, touching(map[string]any{"depends_on": []string{"D"}, "status": running}, "internal/board")),
			},
			runPaths: map[string][]string{"Y": {"internal/boardcli/cli.go"}},
			act:      setDeps("X", "D"),
		},
		{
			name: "a started run that reads no paths keeps its touches",
			seed: []map[string]any{
				siblingEntry("D", nil, nil), siblingEntry("X", board, touching(nil, "internal/board")),
				siblingEntry("Y", board, touching(map[string]any{"depends_on": []string{"D"}, "status": running}, "internal/board")),
			},
			act:  setDeps("X", "D"),
			want: []boardengine.Sibling{{Task: "X", Sibling: "Y", Deps: []string{"D"}, Paths: []string{"internal/board"}}},
		},
		{
			name: "only the type label shared",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("X", nil, nil), siblingEntry("Y", nil, waitsOnD)},
			act:  setDeps("X", "D"),
		},
		{
			name: "sibling done",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("X", board, nil), siblingEntry("Y", board, map[string]any{"depends_on": []string{"D"}, "status": "done"})},
			act:  setDeps("X", "D"),
		},
		{
			name: "sibling abandoned",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("X", board, nil), siblingEntry("Y", board, map[string]any{"depends_on": []string{"D"}, "status": "abandoned"})},
			act:  setDeps("X", "D"),
		},
		{
			name: "sibling running",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("X", board, nil), siblingEntry("Y", board, map[string]any{"depends_on": []string{"D"}, "status": running})},
			act:  setDeps("X", "D"), want: []boardengine.Sibling{pair},
		},
		{
			name: "written task done",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("X", board, nil), siblingEntry("Y", board, waitsOnD)},
			act:  upsert(map[string]any{"slug": "X", "depends_on": []string{"D"}, "status": "done"}),
		},
		{
			name: "dependency done",
			seed: []map[string]any{siblingEntry("D", nil, map[string]any{"status": "done"}), siblingEntry("X", board, nil), siblingEntry("Y", board, waitsOnD)},
			act:  setDeps("X", "D"),
		},
		{
			name: "no other task waits on the dependency",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("X", board, nil)},
			act:  setDeps("X", "D"),
		},
		{
			name: "dependency already held and a new one nobody else waits on",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("E", nil, nil), siblingEntry("X", board, waitsOnD), siblingEntry("Y", board, waitsOnD)},
			act:  setDeps("X", "D", "E"),
		},
		{
			name: "only the newly added dependency is reported",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("E", nil, nil), siblingEntry("X", board, waitsOnD), siblingEntry("Y", board, map[string]any{"depends_on": []string{"D", "E"}})},
			act:  setDeps("X", "D", "E"), want: []boardengine.Sibling{onLabels("X", "Y", []string{"E"}, board)},
		},
		{
			name: "upsert without depends_on adding the shared label",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("X", nil, waitsOnD), siblingEntry("Y", board, waitsOnD)},
			act:  upsert(map[string]any{"slug": "X", "labels": []string{"bug", "board"}}),
		},
		{
			name: "cleared dependency list",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("X", board, waitsOnD), siblingEntry("Y", board, waitsOnD)},
			act:  setDeps("X"),
		},
		{
			name: "labels as the write left them",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("X", board, nil), siblingEntry("Y", []string{"cli"}, waitsOnD)},
			act:  upsert(map[string]any{"slug": "X", "depends_on": []string{"D"}, "labels": []string{"bug", "cli"}}),
			want: []boardengine.Sibling{onLabels("X", "Y", []string{"D"}, []string{"cli"})},
		},
		{
			name: "batch reports a pair once with both sides' dependencies",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("E", nil, nil), siblingEntry("X", board, nil), siblingEntry("Z", board, map[string]any{"depends_on": []string{"E"}})},
			act: func(b *boardengine.Board) ([]boardengine.Sibling, error) {
				report, err := b.UpsertTasksBatch([]map[string]any{
					{"slug": "X", "depends_on": []string{"D", "E"}},
					{"slug": "Z", "depends_on": []string{"E", "D"}},
				})
				return report.Siblings, err
			},
			want: []boardengine.Sibling{onLabels("X", "Z", []string{"D", "E"}, board)},
		},
		{
			name: "merge whose set_status marks the written task done",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("X", board, nil), siblingEntry("Y", board, waitsOnD)},
			act:  merge(nil, map[string]any{"slug": "X", "depends_on": []string{"D"}}, &boardengine.MergeStatusUpdate{Selector: "X", Status: strPtr("done")}),
		},
		{
			name: "merge removing the sibling",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("X", board, nil), siblingEntry("Y", board, waitsOnD)},
			act:  merge([]string{"Y"}, map[string]any{"slug": "X", "depends_on": []string{"D"}}, nil),
		},
		{
			name: "merge folding an entry that already waited on the dependency",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("A", board, waitsOnD), siblingEntry("C", board, waitsOnD)},
			act:  merge([]string{"A"}, siblingEntry("B", board, waitsOnD), nil),
		},
		{
			name: "dependency listed twice",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("X", board, nil), siblingEntry("Y", board, waitsOnD)},
			act:  setDeps("X", "D", "D"), want: []boardengine.Sibling{pair},
		},
		{
			name: "a dependency on a project whose member an open sibling waits on",
			seed: []map[string]any{siblingEntry("P", nil, map[string]any{"kind": "project"}), siblingEntry("M", nil, map[string]any{"project": "P"}), siblingEntry("X", board, nil), siblingEntry("Y", board, map[string]any{"depends_on": []string{"M"}})},
			act:  setDeps("X", "P"), want: []boardengine.Sibling{onLabels("X", "Y", []string{"P"}, board)},
		},
		{
			name: "a dependency on a member of a project an open sibling waits on",
			seed: []map[string]any{siblingEntry("P", nil, map[string]any{"kind": "project"}), siblingEntry("M", nil, map[string]any{"project": "P"}), siblingEntry("X", board, nil), siblingEntry("Y", board, map[string]any{"depends_on": []string{"P"}})},
			act:  setDeps("X", "M"), want: []boardengine.Sibling{onLabels("X", "Y", []string{"M"}, board)},
		},
		{
			name: "a dependency on a project whose member a sibling waits on is done",
			seed: []map[string]any{siblingEntry("P", nil, map[string]any{"kind": "project"}), siblingEntry("M", nil, map[string]any{"project": "P", "status": "done"}), siblingEntry("O", nil, map[string]any{"project": "P"}), siblingEntry("X", board, nil), siblingEntry("Y", board, map[string]any{"depends_on": []string{"M"}})},
			act:  setDeps("X", "P"),
		},
		{
			name: "a dependency on a project whose every member is done is met and not added",
			seed: []map[string]any{siblingEntry("P", nil, map[string]any{"kind": "project"}), siblingEntry("M", nil, map[string]any{"project": "P", "status": "done"}), siblingEntry("X", board, nil), siblingEntry("Y", board, map[string]any{"depends_on": []string{"P"}})},
			act:  setDeps("X", "P"),
		},
		{
			name: "note takes a dependency and makes no sibling",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("Y", board, waitsOnD), siblingEntry("N", board, map[string]any{"kind": "note"})},
			act:  setDeps("N", "D"), stored: map[string][]string{"N": {"D"}},
		},
		{
			name: "unknown dependency refused",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("X", board, nil), siblingEntry("Y", board, waitsOnD)},
			act:  setDeps("X", "D", "ghost"), refused: true,
		},
		{
			name: "run-locked task refused after the siblings were computed",
			seed: []map[string]any{siblingEntry("D", nil, nil), siblingEntry("X", board, map[string]any{"status": running}), siblingEntry("Y", board, waitsOnD)},
			act:  setDeps("X", "D"), refused: true, refusedWith: boardengine.ErrRunLocked,
		},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := boardengine.Config{
				Path: t.TempDir(), Readme: "Home.md", DesignPrefix: "proposal-", SkipGit: true,
				Types: testTypes, Labels: []boardengine.Label{{Name: "board"}, {Name: "cli"}},
				RunPaths: func(task boardengine.Task) []string { return tt.runPaths[task.Slug] },
			}
			b := boardengine.New(cfg)
			for _, fields := range tt.seed {
				if _, err := b.UpsertTask(fields); err != nil {
					t.Fatalf("seed %v: %v", fields["slug"], err)
				}
			}

			got, err := tt.act(b)
			if tt.refused {
				if err == nil {
					t.Fatalf("write err = nil; want a refusal")
				}
				if tt.refusedWith != nil && !errors.Is(err, tt.refusedWith) {
					t.Errorf("write err = %v; want errors.Is %v", err, tt.refusedWith)
				}
				if got != nil {
					t.Errorf("refused write siblings = %+v; want none", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("write: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("siblings = %+v; want %+v", got, tt.want)
			}
			for slug, want := range tt.stored {
				task, found, err := b.GetTask(slug)
				if err != nil || !found {
					t.Fatalf("GetTask(%q) = found %v, err %v", slug, found, err)
				}
				if !slices.Equal(task.DependsOn, want) {
					t.Errorf("%s depends_on = %v; want %v", slug, task.DependsOn, want)
				}
			}
		})
	}
}

func TestTouchesAndLooseLinks(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	configOver := func(boardPath string) boardengine.Config {
		return boardengine.Config{Path: boardPath, Readme: "Home.md", DesignPrefix: "proposal-", SkipGit: true, Types: testTypes}
	}

	t.Run("StoredForm", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name    string
			fields  map[string]any
			want    []string
			refused bool
		}{
			{"CleanedOnceInOrder", siblingEntry("X", nil, map[string]any{"touches": []string{" internal/board/ ", "./docs", "internal/board"}}), []string{"internal/board", "docs"}, false},
			{"EmptyListStoresNone", siblingEntry("X", nil, map[string]any{"touches": []string{}}), nil, false},
			{"AbsoluteRefused", siblingEntry("X", nil, map[string]any{"touches": []string{"/etc"}}), nil, true},
			{"ClimbingRefused", siblingEntry("X", nil, map[string]any{"touches": []string{"internal/../../x"}}), nil, true},
			{"BackslashRefused", siblingEntry("X", nil, map[string]any{"touches": []string{`internal\board`}}), nil, true},
			{"EmptyPathRefused", siblingEntry("X", nil, map[string]any{"touches": []string{" "}}), nil, true},
			{"ProjectRefused", map[string]any{"slug": "P", "title": "P", "kind": "project", "labels": []string{"bug"}, "touches": []string{"internal/board"}}, nil, true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				task, err := boardengine.New(configOver(t.TempDir())).UpsertTask(tt.fields)
				if tt.refused {
					if err == nil {
						t.Errorf("UpsertTask(%v) err = nil; want a refusal", tt.fields)
					}
					return
				}
				if err != nil {
					t.Fatalf("UpsertTask(%v): %v", tt.fields, err)
				}
				if !reflect.DeepEqual(task.Touches, tt.want) {
					t.Errorf("touches = %#v; want %#v", task.Touches, tt.want)
				}
			})
		}
	})

	t.Run("LooseLinks", func(t *testing.T) {
		t.Parallel()
		running := "running · Darn-Write"
		config := configOver(t.TempDir())
		config.RunPaths = func(task boardengine.Task) []string {
			return map[string][]string{"ran": {"lymnet/farm/serve.go"}}[task.Slug]
		}
		config.IsFile = func(path string) bool { return path == "LICENSE" }
		b := boardengine.New(config)
		for _, fields := range []map[string]any{
			siblingEntry("base", nil, map[string]any{"touches": []string{"internal/board"}}),
			siblingEntry("script", nil, map[string]any{"touches": []string{"scripts"}}),
			siblingEntry("ran", nil, map[string]any{"touches": []string{"internal/board"}, "status": running, "depends_on": []string{"script"}}),
			siblingEntry("unpathed", nil, nil),
			siblingEntry("finished", nil, map[string]any{"touches": []string{"cmd"}, "status": "done"}),
			siblingEntry("apart", nil, map[string]any{"touches": []string{"cmd/lym"}, "depends_on": []string{"base", "ran", "unpathed", "finished"}}),
			siblingEntry("under", nil, map[string]any{"touches": []string{"internal/board/x.go"}, "depends_on": []string{"base"}}),
			// filed names the file under names, and waits on base only through under.
			siblingEntry("filed", nil, map[string]any{"touches": []string{"internal/board/x.go"}, "depends_on": []string{"under"}}),
			siblingEntry("lone", nil, map[string]any{"touches": []string{"internal/board/y.go"}, "depends_on": []string{"base"}}),
			// top shares a path with base, and only the two waits through mid order them.
			siblingEntry("mid", nil, map[string]any{"touches": []string{"docs"}, "depends_on": []string{"base"}}),
			siblingEntry("top", nil, map[string]any{"touches": []string{"internal/board"}, "depends_on": []string{"mid"}}),
			// The two share a file whose name has no extension.
			siblingEntry("licensed", nil, map[string]any{"touches": []string{"LICENSE"}}),
			siblingEntry("relicensed", nil, map[string]any{"touches": []string{"LICENSE"}, "depends_on": []string{"licensed"}}),
		} {
			if _, err := b.UpsertTask(fields); err != nil {
				t.Fatalf("seed %v: %v", fields["slug"], err)
			}
		}
		got, err := b.LooseLinks()
		if err != nil {
			t.Fatalf("LooseLinks: %v", err)
		}
		want := []boardengine.LooseLink{
			{Task: "ran", Dependency: "script", TaskPaths: []string{"lymnet/farm/serve.go"}, DependencyPaths: []string{"scripts"}},
			{Task: "apart", Dependency: "base", TaskPaths: []string{"cmd/lym"}, DependencyPaths: []string{"internal/board"}},
			{Task: "apart", Dependency: "ran", TaskPaths: []string{"cmd/lym"}, DependencyPaths: []string{"lymnet/farm/serve.go"}},
			{Task: "under", Dependency: "base", TaskPaths: []string{"internal/board/x.go"}, DependencyPaths: []string{"internal/board"}, ByDirectory: true},
			{Task: "lone", Dependency: "base", TaskPaths: []string{"internal/board/y.go"}, DependencyPaths: []string{"internal/board"}, ByDirectory: true},
			{Task: "mid", Dependency: "base", TaskPaths: []string{"docs"}, DependencyPaths: []string{"internal/board"}},
			{Task: "top", Dependency: "mid", TaskPaths: []string{"internal/board"}, DependencyPaths: []string{"docs"}},
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("LooseLinks() = %+v; want %+v", got, want)
		}

		// Neither the running task's wait nor one that alone orders base with top or with filed may be dropped.
		candidates := func() map[string]string {
			t.Helper()
			listed, err := b.CandidateWaits("")
			if err != nil {
				t.Fatalf("CandidateWaits: %v", err)
			}
			fingerprints := map[string]string{}
			for _, wait := range listed {
				fingerprints[wait.Task+" on "+wait.Dependency] = wait.Fingerprint
			}
			return fingerprints
		}
		first := candidates()
		if keys := slices.Sorted(maps.Keys(first)); !slices.Equal(keys, []string{"apart on base", "apart on ran", "lone on base"}) {
			t.Fatalf("CandidateWaits() = %v; want the waits of apart on base and on ran, and of lone on base", keys)
		}

		config.StrandName = "ly:board-tidy"
		tidy := boardengine.New(config)
		for _, write := range []struct {
			task    string
			deps    []string
			refused bool
		}{
			{"ran", nil, true},
			{"mid", nil, true},
			{"under", nil, true},
			{"filed", nil, true},
			{"lone", nil, false},
			{"relicensed", nil, true},
			{"apart", []string{"base", "ran", "finished"}, true},
			{"apart", []string{"base", "ran", "unpathed", "finished", "script"}, true},
			{"apart", []string{"ran", "unpathed", "finished"}, false},
		} {
			if _, err := tidy.SetDeps(write.task, write.deps); (err != nil) != write.refused {
				t.Errorf("the tidy's SetDeps(%s, %v) = %v; want refused %t", write.task, write.deps, err, write.refused)
			}
		}
		// Removing mid would take away the only order of base and top.
		if err := tidy.RemoveTask("mid"); err == nil {
			t.Error("the tidy's RemoveTask(mid) = nil; want a refusal")
		}
		// A drop leaves the waiting task's other wait as it was judged, and an edit of either task does not.
		if after := candidates(); len(after) != 1 || after["apart on ran"] != first["apart on ran"] {
			t.Errorf("CandidateWaits() after the drop = %v; want apart on ran alone, with its fingerprint %q", after, first["apart on ran"])
		}
		if _, err := b.UpsertTask(map[string]any{"slug": "apart", "body": "edited"}); err != nil {
			t.Fatalf("edit apart: %v", err)
		}
		if after := candidates(); after["apart on ran"] == first["apart on ran"] {
			t.Error("the fingerprint of apart on ran stands after an edit of apart; want it changed")
		}

		// top is ordered after base only through the project whose member mid is.
		config.Path, config.StrandName = t.TempDir(), ""
		seed := boardengine.New(config)
		for _, fields := range []map[string]any{
			siblingEntry("base", nil, map[string]any{"touches": []string{"internal/board"}}),
			siblingEntry("P", nil, map[string]any{"kind": "project"}),
			siblingEntry("mid", nil, map[string]any{"project": "P", "depends_on": []string{"base"}}),
			siblingEntry("top", nil, map[string]any{"touches": []string{"internal/board"}, "depends_on": []string{"P"}}),
		} {
			if _, err := seed.UpsertTask(fields); err != nil {
				t.Fatalf("seed %v: %v", fields["slug"], err)
			}
		}
		config.StrandName = "ly:board-tidy"
		if err := boardengine.New(config).RemoveTask("mid"); err == nil {
			t.Error("the tidy's RemoveTask(mid) of a project's member = nil; want a refusal")
		}
	})
}
