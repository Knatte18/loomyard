// cli_test.go tests the board CLI's subcommands in a git repository: JSON envelope, exit code and each verb's result.
// It spawns git, so it is integration-tagged per the Test Tier Purity Invariant.
// Spawn-free CLI tests live in cli_unit_test.go.

package boardcli_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// defaultHubBoardConfig is the hub board.yaml every step starts from.
const defaultHubBoardConfig = "readme: Home.md\ndesign_prefix: proposal-\n"

// seedCwd creates a temp directory, seeds the default hub board.yaml, and initialises a git repo there.
// It changes into the directory and returns its path.
// The board data dir is the Bolt checkout under the hub, which is the directory's parent.
func seedCwd(t *testing.T) string {
	t.Helper()

	cwd := t.TempDir()

	// Without --board-path, a verb that reads or writes the board runs only inside a git repository.
	if out, err := exec.Command("git", "-C", cwd, "init").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}

	seedHubBoardConfig(t, filepath.Dir(cwd), defaultHubBoardConfig)

	t.Chdir(cwd)
	return cwd
}

// seedHubBoardConfig writes content as the board.yaml in the hub's board dir, the only board config that counts.
// It also writes the default fabric.yaml beside it, which a write needs for its slug rule.
func seedHubBoardConfig(t *testing.T, hub, content string) {
	t.Helper()
	boardDir := fabriclayout.BoardDir(hub)
	if err := os.MkdirAll(configengine.ConfigDir(boardDir), 0o755); err != nil {
		t.Fatalf("failed to create hub board config dir: %v", err)
	}
	if err := os.WriteFile(configengine.ConfigFile(boardDir, "board"), []byte(content), 0o644); err != nil {
		t.Fatalf("failed to write hub board.yaml: %v", err)
	}
	if err := os.WriteFile(configengine.ConfigFile(boardDir, "fabric"), []byte(fabricengine.ConfigTemplate()), 0o644); err != nil {
		t.Fatalf("failed to write hub fabric.yaml: %v", err)
	}
}

