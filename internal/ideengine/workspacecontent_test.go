// workspacecontent_test.go covers which beam, directory and command each workspace file's task gets.

package ideengine

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// workspaceTask is the part of a workspace file's task the ide tests read.
type workspaceTask struct {
	Label   string   `json:"label"`
	Type    string   `json:"type"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Options struct {
		Cwd string `json:"cwd"`
	} `json:"options"`
}

// assertBeamStartTask fails the test unless tasksMember holds exactly one beam start process task.
// The task must run command with "beam start beam" in cwd.
func assertBeamStartTask(t *testing.T, tasksMember json.RawMessage, command, beam, cwd string) {
	t.Helper()
	var member struct {
		Tasks []workspaceTask `json:"tasks"`
	}
	if err := json.Unmarshal(tasksMember, &member); err != nil {
		t.Fatalf("decode the tasks member: %v\n%s", err, tasksMember)
	}
	if len(member.Tasks) != 1 {
		t.Fatalf("tasks = %+v; want one", member.Tasks)
	}
	task := member.Tasks[0]
	wantArgs := []string{"beam", "start", beam}
	if task.Label != "beam start" || task.Type != "process" || task.Command != command || !slices.Equal(task.Args, wantArgs) || task.Options.Cwd != cwd {
		t.Errorf("task = %+v; want a process task %q running %q with args %v in %q", task, "beam start", command, wantArgs, cwd)
	}
}

// TestWorkspaceContent is not parallel, nor are its cases: they swap the package's LymBinary seam.
func TestWorkspaceContent(t *testing.T) {
	tiergate.Require(t, 0)
	original := LymBinary
	t.Cleanup(func() { LymBinary = original })

	resolved := func() (string, error) { return "/opt/lym/bin/lym", nil }
	unresolved := func() (string, error) { return "/not/used", errors.New("no lym binary") }
	tests := []struct {
		name        string
		lymBinary   func() (string, error)
		beam        string
		wantBeam    string
		wantCommand string
	}{
		{"HubFileStartsRoot", resolved, "", "root", "/opt/lym/bin/lym"},
		{"BeamFileStartsItsBeam", resolved, "core", "core", "/opt/lym/bin/lym"},
		{"UnresolvedBinaryIsTheBareName", unresolved, "core", "core", "lym"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			LymBinary = tt.lymBinary

			members := WorkspaceContent("/hub", tt.beam, "/hub/anchor")

			if len(members) != 1 {
				t.Fatalf("WorkspaceContent(%q) members = %v; want only tasks", tt.beam, members)
			}
			assertBeamStartTask(t, members["tasks"], tt.wantCommand, tt.wantBeam, "/hub/anchor")
		})
	}
}
