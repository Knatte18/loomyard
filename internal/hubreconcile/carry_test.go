// carry_test.go covers the once-per-machine carry of the board entries' beam settings into the hub's worktrees.

package hubreconcile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// carryHub lays out a board dir holding boardJSON, and a prime and one worktree called task-a, under a temp dir.
// The board dir is a git checkout with no commit, laid out by hand so no git process runs.
// It returns the walk geometry and the hub's code worktrees, the prime first.
func carryHub(t *testing.T, boardJSON string) (Geometry, []fabriclayout.CodeWorktree) {
	t.Helper()
	hub := t.TempDir()
	geom := Geometry{BoardDir: filepath.Join(hub, "board")}
	prime := filepath.Join(hub, "prime")
	task := filepath.Join(hub, "task-a")
	gitDir := filepath.Join(geom.BoardDir, ".git")
	for _, dir := range []string{filepath.Join(gitDir, "objects"), filepath.Join(gitDir, "refs", "heads"), configengine.ScratchDir(geom.BoardDir), filepath.Join(prime, "_lym"), filepath.Join(task, "_lym")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v; want nil", dir, err)
		}
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(HEAD) = %v; want nil", err)
	}
	if err := os.WriteFile(filepath.Join(geom.BoardDir, "board.json"), []byte(boardJSON), 0o644); err != nil {
		t.Fatalf("WriteFile(board.json) = %v; want nil", err)
	}
	return geom, []fabriclayout.CodeWorktree{{Path: prime, Anchor: prime, Main: true}, {Path: task, Anchor: task}}
}

// TestCarryMovedRunSettings_FailedBoardWriteIsSkippedAndLeavesTheBoard pins when the carry leaves board.json alone.
// A carry that cannot read the board is skipped with board.json as it was.
// A board with no old key is never written.
func TestCarryMovedRunSettings_FailedBoardWriteIsSkippedAndLeavesTheBoard(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name      string
		boardJSON string
		// blockedOutput puts a directory at the rendered readme's path, so any render fails.
		blockedOutput bool
		wantSkipped   bool
	}{
		{name: "an unparseable board", boardJSON: `{not json`, wantSkipped: true},
		{
			name: "a board with no old key is not written",
			boardJSON: `{"version":1,"entries":[{"id":0,"slug":"task-a","title":"A","kind":"task",` +
				`"run_settings":{"loom":{"code":{"max_bounces":2}}}}]}`,
			blockedOutput: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			geom, _ := carryHub(t, tt.boardJSON)
			configPath := configengine.ConfigFile(geom.BoardDir, "board")
			if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
				t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(configPath), err)
			}
			if err := os.WriteFile(configPath, []byte(configengine.SparseBaseHeader), 0o644); err != nil {
				t.Fatalf("WriteFile(%q) = %v; want nil", configPath, err)
			}
			if tt.blockedOutput {
				if err := os.MkdirAll(filepath.Join(geom.BoardDir, "README.md", "in-the-way"), 0o755); err != nil {
					t.Fatalf("block the rendered readme: %v", err)
				}
			}

			if got := carryMovedRunSettings(geom.BoardDir, "build", walkHooks{}, nil); got != tt.wantSkipped {
				t.Errorf("carryMovedRunSettings() skipped = %v; want %v", got, tt.wantSkipped)
			}

			if got, err := os.ReadFile(filepath.Join(geom.BoardDir, "board.json")); err != nil || string(got) != tt.boardJSON {
				t.Errorf("board.json = %q, %v; want it left as %q", got, err, tt.boardJSON)
			}
		})
	}
}