// seedBoardFile writes body as the board.json in the board dir of the hub above cwd, creating the directory.
func seedBoardFile(t *testing.T, cwd, body string) {
	t.Helper()
	boardDir := fabriclayout.BoardDir(filepath.Dir(cwd))
	if err := os.MkdirAll(boardDir, 0o755); err != nil {
		t.Fatalf("create board dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(boardDir, "board.json"), []byte(body), 0o644); err != nil {
		t.Fatalf("write board.json: %v", err)
	}
}

// cliFixture is the one seeded repository the steps share.
type cliFixture struct {
	cwd string
}

// reset empties the fixture's board and restores the default hub board.yaml.
// It also drops any worktree copy of the board config, and returns the cwd.
func (f *cliFixture) reset(t *testing.T) string {
	t.Helper()
	hub := filepath.Dir(f.cwd)
	if err := os.RemoveAll(fabriclayout.BoardDir(hub)); err != nil {
		t.Fatalf("remove hub board dir: %v", err)
	}
	if err := os.RemoveAll(configengine.ConfigDir(f.cwd)); err != nil {
		t.Fatalf("remove worktree board config: %v", err)
	}
	seedHubBoardConfig(t, hub, defaultHubBoardConfig)
	return f.cwd
}

func TestCLI(t *testing.T) {
	// Neither this test nor a step calls t.Parallel,
	// because t.Setenv, t.Chdir and a swap of os.Stdin are process-global state.
	tiergate.Require(t, 1)
	t.Setenv("BOARD_SKIP_GIT", "1")
	fixture := &cliFixture{cwd: seedCwd(t)}

	// Each step starts from an empty board with the default board.yaml, so a step relies on no earlier step's state;
	// the fixed order only lets a failing step stop the run.
	steps := []struct {
		name string
		run  func(t *testing.T, f *cliFixture)
	}{
		{"Contract", stepContract},
		{"StrictPayloadShapes", stepStrictPayloadShapes},
		{"LookupContract", stepLookupContract},
		{"LoadsHubBoardConfig", stepLoadsHubBoardConfig},
		{"BoardPathResolution", stepBoardPathResolution},
		{"Promote", stepPromote},
		{"Promote_Refusals", stepPromote_Refusals},
		{"Queue", stepQueue},
		{"Raddle", stepRaddle},
		{"Dossier", stepDossier},
		{"TaskSessionFilesNotesOnly", stepTaskSessionFilesNotesOnly},
		{"Rename", stepRename},
		{"Prune", stepPrune},
		{"Find", stepFind},
		{"ListAndFindLabelFilter", stepListAndFindLabelFilter},
		{"Find_NoArgumentRefused", stepFind_NoArgumentRefused},
		{"ListAndFindText", stepListAndFindText},
		{"ListShowsASketch", stepListShowsASketch},
		{"Owners", stepOwners},
		{"FrontTask", stepFrontTask},
		{"RemoveCommandParses", stepRemoveCommandParses},
		{"UpsertBodyFile", stepUpsertBodyFile},
		{"MergeBodyFile", stepMergeBodyFile},
		{"GetBody", stepGetBody},
		{"GetBodyRoundTrip", stepGetBodyRoundTrip},
		{"GetRecord", stepGetRecord},
		{"UpsertRecordFile", stepUpsertRecordFile},
		{"UpsertAndPromoteWarnOnChangedSketchBody", stepUpsertAndPromoteWarnOnChangedSketchBody},
		{"LabelsMapShapedPrintsFileOrderWithDescriptions", stepLabelsMapShapedPrintsFileOrderWithDescriptions},
		{"LabelsListShapedPrintsNamesWithEmptyDescriptions", stepLabelsListShapedPrintsNamesWithEmptyDescriptions},
		{"RunSettings", stepRunSettings},
		{"Account", stepAccount},
		{"ProjectRunSettings", stepProjectRunSettings},
		{"Profiles", stepProfiles},
		{"SiblingWarning", stepSiblingWarning},
		{"RenderFailureWarning", stepRenderFailureWarning},
		{"Projects", stepProjects},
		{"ProjectMembers", stepProjectMembers},
		{"ProjectRelease", stepProjectRelease},
		{"ProjectGoal", stepProjectGoal},
	}
	for _, step := range steps {
		if !t.Run(step.name, func(t *testing.T) {
			fixture.reset(t)
			step.run(t, fixture)
		}) {
			return
		}
	}
}

// stepSiblingWarning tests the sibling warning in the success envelope's notice:
// each write verb that sets depends_on names the sibling, the dependency and the shared paths or label,
// and a write without a sibling prints no notice.
// It also tests that `deps audit` lists a link whose two tasks name no file in common.
// It marks one that rests on a directory alone.
func stepSiblingWarning(t *testing.T, f *cliFixture) {
	seed := func(t *testing.T, extra ...string) {
		t.Helper()
		f.reset(t)
		seedHubBoardConfig(t, filepath.Dir(f.cwd), "readme: Home.md\ndesign_prefix: proposal-\ntypes:\n  bug: Something broken\nlabels:\n  board: The task board\n")
		mustUpsertBatch(t, append([]string{
			`{"slug":"shared-dep","title":"shared-dep","kind":"task","labels":["bug"]}`,
			`{"slug":"left-task","title":"left-task","kind":"task","labels":["bug","board"]}`,
			`{"slug":"right-task","title":"right-task","kind":"task","labels":["bug","board"],"depends_on":["shared-dep"]}`,
		}, extra...)...)
	}
	wantSibling := func(t *testing.T, result map[string]any) {
		t.Helper()
		notice, _ := result["notice"].(string)
		for _, want := range []string{"left-task", "right-task", "shared-dep", "board", "touches"} {
			if !strings.Contains(notice, want) {
				t.Errorf("notice = %q; want it to contain %q", notice, want)
			}
		}
	}

	t.Run("set-deps names the sibling and stores the dependency", func(t *testing.T) {
		seed(t)
		wantSibling(t, runJSON(t, 0, "set-deps", `{"slug":"left-task","depends_on":["shared-dep"]}`))
		task, _ := runJSON(t, 0, "get", `{"slug":"left-task"}`)["task"].(map[string]any)
		if deps, _ := task["depends_on"].([]any); len(deps) != 1 || deps[0] != "shared-dep" {
			t.Errorf("stored depends_on = %v; want [shared-dep]", task["depends_on"])
		}
	})
	t.Run("upsert names the sibling", func(t *testing.T) {
		seed(t)
		wantSibling(t, runJSON(t, 0, "upsert", `{"slug":"left-task","depends_on":["shared-dep"]}`))
	})
	t.Run("upsert-batch names the sibling", func(t *testing.T) {
		seed(t)
		wantSibling(t, runJSON(t, 0, "upsert-batch", `{"tasks":[{"slug":"left-task","depends_on":["shared-dep"]}]}`))
	})
	t.Run("merge names the sibling", func(t *testing.T) {
		seed(t)
		wantSibling(t, runJSON(t, 0, "merge", `{"upsert":{"slug":"left-task","depends_on":["shared-dep"]}}`))
	})
	t.Run("promote names the sibling", func(t *testing.T) {
		seed(t, `{"slug":"idea-note","title":"Idea","kind":"note","labels":["bug","board"]}`)
		notice, _ := runJSON(t, 0, "promote", `{"slug":"idea-note","depends_on":["shared-dep"]}`)["notice"].(string)
		want := `"idea-note" now waits on shared-dep, which "right-task" also waits on, and the two share module labels board, but "idea-note" and "right-task" record no touches: set touches with "lym board upsert" and judge the pair by paths, rather than chain on the label alone`
		if notice != want {
			t.Errorf("notice = %q; want %q", notice, want)
		}
	})
	t.Run("touches one under the other ask for a chain", func(t *testing.T) {
		seed(t, `{"slug":"left-task","touches":["internal/board"]}`, `{"slug":"right-task","touches":["internal/board/siblings.go"]}`)
		notice, _ := runJSON(t, 0, "set-deps", `{"slug":"left-task","depends_on":["shared-dep"]}`)["notice"].(string)
		want := `"left-task" now waits on shared-dep, which "right-task" also waits on, and the two are expected to change internal/board/siblings.go: chain one after the other with "lym board set-deps"`
		if notice != want {
			t.Errorf("notice = %q; want %q", notice, want)
		}
	})
	t.Run("deps audit lists a link whose tasks name no file in common", func(t *testing.T) {
		seed(t, `{"slug":"shared-dep","touches":["internal/board"]}`, `{"slug":"left-task","touches":["cmd/lym"],"depends_on":["shared-dep"]}`, `{"slug":"right-task","touches":["internal/board/a.go"]}`)
		links, _ := runJSON(t, 0, "deps", "audit")["links"].([]any)
		want := []any{
			map[string]any{"task": "left-task", "dependency": "shared-dep", "task_paths": []any{"cmd/lym"}, "dependency_paths": []any{"internal/board"}},
			map[string]any{"task": "right-task", "dependency": "shared-dep", "task_paths": []any{"internal/board/a.go"}, "dependency_paths": []any{"internal/board"}, "by_directory": true},
		}
		if !reflect.DeepEqual(links, want) {
			t.Errorf("deps audit links = %v; want %v", links, want)
		}
	})
	t.Run("two siblings are two lines", func(t *testing.T) {
		seed(t, `{"slug":"third-task","title":"third-task","kind":"task","labels":["bug","board"],"depends_on":["shared-dep"]}`)
		notice, _ := runJSON(t, 0, "set-deps", `{"slug":"left-task","depends_on":["shared-dep"]}`)["notice"].(string)
		lines := strings.Split(notice, "\n")
		if len(lines) != 2 || !strings.Contains(lines[0], `"right-task"`) || !strings.Contains(lines[1], `"third-task"`) {
			t.Errorf("notice = %q; want one line naming right-task and one naming third-task", notice)
		}
	})
	t.Run("no sibling prints no notice", func(t *testing.T) {
		seed(t)
		result := runJSON(t, 0, "set-deps", `{"slug":"left-task","depends_on":[]}`)
		if _, has := result["notice"]; has {
			t.Errorf("envelope = %v; want no notice key", result)
		}
	})
	t.Run("a batch joins the run-settings notice, the sibling line and the line on a directory in touches", func(t *testing.T) {
		seed(t, `{"slug":"rs","title":"RS","kind":"task","labels":["bug"],"status":"running · Discussion-Write"}`)
		// Only the two files under the directory count, not the qualified name, the URL or the file elsewhere.
		result := runJSON(t, 0, "upsert-batch", `{"tasks":[{"slug":"rs","run_settings":{"loom":{"review":{"max_bounces":4}}}},`+
			`{"slug":"left-task","depends_on":["shared-dep"],"touches":["internal/board","docs/a.md"],"body":"internal/board/sub.Open fails in `+
			"`internal/board/open.go:12`"+` and (internal/board/sub/read_test.go). See https://x.io/internal/board/web.html and internal/cli/run.go."}]}`)
		notice, _ := result["notice"].(string)
		broad := `"left-task" lists the directory internal/board in touches, and its body names files inside it: internal/board/open.go, internal/board/sub/read_test.go. `
		if !strings.Contains(notice, "--layer local") || !strings.Contains(notice, `"left-task" now waits on shared-dep`) || !strings.Contains(notice, broad) {
			t.Errorf("notice = %q; want the run-settings line, the sibling line and %q", notice, broad)
		}
		// A later write that changes neither the body nor the touches says nothing more of them.
		if again, _ := runJSON(t, 0, "upsert", `{"slug":"left-task","brief":"b"}`)["notice"].(string); strings.Contains(again, "lists the directory") {
			t.Errorf("notice of an unrelated write = %q; want no line on the directory", again)
		}
	})
}

// stepRenderFailureWarning tests each reporting write verb whose save lands while its board files fail to write.
// The verb exits 0 and carries the render warning, naming `lym board rerender`, under the envelope's "warning".
func stepRenderFailureWarning(t *testing.T, f *cliFixture) {
	mustUpsertBatch(t,
		`{"slug":"shared-dep","title":"shared-dep","kind":"task","labels":["bug"]}`,
		`{"slug":"left-task","title":"left-task","kind":"task","labels":["bug"]}`,
		`{"slug":"idea-note","title":"Idea","kind":"note","labels":["bug"]}`)
	// A directory where the README goes fails the render's file write after the save.
	readme := filepath.Join(fabriclayout.BoardDir(filepath.Dir(f.cwd)), "Home.md")
	if err := os.Remove(readme); err != nil {
		t.Fatalf("remove the rendered README: %v", err)
	}
	if err := os.Mkdir(readme, 0o755); err != nil {
		t.Fatalf("make the README path a directory: %v", err)
	}

	// The verbs run in order on one board whose render always fails, so each finds what the verbs before it saved.
	tests := []struct {
		name    string
		args    []string
		wantKey string
	}{
		{"upsert", []string{"upsert", `{"slug":"left-task","title":"Retitled"}`}, "task"},
		{"upsert-batch", []string{"upsert-batch", `{"tasks":[{"slug":"left-task","title":"Retitled"}]}`}, "count"},
		{"merge", []string{"merge", `{"upsert":{"slug":"left-task","title":"Retitled"}}`}, "task"},
		{"set-deps", []string{"set-deps", `{"slug":"left-task","depends_on":["shared-dep"]}`}, ""},
		{"promote", []string{"promote", `{"slug":"idea-note"}`}, "task"},
		{"set-status", []string{"set-status", `{"slug":"left-task","status":null}`}, ""},
		{"rename", []string{"rename", `{"slug":"left-task","to":"renamed"}`}, "task"},
		{"remove", []string{"remove", `{"slug":"renamed"}`}, ""},
		{"prune", []string{"prune", "--apply"}, "removed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := runJSON(t, 0, tt.args...)
			warning, _ := result["warning"].(string)
			if !strings.Contains(warning, "writing the board files failed") || !strings.Contains(warning, "`lym board rerender`") {
				t.Errorf("%s warning = %q; want the render warning naming `lym board rerender`", tt.name, warning)
			}
			if _, has := result[tt.wantKey]; tt.wantKey != "" && !has {
				t.Errorf("%s envelope = %v; want its %q field beside the warning", tt.name, result, tt.wantKey)
			}
		})
	}
}

