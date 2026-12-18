// account_test.go tests an entry's account field on the upsert and promote verbs.
// The step runs from TestCLI in cli_test.go.

package boardcli_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// writeFile writes content to path, creating its directory.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create the directory of %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// stepAccount pins the account field on upsert and promote --account.
// default, auto, a letter and a legacy number, as text or a JSON number, are stored as text.
// A malformed value, a number above 26 and a beam project's value are refused with their ways forward.
// So is a letter, or a legacy number, whose account the owner machine does not register;
// it sets HOME and XDG_STATE_HOME for the registry.
// Another machine's write of that number is stored.
// run_settings and a run profile refuse beam.account naming the account field, and a task session's change is refused.
// A change on an entry a run holds returns the notice naming lym claude account set.
func stepAccount(t *testing.T, f *cliFixture) {
	boardDir := fabriclayout.BoardDir(filepath.Dir(f.cwd))
	// The accounts are registered under HOME and XDG_STATE_HOME, which stay set for every subtest of the step.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	// The accounts 1 and 2 are registered on this machine, outside the board a reset empties.
	keeper, ok := shuttleengines.AccountKeeper(configengine.Dirs{}, shuttleengine.Worktree{})
	if !ok {
		t.Fatal("AccountKeeper() found none")
	}
	for _, number := range []int{1, 2} {
		if err := keeper.RegisterAccount(number); err != nil {
			t.Fatalf("RegisterAccount(%d) = %v; want nil", number, err)
		}
	}
	// wantRefusal fails unless result is a refusal whose error holds every text of want.
	wantRefusal := func(t *testing.T, result map[string]any, want ...string) {
		t.Helper()
		message, _ := result["error"].(string)
		for _, text := range want {
			if !strings.Contains(message, text) {
				t.Errorf("error %q lacks %q", message, text)
			}
		}
	}
	// storedAccount returns the account the board stores for slug.
	storedAccount := func(t *testing.T, slug string) any {
		t.Helper()
		task, _ := runJSON(t, 0, "get", `{"slug":"`+slug+`"}`)["task"].(map[string]any)
		return task["account"]
	}
	const task = `{"slug":"acc","title":"A","kind":"task","labels":["bug"],"account":%s}`
	const note = `{"slug":"n","title":"N","labels":["bug"]}`

	stores := []struct {
		name, value, want string
	}{
		{"default", `"default"`, "default"},
		{"auto", `"auto"`, "auto"},
		{"a registered legacy number", `"2"`, "2"},
		{"a registered legacy number as a JSON number", `2`, "2"},
		{"a registered letter", `"B"`, "B"},
	}
	t.Run("upsert and promote --account store each valid form as text", func(t *testing.T) {
		f.reset(t)
		notes := make([]string, len(stores))
		for i := range stores {
			notes[i] = fmt.Sprintf(`{"slug":"promoted-%d","title":"N","labels":["bug"]}`, i)
		}
		mustUpsertBatch(t, notes...)
		for i, tt := range stores {
			runJSON(t, 0, "upsert", fmt.Sprintf(`{"slug":"upserted-%d","title":"A","kind":"task","labels":["bug"],"account":%s}`, i, tt.value))
			runJSON(t, 0, "promote", fmt.Sprintf(`{"slug":"promoted-%d"}`, i), "--account", tt.want)
		}
		stored := map[string]any{}
		for _, entry := range runJSON(t, 0, "list-full")["tasks"].([]any) {
			listed := entry.(map[string]any)
			stored[listed["slug"].(string)] = listed["account"]
		}
		for i, tt := range stores {
			for _, verb := range []string{"upserted", "promoted"} {
				if got := stored[fmt.Sprintf("%s-%d", verb, i)]; got != tt.want {
					t.Errorf("stored account of the entry %s with %s = %v; want %q", verb, tt.name, got, tt.want)
				}
			}
		}
	})

	const formsWayForward = "auto, a letter A to Z, or a legacy account number 1 to 26"
	refusals := []struct {
		name, value string
		want        []string
	}{
		{"zero", `0`, []string{`"0"`, formsWayForward}},
		{"a negative number", `-1`, []string{`"-1"`, formsWayForward}},
		{"a word", `"two"`, []string{`"two"`, formsWayForward}},
		{"a number above 26", `"27"`, []string{`"27"`, "claude.account_letters"}},
		{"a letter the owner machine does not register", `"C"`, []string{"account C maps to number 3", "does not register", "the registered numbers are 1, 2", "auto", "lym claude account register 3"}},
		{"a legacy number the owner machine does not register", `"3"`, []string{"account C maps to number 3", "does not register", "the registered numbers are 1, 2", "auto", "lym claude account register 3"}},
	}
	typeRefusals := []struct {
		name, value string
		want        []string
	}{
		{"a fraction", `1.5`, []string{"1.5", "a letter A to Z"}},
		{"a value that is neither text nor a number", `true`, []string{"account must be text or a number"}},
	}
	t.Run("a refused account writes nothing", func(t *testing.T) {
		f.reset(t)
		mustUpsert(t, note)
		for _, tt := range refusals {
			t.Run("upsert refuses "+tt.name, func(t *testing.T) {
				wantRefusal(t, runJSON(t, 1, "upsert", fmt.Sprintf(task, tt.value)), tt.want...)
			})
			t.Run("promote --account refuses "+tt.name, func(t *testing.T) {
				wantRefusal(t, runJSON(t, 1, "promote", `{"slug":"n"}`, "--account", strings.Trim(tt.value, `"`)), tt.want...)
			})
		}
		for _, tt := range typeRefusals {
			t.Run("upsert refuses "+tt.name, func(t *testing.T) {
				wantRefusal(t, runJSON(t, 1, "upsert", fmt.Sprintf(task, tt.value)), tt.want...)
			})
		}
		if task := runJSON(t, 0, "get", `{"slug":"acc"}`)["task"]; task != nil {
			t.Errorf("stored task = %v; want the refused upserts to write nothing", task)
		}
		if got, _ := runJSON(t, 0, "get", `{"slug":"n"}`)["task"].(map[string]any); got["kind"] != boardengine.KindNote {
			t.Errorf("entry n = %v; want the refused promotes to leave it a note", got)
		}
	})

	t.Run("another machine's write of an unregistered number is stored", func(t *testing.T) {
		f.reset(t)
		seedBoardFile(t, f.cwd, `{"version":1,"prime_owner":"elsewhere-machine","entries":[]}`)
		runJSON(t, 0, "upsert", fmt.Sprintf(task, `"3"`))
		if got := storedAccount(t, "acc"); got != "3" {
			t.Errorf("stored account = %v; want 3", got)
		}
	})

	t.Run("a beam project refuses an account naming its beam.yaml", func(t *testing.T) {
		f.reset(t)
		seedBoardFile(t, f.cwd, `{"version":1,"entries":[{"id":0,"slug":"bm","title":"Beam","kind":"project","labels":["bug"],"beam":true}]}`)
		wantRefusal(t, runJSON(t, 1, "upsert", `{"slug":"bm","account":"2"}`), `"bm"`, "lym config beam --set account=<value>")
	})

	t.Run("run_settings refuse beam.account naming the account field", func(t *testing.T) {
		f.reset(t)
		wantRefusal(t, runJSON(t, 1, "upsert", `{"slug":"rs","title":"R","kind":"task","labels":["bug"],"run_settings":{"beam":{"account":"2"}}}`), "beam.account", "account field")
	})

	t.Run("a run profile holding beam.account is refused naming the account field", func(t *testing.T) {
		f.reset(t)
		writeFile(t, configengine.ConfigFile(boardDir, "profiles"), "acct:\n  darn:\n    beam:\n      account: \"2\"\n")
		wantRefusal(t, runJSON(t, 1, "upsert", `{"slug":"p","title":"P","kind":"task","labels":["bug"],"profile":"acct"}`), "beam.account", "account field")
	})

	t.Run("a task session's change is refused through either verb", func(t *testing.T) {
		f.reset(t)
		runJSON(t, 0, "upsert", fmt.Sprintf(task, `"2"`))
		mustUpsert(t, note)
		t.Setenv(agentname.StrandNameEnv, "ly:task-a:loom")
		runJSON(t, 0, "upsert", fmt.Sprintf(task, `"2"`))
		wantRefusal(t, runJSON(t, 1, "upsert", fmt.Sprintf(task, `"auto"`)), "ly:task-a:loom", "account change")
		wantRefusal(t, runJSON(t, 1, "promote", `{"slug":"n"}`, "--account", "1"), "ly:task-a:loom", "account change")
	})

	t.Run("a change on an entry a run holds returns the notice", func(t *testing.T) {
		f.reset(t)
		runJSON(t, 0, "upsert", fmt.Sprintf(task, `"2"`))
		runJSON(t, 0, "set-status", `{"slug":"acc","status":"`+boardengine.RunStatus("running", "Worktree-Create")+`"}`)
		result := runJSON(t, 0, "upsert", `{"slug":"acc","account":"1"}`)
		if notice, _ := result["notice"].(string); !strings.Contains(notice, "lym claude account set") {
			t.Errorf("notice = %q; want it to name lym claude account set", notice)
		}
	})
}
