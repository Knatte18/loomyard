// workspacecontent_test.go covers the task WorkspaceContent puts in a workspace file.

package ideengine

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestWorkspaceContent is not parallel, nor are its rows: each swaps the package-level LymBinary.
func TestWorkspaceContent(t *testing.T) {
	tiergate.Require(t, 0)
	original := LymBinary
	t.Cleanup(func() { LymBinary = original })

	resolved := func() (string, error) { return "/opt/lym/bin/lym", nil }
	unresolved := func() (string, error) { return "", errors.New("no lym binary") }
	tests := []struct {
		name        string
		lymBinary   func() (string, error)
		beam        string
		wantCommand string
		wantArgs    []string
	}{
		{"HubFileStartsTheRoot", resolved, "", "/opt/lym/bin/lym", []string{"beam", "start", "root"}},
		{"BeamFileStartsItsBeam", resolved, "alpha", "/opt/lym/bin/lym", []string{"beam", "start", "alpha"}},
		{"UnresolvedBinaryRunsFromPATH", unresolved, "alpha", "lym", []string{"beam", "start", "alpha"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			LymBinary = tt.lymBinary

			members := WorkspaceContent("/hub", tt.beam, "/hub/anchor")

			var got struct {
				Tasks []workspaceTask `json:"tasks"`
			}
			if err := json.Unmarshal(members["tasks"], &got); err != nil {
				t.Fatalf("tasks member is not JSON: %v\n%s", err, members["tasks"])
			}
			if len(members) != 1 || len(got.Tasks) != 1 {
				t.Fatalf("WorkspaceContent() = %d members holding %d tasks; want the tasks member alone, holding one task", len(members), len(got.Tasks))
			}
			task := got.Tasks[0]
			if task.Command != tt.wantCommand || !slices.Equal(task.Args, tt.wantArgs) || task.Options.Cwd != "/hub/anchor" {
				t.Errorf("task = %q %q in %q; want %q %q in %q", task.Command, task.Args, task.Options.Cwd, tt.wantCommand, tt.wantArgs, "/hub/anchor")
			}
		})
	}
}

// workspaceTask is the part of a workspace file's task the tests read.
type workspaceTask struct {
	Label   string   `json:"label"`
	Type    string   `json:"type"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Options struct {
		Cwd string `json:"cwd"`
	} `json:"options"`
}