// verbCase is one call of a verb on a fresh board, with what it answers and leaves on the board.
type verbCase struct {
	name string
	// given holds the commands that set the board up, each of which must succeed.
	given [][]string
	args  []string
	// wantError is a substring of the verb's refusal; empty means the verb succeeds.
	wantError string
	// check judges the envelope and the board after the verb; nil judges neither.
	check func(t *testing.T, result map[string]any)
}

// runVerbCases runs each of cases as a subtest that starts from an empty board.
func runVerbCases(t *testing.T, f *cliFixture, cases []verbCase) {
	t.Helper()
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			f.reset(t)
			for _, command := range tt.given {
				runJSON(t, 0, command...)
			}
			wantOK, wantExit := true, 0
			if tt.wantError != "" {
				wantOK, wantExit = false, 1
			}

			result := runJSON(t, wantExit, tt.args...)

			if result["ok"] != wantOK {
				t.Fatalf("%v: ok = %v; want %v", tt.args, result["ok"], wantOK)
			}
			if message, _ := result["error"].(string); !strings.Contains(message, tt.wantError) {
				t.Fatalf("%v: error = %q; want one containing %q", tt.args, message, tt.wantError)
			}
			if tt.check != nil {
				tt.check(t, result)
			}
		})
	}
}

// storedEntry returns the entry slug as get prints it, nil when the board holds none.
func storedEntry(t *testing.T, slug string) map[string]any {
	t.Helper()
	entry, _ := runJSON(t, 0, "get", `{"slug":"`+slug+`"}`)["task"].(map[string]any)
	return entry
}

