// cli_test.go — tests for the board CLI (cli.go).
//
// Drives the board command through clihelp.Execute in-process.
// It asserts the JSON envelope and exit code of each subcommand.
// The envelope carries ok=true or ok=false; success exits 0 and error exits 1.
// Each verb's distinctive field (task, tasks[], Home.md written) is checked too.
//
// TestCLI seeds one git repo (git init) as its cwd, so PersistentPreRunE can call lymcwd.Resolve without error.
// The board data dir is then the Bolt checkout under Hub, where Hub = filepath.Dir(cwd).
// This is the production code path; no --board-path injection is used for operational tests.
//
// seedCwd spawns "git init", and every runCLI call spawns "git rev-parse" via lymcwd.Resolve,
// so this file is integration-tagged per the Test Tier Purity Invariant.
// Spawn-free CLI tests live in cli_unit_test.go.

package boardcli_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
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
// The git repo lets lymcwd.Resolve succeed, and seedCwd changes into the directory and returns its path.
// The board data dir is the Bolt checkout under Hub, where Hub = filepath.Dir(cwd).
// Callers can compute it as fabriclayout.BoardDir(filepath.Dir(cwd)).
func seedCwd(t *testing.T) string {
	t.Helper()

	cwd := t.TempDir()

	// Initialise a git repo so PersistentPreRunE can call lymcwd.Resolve without error.
	if out, err := exec.Command("git", "-C", cwd, "init").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}

	seedHubBoardConfig(t, filepath.Dir(cwd), defaultHubBoardConfig)

	t.Chdir(cwd)
	return cwd
}

// seedHubBoardConfig writes content as the board.yaml in the hub's board dir, the one file every board reader loads.
// It also writes the default fabric.yaml beside it, which the slug rule of a write reads.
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

// cliFixture is the one seeded repository the steps of TestCLI share.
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

