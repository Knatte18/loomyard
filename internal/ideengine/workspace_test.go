// workspace_test.go covers WorkspaceContent, the hook that gives a workspace file its beam start task.
// It also holds the task assertion the hub and beam integration checks share.

package ideengine

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestWorkspaceContent is not parallel: it swaps LymBinary, which the package shares.
func TestWorkspaceContent(t *testing.T) {
	tiergate.Require(t, 0)

	const anchor = "/hub/beam-a/anchor"
	stand := func(path string) func() (string, error) {
		return func() (string, error) { return path, nil }
	}
	tests := []struct {
		name        string
		beam        string
		binary      func() (string, error)
		wantCommand string
		wantArgs    []string
	}{
		{"HubFileStartsRoot", "", stand("/opt/lym"), "/opt/lym", []string{"beam", "start", "root"}},
		{"BeamFileStartsItsSlug", "beam-a", stand("/opt/lym"), "/opt/lym", []string{"beam", "start", "beam-a"}},
		{"ErroredBinaryRunsBareLym", "beam-a", func() (string, error) { return "", errors.New("no binary") }, "lym", []string{"beam", "start", "beam-a"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			original := LymBinary
			LymBinary = tt.binary
			t.Cleanup(func() { LymBinary = original })

			content := WorkspaceContent("/hub", tt.beam, anchor)
			if len(content) != 1 {
				t.Fatalf("WorkspaceContent members = %v; want exactly the tasks member", content)
			}
			raw, ok := content["tasks"]
			if !ok {
				t.Fatalf("WorkspaceContent members = %v; want a tasks member", content)
			}
			assertBeamStartTask(t, raw, tt.wantCommand, tt.wantArgs, anchor)
		})
	}
}

// assertBeamStartTask asserts that the raw tasks member holds exactly one beam start process task.
// The task must run command with args in cwd.
func assertBeamStartTask(t *testing.T, raw json.RawMessage, command string, args []string, cwd string) {
	t.Helper()
	var tasks struct {
		Tasks []struct {
			Label   string   `json:"label"`
			Type    string   `json:"type"`
			Command string   `json:"command"`
			Args    []string `json:"args"`
			Options struct {
				Cwd string `json:"cwd"`
			} `json:"options"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(raw, &tasks); err != nil {
		t.Fatalf("decode the tasks member: %v\n%s", err, raw)
	}
	if len(tasks.Tasks) != 1 {
		t.Fatalf("tasks = %+v; want exactly one beam start task", tasks.Tasks)
	}
	got := tasks.Tasks[0]
	if got.Label != "beam start" || got.Type != "process" || got.Command != command || !slices.Equal(got.Args, args) || got.Options.Cwd != cwd {
		t.Errorf("beam start task = %+v; want a process task running %s %v in %s", got, command, args, cwd)
	}
}