// wantStored returns a check that the entry slug is on the board with value under key.
// A nil value means the key is absent.
func wantStored(slug, key string, value any) func(*testing.T, map[string]any) {
	return func(t *testing.T, _ map[string]any) {
		t.Helper()
		entry := storedEntry(t, slug)
		if got, has := entry[key]; entry == nil || has != (value != nil) || !reflect.DeepEqual(got, value) {
			t.Errorf("stored %s = %v; want its %s to be %v", slug, entry, key, value)
		}
	}
}

// wantGone returns a check that the board holds no entry slug.
func wantGone(slug string) func(*testing.T, map[string]any) {
	return func(t *testing.T, _ map[string]any) {
		t.Helper()
		if entry := storedEntry(t, slug); entry != nil {
			t.Errorf("stored %s = %v; want none", slug, entry)
		}
	}
}

// stepContract tests the computed fields list adds to an entry and the README rerender writes.
// It tests the exit code of removing an entry the board does not hold.
// It also tests the notice of a write that closes an entry the body of an open one names.
func stepContract(t *testing.T, f *cliFixture) {
	// Of the entries that name ask, one is done already and one names only a longer slug.
	asked := [][]string{{"upsert-batch", `{"tasks":[{"slug":"ask","title":"Ask","labels":["bug"]},` +
		`{"slug":"waits","title":"W","labels":["bug"],"body":"Wait for ` + "`ask`" + ` first."},` +
		`{"slug":"over","title":"O","labels":["bug"],"status":"done","body":"See ask."},` +
		`{"slug":"longer","title":"L","labels":["bug"],"body":"See ask-again."},` +
		`{"slug":"builds","title":"B","kind":"task","labels":["bug"],"body":"Build what ask settles."}]}`}}
	namesAsk := func(t *testing.T, result map[string]any) {
		t.Helper()
		want := `"ask" is closed, and the body of each of these open entries still names it: waits, builds. Where a body waits for its answer, write the answer in with "lym board upsert"`
		if result["notice"] != want {
			t.Errorf("notice = %v; want %q", result["notice"], want)
		}
	}
	runVerbCases(t, f, []verbCase{
		{
			name:  "TestCLIListTasks",
			given: [][]string{{"upsert", `{"slug":"foo","title":"Foo task","labels":["bug"]}`}},
			args:  []string{"list"},
			check: func(t *testing.T, result map[string]any) {
				tasks, _ := result["tasks"].([]any)
				if len(tasks) == 0 {
					t.Fatalf("list = %v; want the entry foo", result)
				}
				entry, _ := tasks[0].(map[string]any)
				for _, key := range []string{"layer", "has_proposal"} {
					if _, has := entry[key]; !has {
						t.Errorf("listed entry = %v; want its %q field", entry, key)
					}
				}
			},
		},
		{
			name: "TestCLIRerender",
			args: []string{"rerender"},
			check: func(t *testing.T, _ map[string]any) {
				// The hub is the parent of the git repo at cwd, and the board renders in the Bolt checkout under the hub.
				homePath := filepath.Join(fabriclayout.BoardDir(filepath.Dir(f.cwd)), "Home.md")
				if _, err := os.Stat(homePath); err != nil {
					t.Fatalf("Home.md not created at %q: %v", homePath, err)
				}
			},
		},
		{
			name:      "TestCLIRemoveNonexistentTask",
			args:      []string{"remove", `{"slug":"nonexistent"}`},
			wantError: "not found",
		},
		{name: "set_status_done_names_open_mentions", given: asked, args: []string{"set-status", `{"slug":"ask","status":"done"}`}, check: namesAsk},
		{name: "upsert_done_names_open_mentions", given: asked, args: []string{"upsert", `{"slug":"ask","status":"done"}`}, check: namesAsk},
		{name: "remove_names_open_mentions", given: asked, args: []string{"remove", `{"slug":"ask"}`}, check: namesAsk},
		{name: "merge_names_open_mentions", given: asked, args: []string{"merge", `{"remove_slugs":["ask"],"upsert":{"slug":"longer"}}`}, check: namesAsk},
	})
}

