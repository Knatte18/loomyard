// carry_test.go covers the carry of the board entries' run_settings to their new key names and values.

package hubreconcile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// carryBoard lays out a board dir holding boardJSON and a header-only board.yaml under a temp dir, and returns it.
// The board dir is a git checkout with no commit, and no git process runs to make it.
func carryBoard(t *testing.T, boardJSON string) string {
	t.Helper()
	board := filepath.Join(t.TempDir(), "board")
	gitDir := filepath.Join(board, ".git")
	configPath := configengine.ConfigFile(board, "board")
	for _, dir := range []string{filepath.Join(gitDir, "objects"), filepath.Join(gitDir, "refs", "heads"), configengine.ScratchDir(board), filepath.Dir(configPath)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v; want nil", dir, err)
		}
	}
	for path, content := range map[string]string{
		filepath.Join(gitDir, "HEAD"):      "ref: refs/heads/main\n",
		filepath.Join(board, "board.json"): boardJSON,
		configPath:                         configengine.SparseBaseHeader,
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
		}
	}
	return board
}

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
			board := carryBoard(t, tt.boardJSON)
			if tt.blockedOutput {
				if err := os.MkdirAll(filepath.Join(board, "README.md", "in-the-way"), 0o755); err != nil {
					t.Fatalf("block the rendered readme: %v", err)
				}
			}

			if got := carryMovedRunSettings(board, "build", walkHooks{}, nil); got != tt.wantSkipped {
				t.Errorf("carryMovedRunSettings() skipped = %v; want %v", got, tt.wantSkipped)
			}

			if got, err := os.ReadFile(filepath.Join(board, "board.json")); err != nil || string(got) != tt.boardJSON {
				t.Errorf("board.json = %q, %v; want it left as %q", got, err, tt.boardJSON)
			}
		})
	}
}

// TestCarryMovedRunSettings_RenamedBeamValuesAreRewritten does not call t.Parallel:
// it keeps the board write off git with t.Setenv.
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
		{"autonomy_unattended", `"autonomy":"unattended"`, map[string]any{"autonomy": "on"}, []string{"autonomy: unattended"}},
		{"autonomy_halts", `"autonomy":"halts"`, map[string]any{"autonomy": "off"}, []string{"autonomy: halts"}},
		{"autonomy_full", `"autonomy":"full"`, map[string]any{"autonomy": "on"}, []string{"autonomy: full"}},
		{"autonomy_false", `"autonomy":false`, map[string]any{"autonomy": "off"}, []string{"autonomy: false"}},
		{"autonomy_true", `"autonomy":true`, map[string]any{"autonomy": "off"}, []string{"autonomy: true"}},
		{
			"pull_request_merge_in_is_dropped", `"autonomy":"unattended","pull_request":"merge-in"`,
			map[string]any{"autonomy": "on"},
			[]string{"autonomy: unattended", "pull_request: merge-in"},
		},
		{
			"pull_request_merge_in_alone_leaves_an_accepted_empty_beam", `"pull_request":"merge-in"`,
			map[string]any{},
			[]string{"pull_request: merge-in"},
		},
		{
			"both_keys", `"autonomy":"unattended","pull_request":"merge"`,
			map[string]any{"pull_request": "trail", "autonomy": "on"},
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
			board := carryBoard(t, `{"version":1,"entries":[{"id":0,"slug":"task-a","title":"A","kind":"task",`+
				`"run_settings":{"beam":{`+tt.beam+`}}}]}`)

			if skipped := carryMovedRunSettings(board, "build", walkHooks{}, nil); skipped {
				t.Fatalf("carryMovedRunSettings() skipped = true; want the carry done")
			}

			data, err := os.ReadFile(filepath.Join(board, "board.json"))
			if err != nil {
				t.Fatalf("read board.json: %v", err)
			}
			var written struct {
				Entries []struct {
					RunSettings map[string]any `json:"run_settings"`
				} `json:"entries"`
			}
			if err := json.Unmarshal(data, &written); err != nil || len(written.Entries) != 1 {
				t.Fatalf("parse board.json %s: %v", data, err)
			}
			settings := written.Entries[0].RunSettings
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