// TestCarryMovedRunSettings_RenamedBeamValuesAreRewritten does not call t.Parallel:
// it keeps the board write off git with t.Setenv.
// Its machine already carried the per-task settings, so only the board carry can rename the entry's value.
func TestCarryMovedRunSettings_RenamedBeamValuesAreRewritten(t *testing.T) {
	tiergate.Require(t, 0)
	t.Setenv("BOARD_SKIP_GIT", "1")
	tests := []struct {
		name string
		// beam is the entry's beam run settings, as the members of a JSON object.
		beam string
		want map[string]any
		// wantRenames are the renames the mailed line must tell, in order.
		wantRenames []string
	}{
		{"pull_request_on", `"pull_request":"on"`, map[string]any{"pull_request": "review"}, []string{"pull_request: on"}},
		{"pull_request_merge", `"pull_request":"merge"`, map[string]any{"pull_request": "trail"}, []string{"pull_request: merge"}},
		{"autonomy_unattended", `"autonomy":"unattended"`, map[string]any{"autonomy": "full"}, []string{"autonomy: unattended"}},
		{"autonomy_off", `"autonomy":"off"`, map[string]any{"autonomy": "halts"}, []string{"autonomy: off"}},
		{"autonomy_false", `"autonomy":false`, map[string]any{"autonomy": "halts"}, []string{"autonomy: false"}},
		{"autonomy_true", `"autonomy":true`, map[string]any{"autonomy": "halts"}, []string{"autonomy: true"}},
		{
			"pull_request_merge_in_is_dropped", `"autonomy":"unattended","pull_request":"merge-in"`,
			map[string]any{"autonomy": "full"},
			[]string{"autonomy: unattended", "pull_request: merge-in"},
		},
		{
			"pull_request_merge_in_alone_leaves_an_accepted_empty_beam", `"pull_request":"merge-in"`,
			map[string]any{},
			[]string{"pull_request: merge-in"},
		},
		{
			"both_keys", `"autonomy":"unattended","pull_request":"merge"`,
			map[string]any{"pull_request": "trail", "autonomy": "full"},
			[]string{"pull_request: merge", "autonomy: unattended"},
		},
	}
	var mailed string
	t.Cleanup(InstallNotifier(func(_, line string) (bool, error) {
		mailed = line
		return true, nil
	}))
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mailed = ""
			geom, _ := carryHub(t, `{"version":1,"entries":[{"id":0,"slug":"task-a","title":"A","kind":"task",`+
				`"run_settings":{"beam":{`+tt.beam+`}}}]}`)
			configPath := configengine.ConfigFile(geom.BoardDir, "board")
			marker := geom.carriedMarker(dobbyengine.PerTaskSettingsReinterpretationID)
			for path, content := range map[string]string{configPath: configengine.SparseBaseHeader, marker: ""} {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
				}
			}

			if skipped := carryMovedRunSettings(geom.BoardDir, "build", walkHooks{}, nil); skipped {
				t.Fatalf("carryMovedRunSettings() skipped = true; want the carry done")
			}

			data, err := os.ReadFile(filepath.Join(geom.BoardDir, "board.json"))
			if err != nil {
				t.Fatalf("read board.json: %v", err)
			}
			var board struct {
				Entries []struct {
					RunSettings map[string]any `json:"run_settings"`
				} `json:"entries"`
			}
			if err := json.Unmarshal(data, &board); err != nil || len(board.Entries) != 1 {
				t.Fatalf("parse board.json %s: %v", data, err)
			}
			settings := board.Entries[0].RunSettings
			if want := map[string]any{"beam": tt.want}; !reflect.DeepEqual(settings, want) {
				t.Errorf("run_settings = %v; want %v", settings, want)
			}
			rest := mailed
			for _, rename := range tt.wantRenames {
				_, after, found := strings.Cut(rest, rename)
				if !found {
					t.Errorf("mailed = %q; want the renames %q in order", mailed, tt.wantRenames)
					break
				}
				rest = after
			}
			if _, err := configreg.PrepareRunSettings(settings); err != nil {
				t.Errorf("PrepareRunSettings(%v) error = %v; want the next seed to accept it", settings, err)
			}
		})
	}
}