// stepStrictPayloadShapes verifies the strict key and shape validation of set-deps, upsert-batch, and merge.
// The check covers each payload's top-level keys and merge's inner set_status object.
func stepStrictPayloadShapes(t *testing.T, f *cliFixture) {
	taskA := []string{"upsert", `{"slug":"task-a","title":"A","labels":["bug"]}`}
	runVerbCases(t, f, []verbCase{
		{
			name:      "set_deps_unknown_key_errors",
			given:     [][]string{taskA},
			args:      []string{"set-deps", `{"slug":"task-a","depends":["task-b"]}`},
			wantError: "unknown field",
		},
		{
			name:      "set_deps_absent_depends_on_errors",
			given:     [][]string{taskA},
			args:      []string{"set-deps", `{"slug":"task-a"}`},
			wantError: "missing required field: depends_on",
		},
		{
			name:  "set_deps_empty_array_clears",
			given: [][]string{taskA, {"upsert", `{"slug":"task-b","title":"B","labels":["bug"],"depends_on":["task-a"]}`}},
			args:  []string{"set-deps", `{"slug":"task-b","depends_on":[]}`},
			check: func(t *testing.T, _ map[string]any) {
				entry := storedEntry(t, "task-b")
				if deps, _ := entry["depends_on"].([]any); entry == nil || len(deps) != 0 {
					t.Errorf("stored task-b = %v; want it with no depends_on", entry)
				}
			},
		},
		{
			name:      "upsert_batch_typo_wrapper_errors",
			args:      []string{"upsert-batch", `{"taks":[{"slug":"task-a","title":"A","labels":["bug"]}]}`},
			wantError: "unknown field",
		},
		{
			name:      "upsert_batch_absent_tasks_errors",
			args:      []string{"upsert-batch", `{}`},
			wantError: "missing required field: tasks",
		},
		{
			name:      "upsert_batch_empty_tasks_errors",
			args:      []string{"upsert-batch", `{"tasks":[]}`},
			wantError: "tasks array must not be empty",
		},
		{
			name:      "merge_stale_set_phase_errors",
			args:      []string{"merge", `{"upsert":{"slug":"task-a","title":"A","labels":["bug"]},"set_phase":["task-a","done"]}`},
			wantError: "unknown field",
		},
		{
			name:      "merge_set_status_unknown_inner_key_errors",
			args:      []string{"merge", `{"upsert":{"slug":"task-a","title":"A","labels":["bug"]},"set_status":{"slug":"task-a","phase":"done"}}`},
			wantError: "unknown field",
		},
		{
			name:      "merge_set_status_missing_status_key_errors",
			args:      []string{"merge", `{"upsert":{"slug":"task-a","title":"A","labels":["bug"]},"set_status":{"slug":"task-a"}}`},
			wantError: "missing required field: status",
		},
		{
			name:  "merge_with_set_status_succeeds",
			given: [][]string{{"upsert", `{"slug":"old-task","title":"Old","labels":["bug"]}`}},
			args: []string{"merge", `{"remove_slugs":["old-task"],"upsert":{"slug":"new-task","title":"New","labels":["bug"]},` +
				`"set_status":{"slug":"new-task","status":"active"}}`},
			check: wantStored("new-task", "status", "active"),
		},
		{
			name:  "merge_set_status_by_handle_succeeds",
			given: [][]string{{"upsert", `{"slug":"old-task","title":"Old","kind":"task","labels":["bug"]}`}},
			args: []string{"merge", `{"upsert":{"slug":"new-task","title":"New","kind":"task","labels":["bug"]},` +
				`"set_status":{"handle":"T1","status":"active"}}`},
			check: wantStored("old-task", "status", "active"),
		},
	})
}