// TestCLI runs every board CLI contract against one seeded repository, in the order below.
// Each step starts from an empty board with the default board.yaml, so a step relies on no earlier step's state;
// the fixed order only lets a failing step stop the run.
// It calls no t.Parallel.
// Neither does a step, because t.Setenv, t.Chdir and the os.Stdin swap of pipeStdin are process-global state.
func TestCLI(t *testing.T) {
	tiergate.Require(t, 1)
	t.Setenv("BOARD_SKIP_GIT", "1")
	fixture := &cliFixture{cwd: seedCwd(t)}

	steps := []struct {
		name string
		run  func(t *testing.T, f *cliFixture)
	}{
		{"Contract", stepContract},
		{"ErrorAndEdgeCases", stepErrorAndEdgeCases},
		{"StrictPayloadShapes", stepStrictPayloadShapes},
		{"LookupContract", stepLookupContract},
		{"LoadsHubBoardConfig", stepLoadsHubBoardConfig},
		{"BoardPathResolution", stepBoardPathResolution},
		{"Promote", stepPromote},
		{"Promote_Refusals", stepPromote_Refusals},
		{"Queue", stepQueue},
		{"Raddle", stepRaddle},
		{"TaskSessionFilesNotesOnly", stepTaskSessionFilesNotesOnly},
		{"Rename", stepRename},
		{"Prune", stepPrune},
		{"Find", stepFind},
		{"ListAndFindLabelFilter", stepListAndFindLabelFilter},
		{"Find_NoArgumentRefused", stepFind_NoArgumentRefused},
		{"ListAndFindText", stepListAndFindText},
		{"ListShowsASketch", stepListShowsASketch},
		{"GetAndRemoveByID", stepGetAndRemoveByID},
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
// each write verb that sets depends_on names the sibling, the dependency and the shared label,
// and a write without a sibling prints no notice.
func stepSiblingWarning(t *testing.T, f *cliFixture) {
	seed := func(t *testing.T, extra ...string) {
		t.Helper()
		f.reset(t)
		seedHubBoardConfig(t, filepath.Dir(f.cwd), "readme: Home.md\ndesign_prefix: proposal-\ntypes:\n  bug: Something broken\nlabels:\n  board: The task board\n")
		for _, payload := range append([]string{
			`{"slug":"D","title":"D","kind":"task","labels":["bug"]}`,
			`{"slug":"X","title":"X","kind":"task","labels":["bug","board"]}`,
			`{"slug":"Y","title":"Y","kind":"task","labels":["bug","board"],"depends_on":["D"]}`,
		}, extra...) {
			mustUpsert(t, payload)
		}
	}
	wantSibling := func(t *testing.T, result map[string]any) {
		t.Helper()
		notice, _ := result["notice"].(string)
		for _, want := range []string{"X", "Y", "D", "board", "lym board set-deps"} {
			if !strings.Contains(notice, want) {
				t.Errorf("notice = %q; want it to contain %q", notice, want)
			}
		}
	}

	t.Run("set-deps names the sibling and stores the dependency", func(t *testing.T) {
		seed(t)
		wantSibling(t, runJSON(t, 0, "set-deps", `{"slug":"X","depends_on":["D"]}`))
		task, _ := runJSON(t, 0, "get", `{"slug":"X"}`)["task"].(map[string]any)
		if deps, _ := task["depends_on"].([]any); len(deps) != 1 || deps[0] != "D" {
			t.Errorf("stored depends_on = %v; want [D]", task["depends_on"])
		}
	})
	t.Run("upsert names the sibling", func(t *testing.T) {
		seed(t)
		wantSibling(t, runJSON(t, 0, "upsert", `{"slug":"X","depends_on":["D"]}`))
	})
	t.Run("upsert-batch names the sibling", func(t *testing.T) {
		seed(t)
		wantSibling(t, runJSON(t, 0, "upsert-batch", `{"tasks":[{"slug":"X","depends_on":["D"]}]}`))
	})
	t.Run("merge names the sibling", func(t *testing.T) {
		seed(t)
		wantSibling(t, runJSON(t, 0, "merge", `{"upsert":{"slug":"X","depends_on":["D"]}}`))
	})
	t.Run("promote names the sibling", func(t *testing.T) {
		seed(t, `{"slug":"N","title":"N","kind":"note","labels":["bug","board"]}`)
		notice, _ := runJSON(t, 0, "promote", `{"slug":"N","depends_on":["D"]}`)["notice"].(string)
		want := `"N" now waits on D, which "Y" also waits on, and the two share module labels board: chain one after the other with "lym board set-deps", or leave both if they do not overlap`
		if notice != want {
			t.Errorf("notice = %q; want %q", notice, want)
		}
	})
	t.Run("two siblings are two lines", func(t *testing.T) {
		seed(t, `{"slug":"Y2","title":"Y2","kind":"task","labels":["bug","board"],"depends_on":["D"]}`)
		notice, _ := runJSON(t, 0, "set-deps", `{"slug":"X","depends_on":["D"]}`)["notice"].(string)
		lines := strings.Split(notice, "\n")
		if len(lines) != 2 || !strings.Contains(lines[0], `"Y"`) || !strings.Contains(lines[1], `"Y2"`) {
			t.Errorf("notice = %q; want one line naming Y and one naming Y2", notice)
		}
	})
	t.Run("no sibling prints no notice", func(t *testing.T) {
		seed(t)
		result := runJSON(t, 0, "set-deps", `{"slug":"X","depends_on":[]}`)
		if _, has := result["notice"]; has {
			t.Errorf("envelope = %v; want no notice key", result)
		}
	})
	t.Run("a batch joins the run-settings notice and the sibling line", func(t *testing.T) {
		seed(t, `{"slug":"rs","title":"RS","kind":"task","labels":["bug"],"status":"running · Discussion-Write"}`)
		result := runJSON(t, 0, "upsert-batch", `{"tasks":[{"slug":"rs","run_settings":{"loom":{"review":{"max_bounces":4}}}},{"slug":"X","depends_on":["D"]}]}`)
		notice, _ := result["notice"].(string)
		if !strings.Contains(notice, "--layer local") || !strings.Contains(notice, `"X" now waits on D`) {
			t.Errorf("notice = %q; want the run-settings line and the sibling line", notice)
		}
	})
}

// stepRenderFailureWarning tests each reporting write verb whose save lands while its board files fail to write.
// The verb exits 0 and carries the render warning, naming `lym board rerender`, under the envelope's "warning".
func stepRenderFailureWarning(t *testing.T, f *cliFixture) {
	tests := []struct {
		name    string
		args    []string
		wantKey string
	}{
		{"upsert", []string{"upsert", `{"slug":"X","title":"Retitled"}`}, "task"},
		{"upsert-batch", []string{"upsert-batch", `{"tasks":[{"slug":"X","title":"Retitled"}]}`}, "count"},
		{"merge", []string{"merge", `{"upsert":{"slug":"X","title":"Retitled"}}`}, "task"},
		{"set-deps", []string{"set-deps", `{"slug":"X","depends_on":["D"]}`}, ""},
		{"promote", []string{"promote", `{"slug":"N"}`}, "task"},
		{"set-status", []string{"set-status", `{"slug":"X","status":null}`}, ""},
		{"remove", []string{"remove", `{"slug":"X"}`}, ""},
		{"rename", []string{"rename", `{"slug":"X","to":"renamed"}`}, "task"},
		{"prune", []string{"prune", "--apply"}, "removed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f.reset(t)
			mustUpsert(t, `{"slug":"D","title":"D","kind":"task","labels":["bug"]}`)
			mustUpsert(t, `{"slug":"X","title":"X","kind":"task","labels":["bug"]}`)
			mustUpsert(t, `{"slug":"N","title":"N","kind":"note","labels":["bug"]}`)
			// A directory where the README goes fails the render's file write after the save.
			readme := filepath.Join(fabriclayout.BoardDir(filepath.Dir(f.cwd)), "Home.md")
			if err := os.Remove(readme); err != nil {
				t.Fatalf("remove the rendered README: %v", err)
			}
			if err := os.Mkdir(readme, 0o755); err != nil {
				t.Fatalf("make the README path a directory: %v", err)
			}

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

// stepContract tests the JSON envelope shape and exit code behavior for each happy-path verb:
// upsert, list, get, set-status, rerender.
// Each case asserts exit 0 + ok=true + the verb's distinctive field.
func stepContract(t *testing.T, f *cliFixture) {

	tests := []struct {
		name              string
		setup             func(*testing.T) string // returns cwd
		verb              string
		payload           string
		wantExitCode      int
		wantOK            bool
		wantFieldExist    string                                   // field that must exist in result
		assertFieldExists func(*testing.T, map[string]any, string) // custom assertion
	}{
		{
			name: "TestCLIUpsertTask",
			setup: func(t *testing.T) string {
				return f.reset(t)
			},
			verb:           "upsert",
			payload:        `{"slug":"foo","title":"Foo task","labels":["bug"]}`,
			wantExitCode:   0,
			wantOK:         true,
			wantFieldExist: "task",
		},
		{
			name: "TestCLIListTasks",
			setup: func(t *testing.T) string {
				cwd := f.reset(t)
				runCLI(t, "upsert", `{"slug":"foo","title":"Foo task","labels":["bug"]}`)
				return cwd
			},
			verb:           "list",
			payload:        "",
			wantExitCode:   0,
			wantOK:         true,
			wantFieldExist: "tasks",
			assertFieldExists: func(t *testing.T, result map[string]any, _ string) {
				tasks, ok := result["tasks"].([]any)
				if !ok || len(tasks) == 0 {
					t.Fatalf("expected non-empty tasks array, got %v", result)
				}
				taskMap, ok := tasks[0].(map[string]any)
				if !ok {
					t.Fatalf("expected task to be map, got %T", tasks[0])
				}
				if _, exists := taskMap["layer"]; !exists {
					t.Fatalf("expected layer field, got %v", taskMap)
				}
				if _, exists := taskMap["has_proposal"]; !exists {
					t.Fatalf("expected has_proposal field, got %v", taskMap)
				}
			},
		},
		{
			name: "TestCLIGetTask",
			setup: func(t *testing.T) string {
				cwd := f.reset(t)
				runCLI(t, "upsert", `{"slug":"foo","title":"Foo task","labels":["bug"]}`)
				return cwd
			},
			verb:           "get",
			payload:        `{"slug":"foo"}`,
			wantExitCode:   0,
			wantOK:         true,
			wantFieldExist: "task",
		},
		{
			name: "TestCLISetPhase",
			setup: func(t *testing.T) string {
				cwd := f.reset(t)
				runCLI(t, "upsert", `{"slug":"foo","title":"Foo task","labels":["bug"]}`)
				return cwd
			},
			verb:           "set-status",
			payload:        `{"slug":"foo","status":"active"}`,
			wantExitCode:   0,
			wantOK:         true,
			wantFieldExist: "ok",
		},
		{
			name: "TestCLIRerender",
			setup: func(t *testing.T) string {
				return f.reset(t)
			},
			verb:           "rerender",
			payload:        "",
			wantExitCode:   0,
			wantOK:         true,
			wantFieldExist: "ok",
			assertFieldExists: func(t *testing.T, result map[string]any, cwd string) {
				// The fixture initialised a git repo at cwd, so Hub is filepath.Dir(cwd);
				// lymcwd.Resolve derives Hub from the git root, so board renders in the Bolt checkout under Hub.
				homePath := filepath.Join(fabriclayout.BoardDir(filepath.Dir(cwd)), "Home.md")
				if _, err := os.Stat(homePath); err != nil {
					t.Fatalf("Home.md not created at %q: %v", homePath, err)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cwd := tt.setup(t)

			var args []string
			args = append(args, tt.verb)
			if tt.payload != "" {
				args = append(args, tt.payload)
			}
			exitCode, stdout := runCLI(t, args...)

			if exitCode != tt.wantExitCode {
				t.Fatalf("expected exit %d, got %d; stdout: %s", tt.wantExitCode, exitCode, stdout)
			}

			var result map[string]any
			if err := json.Unmarshal([]byte(stdout), &result); err != nil {
				t.Fatalf("failed to parse output: %v; stdout: %s", err, stdout)
			}

			if ok, exists := result["ok"].(bool); !exists || ok != tt.wantOK {
				t.Fatalf("expected ok=%v, got %v", tt.wantOK, result)
			}

			if _, exists := result[tt.wantFieldExist]; !exists {
				t.Fatalf("expected %s in result, got %v", tt.wantFieldExist, result)
			}

			if tt.assertFieldExists != nil {
				tt.assertFieldExists(t, result, cwd)
			}
		})
	}
}

// stepErrorAndEdgeCases tests error paths and edge cases.
// A nonexistent get returns a null task, and a nonexistent remove exits 1 with an error.
func stepErrorAndEdgeCases(t *testing.T, f *cliFixture) {

	tests := []struct {
		name         string
		setup        func(*testing.T) string
		verb         string
		payload      string
		wantExitCode int
		wantOK       bool
		wantError    string // if non-empty, error must contain this substring
		assertResult func(*testing.T, map[string]any)
	}{
		{
			name: "TestCLIGetNonexistentTask",
			setup: func(t *testing.T) string {
				return f.reset(t)
			},
			verb:         "get",
			payload:      `{"slug":"nonexistent"}`,
			wantExitCode: 0,
			wantOK:       true,
			assertResult: func(t *testing.T, result map[string]any) {
				// A valid-but-absent target returns ok=true with task:null (not an error).
				if task, exists := result["task"]; !exists || task != nil {
					t.Fatalf("expected null task, got %v", result)
				}
			},
		},
		{
			name: "TestCLIRemoveNonexistentTask",
			setup: func(t *testing.T) string {
				return f.reset(t)
			},
			verb:         "remove",
			payload:      `{"slug":"nonexistent"}`,
			wantExitCode: 1,
			wantOK:       false,
			wantError:    "", // any error is fine
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setup(t)

			var args []string
			args = append(args, tt.verb)
			if tt.payload != "" {
				args = append(args, tt.payload)
			}
			exitCode, stdout := runCLI(t, args...)

			if exitCode != tt.wantExitCode {
				t.Fatalf("expected exit %d, got %d; stdout: %s", tt.wantExitCode, exitCode, stdout)
			}

			var result map[string]any
			if err := json.Unmarshal([]byte(stdout), &result); err != nil {
				t.Fatalf("failed to parse output: %v; stdout: %s", err, stdout)
			}

			if ok, exists := result["ok"].(bool); !exists || ok != tt.wantOK {
				t.Fatalf("expected ok=%v, got %v", tt.wantOK, result)
			}

			if tt.wantError != "" {
				if errMsg, exists := result["error"].(string); !exists {
					t.Fatalf("expected error message, got %v", result)
				} else if !strings.Contains(errMsg, tt.wantError) {
					t.Fatalf("expected error to contain %q, got %q", tt.wantError, errMsg)
				}
			}

			if tt.assertResult != nil {
				tt.assertResult(t, result)
			}
		})
	}
}

// stepStrictPayloadShapes verifies the strict key and shape validation of set-deps, upsert-batch, and merge.
// The check covers each payload's top-level keys and merge's inner set_status object.
func stepStrictPayloadShapes(t *testing.T, f *cliFixture) {

	tests := []struct {
		name         string
		setup        func(*testing.T)
		verb         string
		payload      string
		wantExitCode int
		wantOK       bool
		wantError    string
		assertResult func(*testing.T, map[string]any)
	}{
		// set-deps: unknown key errors
		{
			name: "set_deps_unknown_key_errors",
			setup: func(t *testing.T) {
				f.reset(t)
				runCLI(t, "upsert", `{"slug":"task-a","title":"A","labels":["bug"]}`)
			},
			verb:         "set-deps",
			payload:      `{"slug":"task-a","depends":["task-b"]}`,
			wantExitCode: 1,
			wantOK:       false,
			wantError:    "unknown field",
		},
		// set-deps: absent depends_on key errors
		{
			name: "set_deps_absent_depends_on_errors",
			setup: func(t *testing.T) {
				f.reset(t)
				runCLI(t, "upsert", `{"slug":"task-a","title":"A","labels":["bug"]}`)
			},
			verb:         "set-deps",
			payload:      `{"slug":"task-a"}`,
			wantExitCode: 1,
			wantOK:       false,
			wantError:    "missing required field: depends_on",
		},
		// set-deps: explicit [] clears the list
		{
			name: "set_deps_empty_array_clears",
			setup: func(t *testing.T) {
				f.reset(t)
				runCLI(t, "upsert", `{"slug":"task-a","title":"A","labels":["bug"]}`)
				runCLI(t, "upsert", `{"slug":"task-b","title":"B","labels":["bug"]}`)
				runCLI(t, "set-deps", `{"slug":"task-b","depends_on":["task-a"]}`)
			},
			verb:         "set-deps",
			payload:      `{"slug":"task-b","depends_on":[]}`,
			wantExitCode: 0,
			wantOK:       true,
			assertResult: func(t *testing.T, _ map[string]any) {
				_, out := runCLI(t, "get", `{"slug":"task-b"}`)
				var r map[string]any
				if err := json.Unmarshal([]byte(out), &r); err != nil {
					t.Fatalf("parse: %v", err)
				}
				task, _ := r["task"].(map[string]any)
				deps, _ := task["depends_on"].([]any)
				if len(deps) != 0 {
					t.Errorf("expected empty depends_on after clear, got %v", deps)
				}
			},
		},
		// upsert-batch: typo'd wrapper key errors
		{
			name: "upsert_batch_typo_wrapper_errors",
			setup: func(t *testing.T) {
				f.reset(t)
			},
			verb:         "upsert-batch",
			payload:      `{"taks":[{"slug":"task-a","title":"A","labels":["bug"]}]}`,
			wantExitCode: 1,
			wantOK:       false,
			wantError:    "unknown field",
		},
		// upsert-batch: absent tasks key errors
		{
			name: "upsert_batch_absent_tasks_errors",
			setup: func(t *testing.T) {
				f.reset(t)
			},
			verb:         "upsert-batch",
			payload:      `{}`,
			wantExitCode: 1,
			wantOK:       false,
			wantError:    "missing required field: tasks",
		},
		// upsert-batch: empty tasks array errors
		{
			name: "upsert_batch_empty_tasks_errors",
			setup: func(t *testing.T) {
				f.reset(t)
			},
			verb:         "upsert-batch",
			payload:      `{"tasks":[]}`,
			wantExitCode: 1,
			wantOK:       false,
			wantError:    "tasks array must not be empty",
		},
		// merge: stale top-level set_phase errors
		{
			name: "merge_stale_set_phase_errors",
			setup: func(t *testing.T) {
				f.reset(t)
			},
			verb:         "merge",
			payload:      `{"upsert":{"slug":"task-a","title":"A","labels":["bug"]},"set_phase":["task-a","done"]}`,
			wantExitCode: 1,
			wantOK:       false,
			wantError:    "unknown field",
		},
		// merge: inner set_status with unknown key (phase) errors
		{
			name: "merge_set_status_unknown_inner_key_errors",
			setup: func(t *testing.T) {
				f.reset(t)
			},
			verb:         "merge",
			payload:      `{"upsert":{"slug":"task-a","title":"A","labels":["bug"]},"set_status":{"slug":"task-a","phase":"done"}}`,
			wantExitCode: 1,
			wantOK:       false,
			wantError:    "unknown field",
		},
		// merge: inner set_status missing status key errors
		{
			name: "merge_set_status_missing_status_key_errors",
			setup: func(t *testing.T) {
				f.reset(t)
			},
			verb:         "merge",
			payload:      `{"upsert":{"slug":"task-a","title":"A","labels":["bug"]},"set_status":{"slug":"task-a"}}`,
			wantExitCode: 1,
			wantOK:       false,
			wantError:    "missing required field: status",
		},
		// merge: happy path with set_status succeeds
		{
			name: "merge_with_set_status_succeeds",
			setup: func(t *testing.T) {
				f.reset(t)
				runCLI(t, "upsert", `{"slug":"old-task","title":"Old","labels":["bug"]}`)
			},
			verb:         "merge",
			payload:      `{"remove_slugs":["old-task"],"upsert":{"slug":"new-task","title":"New","labels":["bug"]},"set_status":{"slug":"new-task","status":"active"}}`,
			wantExitCode: 0,
			wantOK:       true,
			assertResult: func(t *testing.T, _ map[string]any) {
				_, out := runCLI(t, "get", `{"slug":"new-task"}`)
				var r map[string]any
				if err := json.Unmarshal([]byte(out), &r); err != nil {
					t.Fatalf("parse: %v", err)
				}
				task, _ := r["task"].(map[string]any)
				if task == nil {
					t.Fatalf("new-task not found")
				}
				if task["status"] != "active" {
					t.Errorf("expected status=active, got %v", task["status"])
				}
			},
		},
		// merge: set_status selects its target by handle
		{
			name: "merge_set_status_by_handle_succeeds",
			setup: func(t *testing.T) {
				f.reset(t)
				runCLI(t, "upsert", `{"slug":"old-task","title":"Old","kind":"task","labels":["bug"]}`)
			},
			verb:         "merge",
			payload:      `{"upsert":{"slug":"new-task","title":"New","kind":"task","labels":["bug"]},"set_status":{"handle":"T1","status":"active"}}`,
			wantExitCode: 0,
			wantOK:       true,
			assertResult: func(t *testing.T, _ map[string]any) {
				_, out := runCLI(t, "get", `{"slug":"old-task"}`)
				var r map[string]any
				if err := json.Unmarshal([]byte(out), &r); err != nil {
					t.Fatalf("parse: %v", err)
				}
				task, _ := r["task"].(map[string]any)
				if task == nil {
					t.Fatalf("old-task not found")
				}
				if task["status"] != "active" {
					t.Errorf("expected status=active, got %v", task["status"])
				}
			},
		},
		// merge: a non-string upsert slug must produce an envelope error, not a store-level interface-conversion panic.
		// That panic would crash the CLI.
		{
			name: "merge_numeric_upsert_slug_errors",
			setup: func(t *testing.T) {
				f.reset(t)
			},
			verb:         "merge",
			payload:      `{"upsert":{"slug":123,"title":"num"}}`,
			wantExitCode: 1,
			wantOK:       false,
			wantError:    "slug must be a non-empty string",
		},
		// merge: set_status targeting non-existent slug errors (atomic rollback via writeOp)
		{
			name: "merge_set_status_missing_target_errors",
			setup: func(t *testing.T) {
				f.reset(t)
			},
			verb:         "merge",
			payload:      `{"upsert":{"slug":"new-task","title":"New","labels":["bug"]},"set_status":{"slug":"ghost","status":"done"}}`,
			wantExitCode: 1,
			wantOK:       false,
			wantError:    "task not found",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setup(t)

			exitCode, stdout := runCLI(t, tt.verb, tt.payload)

			if exitCode != tt.wantExitCode {
				t.Fatalf("exit = %d; want %d; stdout: %s", exitCode, tt.wantExitCode, stdout)
			}

			var result map[string]any
			if err := json.Unmarshal([]byte(stdout), &result); err != nil {
				t.Fatalf("parse: %v; stdout: %s", err, stdout)
			}

			if ok, _ := result["ok"].(bool); ok != tt.wantOK {
				t.Fatalf("ok = %v; want %v; stdout: %s", ok, tt.wantOK, stdout)
			}

			if tt.wantError != "" {
				if errMsg, _ := result["error"].(string); !strings.Contains(errMsg, tt.wantError) {
					t.Fatalf("error = %q; want substring %q", errMsg, tt.wantError)
				}
			}

			if tt.assertResult != nil {
				tt.assertResult(t, result)
			}
		})
	}
}

// stepLookupContract covers the slug-or-id lookup contract on get, set-status, remove and set-deps.
// Both key forms succeed, and id=0 resolves the first-created task.
// Supplying neither key or both keys errors, and so do unknown keys such as id_or_slug.
// The step also pins that get, list-full and the task envelope of upsert, promote and merge print an entry's kept keys with exact digits.
func stepLookupContract(t *testing.T, f *cliFixture) {
	// seedKeptBoard starts from an empty board holding tasks a and b and a note n, a and n each carrying the kept key zz_kept.
	seedKeptBoard := func(t *testing.T) {
		f.reset(t)
		seedBoardFile(t, f.cwd, `{"version":1,"entries":[`+
			`{"id":0,"slug":"a","title":"A","kind":"task","labels":["bug"],"zz_kept":{"n":9007199254740993}},`+
			`{"id":1,"slug":"n","title":"N","kind":"note","labels":["bug"],"zz_kept":{"n":9007199254740993}},`+
			`{"id":2,"slug":"b","title":"B","kind":"task","labels":["bug"]}]}`)
	}
	// requireKept fails unless entry carries zz_kept with its digits unrounded.
	requireKept := func(t *testing.T, entry map[string]any) {
		t.Helper()
		kept, err := json.Marshal(entry["zz_kept"])
		if err != nil || string(kept) != `{"n":9007199254740993}` {
			t.Errorf("zz_kept = %s (err %v); want {\"n\":9007199254740993} in %v", kept, err, entry)
		}
	}
	// printedTask decodes stdout keeping numbers exact and returns the envelope's task object.
	printedTask := func(t *testing.T, stdout string) map[string]any {
		t.Helper()
		decoder := json.NewDecoder(strings.NewReader(stdout))
		decoder.UseNumber()
		var envelope map[string]any
		if err := decoder.Decode(&envelope); err != nil {
			t.Fatalf("parse: %v; stdout: %s", err, stdout)
		}
		task, _ := envelope["task"].(map[string]any)
		if task == nil {
			t.Fatalf("no task object in %s", stdout)
		}
		return task
	}

	tests := []struct {
		name         string
		setup        func(*testing.T) // seeds cwd + board state
		verb         string
		payload      string
		wantExitCode int
		wantOK       bool
		wantError    string // substring; empty means any error message is fine
		assertResult func(*testing.T, map[string]any)
		// assertStdout receives the raw stdout, for a check the runner's float64 decode would blur.
		assertStdout func(*testing.T, string)
	}{
		{
			name: "get_by_slug",
			setup: func(t *testing.T) {
				f.reset(t)
				runCLI(t, "upsert", `{"slug":"task-a","title":"A","labels":["bug"]}`)
			},
			verb:         "get",
			payload:      `{"slug":"task-a"}`,
			wantExitCode: 0,
			wantOK:       true,
			assertResult: func(t *testing.T, result map[string]any) {
				task, ok := result["task"].(map[string]any)
				if !ok {
					t.Fatalf("expected task object, got %v", result["task"])
				}
				if task["slug"] != "task-a" {
					t.Errorf("get_by_slug: got slug %v; want task-a", task["slug"])
				}
			},
		},
		{
			name: "get_by_id",
			setup: func(t *testing.T) {
				f.reset(t)
				// The first upserted task gets id=0.
				runCLI(t, "upsert", `{"slug":"task-a","title":"A","labels":["bug"]}`)
			},
			verb:         "get",
			payload:      `{"id":0}`,
			wantExitCode: 0,
			wantOK:       true,
			assertResult: func(t *testing.T, result map[string]any) {
				// id:0 must resolve the first-created task.
				// It pins the int-versus-float64 JSON-number decode boundary, since JSON decodes 0 as float64(0).
				task, ok := result["task"].(map[string]any)
				if !ok {
					t.Fatalf("get_by_id: expected task object for id=0, got %v", result["task"])
				}
				if task["slug"] != "task-a" {
					t.Errorf("get_by_id: got slug %v; want task-a", task["slug"])
				}
			},
		},
		{
			name: "get_neither_key_errors",
			setup: func(t *testing.T) {
				f.reset(t)
			},
			verb:         "get",
			payload:      `{}`,
			wantExitCode: 1,
			wantOK:       false,
			wantError:    "one of slug, id or handle is required",
		},
		{
			name: "get_both_keys_errors",
			setup: func(t *testing.T) {
				f.reset(t)
			},
			verb:         "get",
			payload:      `{"slug":"x","handle":"T1"}`,
			wantExitCode: 1,
			wantOK:       false,
			wantError:    "only one of slug, id or handle may be given",
		},
		{
			name: "get_by_handle_key",
			setup: func(t *testing.T) {
				f.reset(t)
				runCLI(t, "upsert", `{"slug":"task-a","title":"A","kind":"task","labels":["bug"]}`)
				runCLI(t, "upsert", `{"slug":"note-b","title":"B","labels":["bug"]}`)
			},
			verb:         "get",
			payload:      `{"handle":"B1"}`,
			wantExitCode: 0,
			wantOK:       true,
			assertResult: func(t *testing.T, result map[string]any) {
				task, _ := result["task"].(map[string]any)
				if task["slug"] != "note-b" || task["handle"] != "B1" {
					t.Errorf("get handle B1: got %v; want note-b carrying handle B1", task)
				}
			},
		},
		{
			name: "get_by_bare_handle_in_any_case",
			setup: func(t *testing.T) {
				f.reset(t)
				runCLI(t, "upsert", `{"slug":"task-a","title":"A","kind":"task","labels":["bug"]}`)
			},
			verb:         "get",
			payload:      `t1`,
			wantExitCode: 0,
			wantOK:       true,
			assertResult: func(t *testing.T, result map[string]any) {
				task, _ := result["task"].(map[string]any)
				if task["slug"] != "task-a" {
					t.Errorf("get t1: got %v; want task-a", task)
				}
			},
		},
		{
			name: "get_by_bare_slug",
			setup: func(t *testing.T) {
				f.reset(t)
				runCLI(t, "upsert", `{"slug":"halt-escalation-messages","title":"H","kind":"task","labels":["bug"]}`)
			},
			verb:         "get",
			payload:      `halt-escalation-messages`,
			wantExitCode: 0,
			wantOK:       true,
			assertResult: func(t *testing.T, result map[string]any) {
				task, _ := result["task"].(map[string]any)
				if task["slug"] != "halt-escalation-messages" {
					t.Errorf("get halt-escalation-messages: got %v; want halt-escalation-messages", task)
				}
			},
		},
		{
			name: "get_bare_payload_with_leading_digit_is_invalid_json",
			setup: func(t *testing.T) {
				f.reset(t)
			},
			verb:         "get",
			payload:      `1abc`,
			wantExitCode: 1,
			wantOK:       false,
			wantError:    "invalid json:",
		},
		{
			name: "get_bare_payload_with_space_is_invalid_json",
			setup: func(t *testing.T) {
				f.reset(t)
			},
			verb:         "get",
			payload:      `my task`,
			wantExitCode: 1,
			wantOK:       false,
			wantError:    "invalid json:",
		},
		{
			name: "set_status_bare_handle_lacks_status",
			setup: func(t *testing.T) {
				f.reset(t)
			},
			verb:         "set-status",
			payload:      `T1`,
			wantExitCode: 1,
			wantOK:       false,
			wantError:    "missing required field: status",
		},
		{
			name: "get_malformed_handle_errors",
			setup: func(t *testing.T) {
				f.reset(t)
			},
			verb:         "get",
			payload:      `{"handle":"T01"}`,
			wantExitCode: 1,
			wantOK:       false,
			wantError:    `handle "T01" is not a letter followed by a number`,
		},
		{
			name: "get_fractional_id_errors",
			setup: func(t *testing.T) {
				f.reset(t)
				runCLI(t, "upsert", `{"slug":"task-a","title":"A","labels":["bug"]}`)
				runCLI(t, "upsert", `{"slug":"task-b","title":"B","labels":["bug"]}`)
			},
			verb: "get",
			// 1.5 must error, not silently truncate to task id 1 (task-b).
			payload:      `{"id":1.5}`,
			wantExitCode: 1,
			wantOK:       false,
			wantError:    "id must be an integer",
		},
		{
			name: "get_unknown_key_errors",
			setup: func(t *testing.T) {
				f.reset(t)
			},
			verb:         "get",
			payload:      `{"id_or_slug":"x"}`,
			wantExitCode: 1,
			wantOK:       false,
			wantError:    "unknown field",
		},
		{
			name: "remove_by_slug",
			setup: func(t *testing.T) {
				f.reset(t)
				runCLI(t, "upsert", `{"slug":"task-a","title":"A","labels":["bug"]}`)
			},
			verb:         "remove",
			payload:      `{"slug":"task-a"}`,
			wantExitCode: 0,
			wantOK:       true,
		},
		{
			name: "remove_by_id",
			setup: func(t *testing.T) {
				f.reset(t)
				runCLI(t, "upsert", `{"slug":"task-a","title":"A","labels":["bug"]}`)
			},
			verb:         "remove",
			payload:      `{"id":0}`,
			wantExitCode: 0,
			wantOK:       true,
		},
		{
			name: "set_status_by_slug",
			setup: func(t *testing.T) {
				f.reset(t)
				runCLI(t, "upsert", `{"slug":"task-a","title":"A","labels":["bug"]}`)
			},
			verb:         "set-status",
			payload:      `{"slug":"task-a","status":"active"}`,
			wantExitCode: 0,
			wantOK:       true,
		},
		{
			name: "set_status_by_id",
			setup: func(t *testing.T) {
				f.reset(t)
				runCLI(t, "upsert", `{"slug":"task-a","title":"A","labels":["bug"]}`)
			},
			verb:         "set-status",
			payload:      `{"id":0,"status":"active"}`,
			wantExitCode: 0,
			wantOK:       true,
		},
		// set-status requires the status key and errors on a missing target.
		{
			name: "set_status_absent_status_key_errors",
			setup: func(t *testing.T) {
				f.reset(t)
				runCLI(t, "upsert", `{"slug":"task-a","title":"A","labels":["bug"]}`)
			},
			verb:         "set-status",
			payload:      `{"slug":"task-a"}`,
			wantExitCode: 1,
			wantOK:       false,
			wantError:    "missing required field: status",
		},
		{
			name: "set_status_null_status_clears",
			setup: func(t *testing.T) {
				f.reset(t)
				runCLI(t, "upsert", `{"slug":"task-a","title":"A","labels":["bug"]}`)
				runCLI(t, "set-status", `{"slug":"task-a","status":"active"}`)
			},
			verb:         "set-status",
			payload:      `{"slug":"task-a","status":null}`,
			wantExitCode: 0,
			wantOK:       true,
			assertResult: func(t *testing.T, result map[string]any) {
				// Verify status was actually cleared by doing a get.
				_, getOut := runCLI(t, "get", `{"slug":"task-a"}`)
				var getResult map[string]any
				if err := json.Unmarshal([]byte(getOut), &getResult); err != nil {
					t.Fatalf("failed to parse get output: %v", err)
				}
				task, _ := getResult["task"].(map[string]any)
				if task == nil {
					t.Fatalf("task not found after status clear")
				}
				// status field should be absent (omitempty) or null in the JSON.
				if _, hasStatus := task["status"]; hasStatus {
					t.Errorf("expected status to be absent after null clear, got %v", task["status"])
				}
			},
		},
		{
			name: "set_status_missing_target_errors",
			setup: func(t *testing.T) {
				f.reset(t)
			},
			verb:         "set-status",
			payload:      `{"slug":"nonexistent","status":"active"}`,
			wantExitCode: 1,
			wantOK:       false,
			wantError:    "task not found",
		},
		// A stray key such as "phase" in a set-status payload must error.
		// resolveLookup allows only {slug, id, status} and rejects all others.
		{
			name: "set_status_stray_phase_errors",
			setup: func(t *testing.T) {
				f.reset(t)
				runCLI(t, "upsert", `{"slug":"x","title":"X","labels":["bug"]}`)
			},
			verb:         "set-status",
			payload:      `{"slug":"x","phase":"done","status":"active"}`,
			wantExitCode: 1,
			wantOK:       false,
			wantError:    "unknown field",
		},
		{
			name: "set_deps_by_id",
			setup: func(t *testing.T) {
				f.reset(t)
				runCLI(t, "upsert", `{"slug":"task-a","title":"A","kind":"task","labels":["bug"]}`)
				runCLI(t, "upsert", `{"slug":"task-b","title":"B","kind":"task","labels":["bug"]}`)
			},
			verb:         "set-deps",
			payload:      `{"id":1,"depends_on":["task-a"]}`,
			wantExitCode: 0,
			wantOK:       true,
			assertResult: func(t *testing.T, _ map[string]any) {
				_, out := runCLI(t, "get", `{"slug":"task-b"}`)
				var r map[string]any
				if err := json.Unmarshal([]byte(out), &r); err != nil {
					t.Fatalf("parse: %v", err)
				}
				task, _ := r["task"].(map[string]any)
				deps, _ := task["depends_on"].([]any)
				if len(deps) != 1 || deps[0] != "task-a" {
					t.Errorf("task-b depends_on = %v; want [task-a]", deps)
				}
			},
		},
		{
			name: "set_deps_both_keys_errors",
			setup: func(t *testing.T) {
				f.reset(t)
			},
			verb:         "set-deps",
			payload:      `{"slug":"x","id":1,"depends_on":[]}`,
			wantExitCode: 1,
			wantOK:       false,
			wantError:    "only one of slug, id or handle may be given",
		},
		{
			name:         "get_prints_kept_keys",
			setup:        seedKeptBoard,
			verb:         "get",
			payload:      `{"slug":"a"}`,
			wantExitCode: 0,
			wantOK:       true,
			assertStdout: func(t *testing.T, stdout string) { requireKept(t, printedTask(t, stdout)) },
		},
		{
			name:         "list_full_prints_kept_keys",
			setup:        seedKeptBoard,
			verb:         "list-full",
			wantExitCode: 0,
			wantOK:       true,
			assertStdout: func(t *testing.T, stdout string) {
				decoder := json.NewDecoder(strings.NewReader(stdout))
				decoder.UseNumber()
				var envelope struct {
					Tasks []map[string]any `json:"tasks"`
				}
				if err := decoder.Decode(&envelope); err != nil {
					t.Fatalf("parse: %v; stdout: %s", err, stdout)
				}
				for _, task := range envelope.Tasks {
					if task["slug"] == "a" {
						requireKept(t, task)
						return
					}
				}
				t.Errorf("no task a in %s", stdout)
			},
		},
		{
			name:         "upsert_prints_kept_keys",
			setup:        seedKeptBoard,
			verb:         "upsert",
			payload:      `{"slug":"a","title":"A2"}`,
			wantExitCode: 0,
			wantOK:       true,
			assertStdout: func(t *testing.T, stdout string) { requireKept(t, printedTask(t, stdout)) },
		},
		{
			name:         "promote_prints_kept_keys",
			setup:        seedKeptBoard,
			verb:         "promote",
			payload:      `{"slug":"n"}`,
			wantExitCode: 0,
			wantOK:       true,
			assertStdout: func(t *testing.T, stdout string) { requireKept(t, printedTask(t, stdout)) },
		},
		{
			name:         "merge_prints_kept_keys",
			setup:        seedKeptBoard,
			verb:         "merge",
			payload:      `{"remove_slugs":["b"],"upsert":{"slug":"a","title":"A2"}}`,
			wantExitCode: 0,
			wantOK:       true,
			assertStdout: func(t *testing.T, stdout string) { requireKept(t, printedTask(t, stdout)) },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setup(t)

			var args []string
			args = append(args, tt.verb)
			if tt.payload != "" {
				args = append(args, tt.payload)
			}
			exitCode, stdout := runCLI(t, args...)

			if exitCode != tt.wantExitCode {
				t.Fatalf("exit = %d; want %d; stdout: %s", exitCode, tt.wantExitCode, stdout)
			}

			var result map[string]any
			if err := json.Unmarshal([]byte(stdout), &result); err != nil {
				t.Fatalf("failed to parse output: %v; stdout: %s", err, stdout)
			}

			if ok, _ := result["ok"].(bool); ok != tt.wantOK {
				t.Fatalf("ok = %v; want %v; stdout: %s", ok, tt.wantOK, stdout)
			}

			if tt.wantError != "" {
				if errMsg, _ := result["error"].(string); !strings.Contains(errMsg, tt.wantError) {
					t.Fatalf("error = %q; want substring %q", errMsg, tt.wantError)
				}
			}

			if tt.assertResult != nil {
				tt.assertResult(t, result)
			}

			if tt.assertStdout != nil {
				tt.assertStdout(t, stdout)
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

// stepBoardPathResolution verifies the two board data dir resolution paths in PersistentPreRunE.
// Without --board-path, the CLI uses fabriclayout.BoardDir(hub), derived from lymcwd.Resolve.
// With --board-path, the supplied path takes precedence.
// The fixture's real git repo lets lymcwd.Resolve succeed.
func stepBoardPathResolution(t *testing.T, f *cliFixture) {
	// The fixture's repository is the worktree, and its parent is the hub.
	// lymcwd.Resolve(worktree) derives Hub = topDir.
	// fabriclayout.BoardDir(Hub) is therefore filepath.Join(topDir, fabriclayout.BoltDirName).
	topDir := filepath.Dir(f.cwd)

	expectedBoardDir := fabriclayout.BoardDir(topDir)

	t.Run("no_board_path_resolves_via_paths", func(t *testing.T) {
		// PersistentPreRunE calls lymcwd.Resolve and derives cfg.Path = fabriclayout.BoardDir(topDir).
		// Upsert writes board.json inside that derived board dir.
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
		// --board-path bypasses lymcwd.Resolve and uses the supplied path directly.
		// list is a read-only operation that works under --board-path (no render step),
		// so this subtest verifies redirection by comparing task counts.
		// absOverride is a fresh empty dir with 0 tasks.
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

		// list without --board-path resolves the board through git.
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
		// so the refusal comes from HubRepoURL and names the missing origin remote.
		exitCode, stdout := runCLI(t, "intake", "list")
		if exitCode != 1 || !strings.Contains(stdout, "no usable origin remote") {
			t.Errorf("intake list exit %d, stdout %s; want exit 1 naming the missing origin remote", exitCode, stdout)
		}
	})
}