// TestCarryMovedRunSettings_EntryCarriesRunWhenTheAccountLetterListDoesNotRead does not call t.Parallel:
// it keeps the board write off git with t.Setenv.
// An entry carry's marker is already committed, so no later walk reruns it.
func TestCarryMovedRunSettings_EntryCarriesRunWhenTheAccountLetterListDoesNotRead(t *testing.T) {
	tiergate.Require(t, 0)
	t.Setenv("BOARD_SKIP_GIT", "1")
	geom, _ := carryHub(t, `{"version":1,"entries":[{"id":0,"slug":"task-a","title":"A","kind":"task",`+
		`"run_settings":{"drift":{"judge_ask_parent":false}}}]}`)
	letterFile := configengine.ConfigFile(geom.BoardDir, beamsetting.AccountLettersModule)
	for path, content := range map[string]string{
		configengine.ConfigFile(geom.BoardDir, "board"): configengine.SparseBaseHeader,
		letterFile: beamsetting.AccountLettersKey + ": 5\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
		}
	}
	dropDrift := func(settings map[string]any) (map[string]any, []string) {
		delete(settings, "drift")
		return settings, []string{"drift.judge_ask_parent: false dropped"}
	}
	t.Cleanup(InstallNotifier(func(_, _ string) (bool, error) { return true, nil }))

	if skipped := carryMovedRunSettings(geom.BoardDir, "build", walkHooks{}, []entryCarry{dropDrift}); !skipped {
		t.Errorf("carryMovedRunSettings() skipped = false; want true, so a later walk renames the account numbers")
	}

	data, err := os.ReadFile(filepath.Join(geom.BoardDir, "board.json"))
	if err != nil {
		t.Fatalf("read board.json: %v", err)
	}
	var board struct {
		Entries []struct {
			RunSettings map[string]any `json:"run_settings"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(data, &board); err != nil || len(board.Entries) != 1 {
		t.Fatalf("parse board.json %s: %v", data, err)
	}
	if _, kept := board.Entries[0].RunSettings["drift"]; kept {
		t.Errorf("run_settings = %v; want the entry carry to have dropped drift", board.Entries[0].RunSettings)
	}
}

func TestCarryBeamTaskSettings_RunsOncePerMachine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	geom, worktrees := carryHub(t, `{"version":1,"entries":[{"id":0,"slug":"task-a","title":"A","kind":"task",`+
		`"run_settings":{"beam":{"pull_request":"trail"}}}]}`)
	local := configengine.LocalFile(worktrees[1].Anchor, "beam")

	carryBeamTaskSettings(geom, worktrees, "build")

	if got, err := os.ReadFile(local); err != nil || !strings.Contains(string(got), "pull_request: trail") {
		t.Fatalf("local beam.yaml = %q, %v after the first carry; want it to set pull_request: trail", got, err)
	}
	if _, err := os.Stat(geom.carriedMarker(dobbyengine.PerTaskSettingsReinterpretationID)); err != nil {
		t.Errorf("Stat(marker) = %v; want the marker written", err)
	}

	if err := os.Remove(local); err != nil {
		t.Fatalf("Remove(%q) = %v; want nil", local, err)
	}
	carryBeamTaskSettings(geom, worktrees, "build")

	if _, err := os.Stat(local); !os.IsNotExist(err) {
		t.Errorf("Stat(local beam.yaml) = %v after the second carry; want the file still absent beside the marker", err)
	}
}

func TestCarryBeamTaskSettings_UnreadableBoardLeavesNoMarker(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	geom, worktrees := carryHub(t, `{not json`)

	carryBeamTaskSettings(geom, worktrees, "build")

	if _, err := os.Stat(geom.carriedMarker(dobbyengine.PerTaskSettingsReinterpretationID)); !os.IsNotExist(err) {
		t.Errorf("Stat(marker) = %v; want no marker, so the next walk tries again", err)
	}
}