// stepLookupContract covers the slug-or-id lookup contract on get, set-status, remove and set-deps.
// Both key forms succeed, and id=0 resolves the first-created task.
// Supplying neither key or both keys errors, and so do unknown keys such as id_or_slug.
func stepLookupContract(t *testing.T, f *cliFixture) {
	// The reads share one board, whose entries get the ids 0, 1 and 2 in this order.
	mustUpsertBatch(t,
		`{"slug":"task-a","title":"A","kind":"task","labels":["bug"]}`,
		`{"slug":"note-b","title":"B","labels":["bug"]}`,
		`{"slug":"halt-escalation-messages","title":"H","kind":"task","labels":["bug"]}`)
	reads := []struct {
		name, payload string
		// wantSlug and wantHandle name the entry get prints, and wantError a substring of its refusal instead.
		wantSlug, wantHandle, wantError string
	}{
		{name: "get_by_slug", payload: `{"slug":"task-a"}`, wantSlug: "task-a", wantHandle: "T1"},
		// JSON decodes 0 as float64(0), so the first-created entry pins the int-versus-float64 boundary.
		{name: "get_by_id", payload: `{"id":0}`, wantSlug: "task-a", wantHandle: "T1"},
		{name: "get_by_handle_key", payload: `{"handle":"B1"}`, wantSlug: "note-b", wantHandle: "B1"},
		{name: "get_by_bare_handle_in_any_case", payload: `t1`, wantSlug: "task-a", wantHandle: "T1"},
		{name: "get_by_bare_slug", payload: `halt-escalation-messages`, wantSlug: "halt-escalation-messages", wantHandle: "T2"},
		{name: "get_neither_key_errors", payload: `{}`, wantError: "one of slug, id or handle is required"},
		{name: "get_both_keys_errors", payload: `{"slug":"x","handle":"T1"}`, wantError: "only one of slug, id or handle may be given"},
		{name: "get_bare_number_is_invalid_json", payload: `404`, wantError: "invalid json:"},
		{name: "get_bare_payload_with_space_is_invalid_json", payload: `my task`, wantError: "invalid json:"},
		{name: "get_malformed_handle_errors", payload: `{"handle":"T01"}`, wantError: `handle "T01" is not a letter followed by a number`},
		// 1.5 must error, not silently truncate to id 1, which is note-b.
		{name: "get_fractional_id_errors", payload: `{"id":1.5}`, wantError: "id must be an integer"},
		{name: "get_unknown_key_errors", payload: `{"id_or_slug":"x"}`, wantError: "unknown field"},
	}
	for _, tt := range reads {
		t.Run(tt.name, func(t *testing.T) {
			if tt.wantError != "" {
				result := runJSON(t, 1, "get", tt.payload)
				if message, _ := result["error"].(string); result["ok"] != false || !strings.Contains(message, tt.wantError) {
					t.Errorf("get %s = %v; want ok false and an error containing %q", tt.payload, result, tt.wantError)
				}
				return
			}
			result := runJSON(t, 0, "get", tt.payload)
			task, _ := result["task"].(map[string]any)
			if result["ok"] != true || task["slug"] != tt.wantSlug || task["handle"] != tt.wantHandle {
				t.Errorf("get %s = %v; want ok true and %s carrying handle %s", tt.payload, result, tt.wantSlug, tt.wantHandle)
			}
		})
	}

	taskA := []string{"upsert", `{"slug":"task-a","title":"A","kind":"task","labels":["bug"],"recipe":"tapestry"}`}
	noteA := []string{"upsert", `{"slug":"task-a","title":"A","labels":["bug"]}`}
	runVerbCases(t, f, []verbCase{
		{
			name:  "get_carries_kind_labels_and_recipe",
			given: [][]string{taskA},
			args:  []string{"get", `{"slug":"task-a"}`},
			check: func(t *testing.T, result map[string]any) {
				entry, _ := result["task"].(map[string]any)
				if entry["kind"] != "task" || !reflect.DeepEqual(entry["labels"], []any{"bug"}) || entry["recipe"] != "tapestry" {
					t.Errorf("get = %v; want kind task, labels [bug] and recipe tapestry", entry)
				}
			},
		},
		{
			name:  "get_by_the_handle_a_promoted_note_had",
			given: [][]string{noteA, {"promote", `B1`}},
			args:  []string{"get", `b1`},
			check: func(t *testing.T, result map[string]any) {
				entry, _ := result["task"].(map[string]any)
				notice, _ := result["notice"].(string)
				if entry["slug"] != "task-a" || entry["handle"] != "T1" || !strings.Contains(notice, "T1") {
					t.Errorf("get b1 = %v; want the promoted task-a on T1 and a notice naming T1", result)
				}
			},
		},
		{
			name: "get_reads_a_bare_argument_with_a_leading_digit_as_a_slug",
			args: []string{"get", `404-x`},
			check: func(t *testing.T, result map[string]any) {
				if result["ok"] != true || result["task"] != nil {
					t.Errorf("get 404-x = %v; want ok true and no task", result)
				}
			},
		},
		{
			name:      "promote_reads_a_bare_argument_with_a_leading_digit_as_a_slug",
			args:      []string{"promote", `404-x`},
			wantError: "task not found: 404-x",
		},
		{
			name:      "remove_reads_a_bare_argument_with_a_leading_digit_as_a_slug",
			args:      []string{"remove", `404-x`},
			wantError: "task not found: 404-x",
		},
		{
			name:      "set_status_bare_handle_lacks_status",
			args:      []string{"set-status", `T1`},
			wantError: "missing required field: status",
		},
		{
			name:  "remove_by_slug",
			given: [][]string{noteA},
			args:  []string{"remove", `{"slug":"task-a"}`},
			check: wantGone("task-a"),
		},
		{
			name:  "remove_by_id",
			given: [][]string{noteA},
			args:  []string{"remove", `{"id":0}`},
			check: wantGone("task-a"),
		},
		{
			name:  "set_status_by_slug",
			given: [][]string{noteA},
			args:  []string{"set-status", `{"slug":"task-a","status":"active"}`},
			check: wantStored("task-a", "status", "active"),
		},
		{
			name:  "set_status_by_id",
			given: [][]string{noteA},
			args:  []string{"set-status", `{"id":0,"status":"active"}`},
			check: wantStored("task-a", "status", "active"),
		},
		{
			name:  "set_status_null_status_clears",
			given: [][]string{noteA, {"set-status", `{"slug":"task-a","status":"active"}`}},
			args:  []string{"set-status", `{"slug":"task-a","status":null}`},
			check: wantStored("task-a", "status", nil),
		},
		{
			name:      "set_status_stray_phase_errors",
			given:     [][]string{noteA},
			args:      []string{"set-status", `{"slug":"task-a","phase":"done","status":"active"}`},
			wantError: "unknown field",
		},
		{
			name:  "set_deps_by_id",
			given: [][]string{taskA, {"upsert", `{"slug":"task-b","title":"B","kind":"task","labels":["bug"]}`}},
			args:  []string{"set-deps", `{"id":1,"depends_on":["task-a"]}`},
			check: wantStored("task-b", "depends_on", []any{"task-a"}),
		},
	})

	// Each verb that prints an entry prints its kept keys, with exact digits.
	const keptKey = `{"n":9007199254740993}`
	keptCases := []struct {
		name string
		args []string
	}{
		{"get_prints_kept_keys", []string{"get", `{"slug":"a"}`}},
		{"list_full_prints_kept_keys", []string{"list-full"}},
		{"upsert_prints_kept_keys", []string{"upsert", `{"slug":"a","title":"A2"}`}},
		{"promote_prints_kept_keys", []string{"promote", `{"slug":"n"}`}},
		{"merge_prints_kept_keys", []string{"merge", `{"remove_slugs":["b"],"upsert":{"slug":"a","title":"A2"}}`}},
	}
	for _, tt := range keptCases {
		t.Run(tt.name, func(t *testing.T) {
			f.reset(t)
			seedBoardFile(t, f.cwd, `{"version":1,"entries":[`+
				`{"id":0,"slug":"a","title":"A","kind":"task","labels":["bug"],"zz_kept":`+keptKey+`},`+
				`{"id":1,"slug":"n","title":"N","kind":"note","labels":["bug"],"zz_kept":`+keptKey+`},`+
				`{"id":2,"slug":"b","title":"B","kind":"task","labels":["bug"]}]}`)

			exitCode, stdout := runCLI(t, tt.args...)

			// The raw value keeps the digits a float64 would round.
			type keptEntry struct {
				Slug string          `json:"slug"`
				Kept json.RawMessage `json:"zz_kept"`
			}
			var envelope struct {
				OK    bool        `json:"ok"`
				Task  keptEntry   `json:"task"`
				Tasks []keptEntry `json:"tasks"`
			}
			if err := json.Unmarshal([]byte(stdout), &envelope); err != nil || exitCode != 0 || !envelope.OK {
				t.Fatalf("%v: exit %d, parse error %v; want exit 0 and ok true; stdout: %s", tt.args, exitCode, err, stdout)
			}
			printed := envelope.Task
			for _, entry := range envelope.Tasks {
				if entry.Slug == "a" {
					printed = entry
				}
			}
			if string(printed.Kept) != keptKey {
				t.Errorf("%v: zz_kept = %s; want %s in %s", tt.args, printed.Kept, keptKey, stdout)
			}
		})
	}
}

