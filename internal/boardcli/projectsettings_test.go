// projectsettings_test.go tests a plain project's run_settings on the upsert verb.
// The step runs from TestCLI in cli_test.go.

package boardcli_test

import (
	"strings"
	"testing"
)

// stepProjectRunSettings pins that a plain project's run_settings take a per-task beam key and refuse every other key.
// A refusal names the project, the offending key and the per-task keys, and writes nothing.
// A beam project still refuses run_settings.
func stepProjectRunSettings(t *testing.T, f *cliFixture) {
	const project = `{"slug":"grp","title":"Group","kind":"project","labels":["bug"],"run_settings":%s}`
	wantKeys := []string{"pull_request", "land_notice", "autonomy", "run_watch", "window_placement", "plan_ahead", "way forward"}

	t.Run("a per-task beam key is stored", func(t *testing.T) {
		f.reset(t)
		runJSON(t, 0, "upsert", strings.Replace(project, "%s", `{"beam":{"autonomy":"halts"}}`, 1))
		stored, _ := runJSON(t, 0, "get", `{"slug":"grp"}`)["task"].(map[string]any)
		beam, _ := stored["run_settings"].(map[string]any)["beam"].(map[string]any)
		if beam["autonomy"] != "halts" {
			t.Errorf("stored run_settings = %v; want beam.autonomy halts", stored["run_settings"])
		}
	})

	refusals := []struct {
		name, settings string
		want           []string
	}{
		{"a beam key that is no per-task key", `{"beam":{"max_runs":2}}`, append([]string{`"grp"`, "beam.max_runs"}, wantKeys...)},
		{"another module", `{"loom":{"review":{"max_bounces":2}}}`, append([]string{`"grp"`, `"loom"`}, wantKeys...)},
		{"the account", `{"beam":{"account":"2"}}`, []string{"beam.account", "account field"}},
	}
	for _, tt := range refusals {
		t.Run("upsert refuses "+tt.name, func(t *testing.T) {
			f.reset(t)
			message, _ := runJSON(t, 1, "upsert", strings.Replace(project, "%s", tt.settings, 1))["error"].(string)
			for _, text := range tt.want {
				if !strings.Contains(message, text) {
					t.Errorf("error %q lacks %q", message, text)
				}
			}
			if stored := runJSON(t, 0, "get", `{"slug":"grp"}`)["task"]; stored != nil {
				t.Errorf("stored project = %v; want the refused upsert to write nothing", stored)
			}
		})
	}

	t.Run("a beam project still refuses run_settings", func(t *testing.T) {
		f.reset(t)
		seedBoardFile(t, f.cwd, `{"version":1,"entries":[{"id":0,"slug":"bm","title":"Beam","kind":"project","labels":["bug"],"beam":true}]}`)
		message, _ := runJSON(t, 1, "upsert", `{"slug":"bm","run_settings":{"beam":{"autonomy":"halts"}}}`)["error"].(string)
		for _, text := range []string{`"bm"`, "run_settings", "beam.yaml"} {
			if !strings.Contains(message, text) {
				t.Errorf("error %q lacks %q", message, text)
			}
		}
	})
}