// stepLoadsHubBoardConfig verifies the board config is the hub's board.yaml, whatever the worktree's own copy holds.
// A hub-declared type and label are accepted and rendered.
// Without the hub file the verb refuses, naming `lym fabric reconcile`.
func stepLoadsHubBoardConfig(t *testing.T, f *cliFixture) {
	tests := []struct {
		name         string
		hubConfig    string
		wantExitCode int
		wantError    string
		wantReadme   string
	}{
		{
			name:         "hub vocabulary applies although the worktree copy lacks it",
			hubConfig:    "readme: Home.md\ndesign_prefix: proposal-\ntypes:\n  feature: A new capability\nlabels:\n  area: An area\n",
			wantExitCode: 0,
			wantReadme:   "### Features",
		},
		{
			name:         "worktree copy alone does not satisfy the reader",
			wantExitCode: 1,
			wantError:    "lym fabric reconcile",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f.reset(t)
			hub := filepath.Dir(f.cwd)
			if err := os.MkdirAll(configengine.ConfigDir(f.cwd), 0o755); err != nil {
				t.Fatalf("mkdir worktree config: %v", err)
			}
			worktreeConfig := "readme: Home.md\ndesign_prefix: proposal-\n"
			if err := os.WriteFile(configengine.ConfigFile(f.cwd, "board"), []byte(worktreeConfig), 0o644); err != nil {
				t.Fatalf("write worktree board.yaml: %v", err)
			}
			if tt.hubConfig != "" {
				seedHubBoardConfig(t, hub, tt.hubConfig)
			} else if err := os.Remove(configengine.ConfigFile(fabriclayout.BoardDir(hub), "board")); err != nil {
				t.Fatalf("remove hub board.yaml: %v", err)
			}

			exitCode, stdout := runCLI(t, "upsert", `{"slug":"n","title":"N","kind":"note","labels":["feature","area"]}`)
			if exitCode != tt.wantExitCode {
				t.Fatalf("upsert exit %d, want %d; stdout: %s", exitCode, tt.wantExitCode, stdout)
			}
			if tt.wantError != "" && !strings.Contains(stdout, tt.wantError) {
				t.Fatalf("stdout %q does not name %q", stdout, tt.wantError)
			}
			if tt.wantReadme != "" {
				readme, err := os.ReadFile(filepath.Join(fabriclayout.BoardDir(hub), "Home.md"))
				if err != nil {
					t.Fatalf("read rendered README: %v", err)
				}
				if !strings.Contains(string(readme), tt.wantReadme) {
					t.Fatalf("README lacks %q:\n%s", tt.wantReadme, readme)
				}
			}
		})
	}
}

// stepBoardPathResolution verifies which board data dir the CLI uses.
// Without --board-path, it is the board dir of the hub above the cwd.
// With --board-path, the supplied path takes precedence.
func stepBoardPathResolution(t *testing.T, f *cliFixture) {
	// The fixture's repository is the worktree, and its parent is the hub.
	topDir := filepath.Dir(f.cwd)

	expectedBoardDir := fabriclayout.BoardDir(topDir)

	t.Run("no_board_path_resolves_via_paths", func(t *testing.T) {
		exitCode, stdout := runCLI(t, "upsert", `{"slug":"path-test","title":"Path Test","labels":["bug"]}`)
		if exitCode != 0 {
			t.Fatalf("upsert exit %d; stdout: %s", exitCode, stdout)
		}
		storeFile := filepath.Join(expectedBoardDir, "board.json")
		if _, err := os.Stat(storeFile); err != nil {
			t.Errorf("board not at fabriclayout.BoardDir(hub) %q: %v", expectedBoardDir, err)
		}
	})

	t.Run("board_path_flag_overrides_resolution", func(t *testing.T) {
		// list is a read-only operation that works under --board-path (no render step).
		// expectedBoardDir already holds the "path-test" task from the first subtest, so it holds 1 task.
		absOverride := t.TempDir()

		exitOverride, outOverride := runCLI(t, "--board-path", absOverride, "list")
		if exitOverride != 0 {
			t.Fatalf("list --board-path exit %d; stdout: %s", exitOverride, outOverride)
		}
		var overrideResult map[string]any
		if err := json.Unmarshal([]byte(outOverride), &overrideResult); err != nil {
			t.Fatalf("parse override list: %v", err)
		}
		overrideTasks, _ := overrideResult["tasks"].([]any)
		if len(overrideTasks) != 0 {
			t.Errorf("--board-path override: got %d task(s) from fresh dir %q; want 0",
				len(overrideTasks), absOverride)
		}

		exitDefault, outDefault := runCLI(t, "list")
		if exitDefault != 0 {
			t.Fatalf("list (default path) exit %d; stdout: %s", exitDefault, outDefault)
		}
		var defaultResult map[string]any
		if err := json.Unmarshal([]byte(outDefault), &defaultResult); err != nil {
			t.Fatalf("parse default list: %v", err)
		}
		defaultTasks, _ := defaultResult["tasks"].([]any)
		if len(defaultTasks) == 0 {
			t.Errorf("default board path %q: got 0 tasks; want >= 1 (path-test task from first subtest)",
				expectedBoardDir)
		}
	})

	t.Run("intake_under_board_path_is_refused_naming_a_hub_worktree", func(t *testing.T) {
		// --board-path leaves no resolved worktree, so the hub repository cannot be found.
		// Only the intake verbs need the hub; list works under the same flag.
		exitCode, stdout := runCLI(t, "--board-path", t.TempDir(), "intake", "list")
		if exitCode != 1 || !strings.Contains(stdout, "worktree of the hub") {
			t.Errorf("intake list --board-path exit %d, stdout %s; want exit 1 naming a worktree of the hub", exitCode, stdout)
		}
	})

	t.Run("intake_resolves_the_hub_repository_through_its_binding_then_origin", func(t *testing.T) {
		// The fixture hub records no binding and its repository has no origin remote,
		// so the refusal names the missing origin remote.
		exitCode, stdout := runCLI(t, "intake", "list")
		if exitCode != 1 || !strings.Contains(stdout, "no usable origin remote") {
			t.Errorf("intake list exit %d, stdout %s; want exit 1 naming the missing origin remote", exitCode, stdout)
		}
	})
}
