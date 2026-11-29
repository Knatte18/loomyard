// workspacecontent_test.go covers the extra members the ide module gives a generated workspace file.

package ideengine

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestWorkspaceContent pins the beam, directory and command of the workspace file's task.
// It is not parallel, since it swaps the package's LymBinary seam.
func TestWorkspaceContent(t *testing.T) {
	tiergate.Require(t, 0)
	original := LymBinary
	t.Cleanup(func() { LymBinary = original })

	resolved := func() (string, error) { return "/opt/lym/bin/lym", nil }
	tests := []struct {
		name        string
		lymBinary   func() (string, error)
		beam        string
		wantCommand string
		wantArgs    []string
	}{
		{"HubFileStartsTheRootBeam", resolved, "", "/opt/lym/bin/lym", []string{"beam", "start", "root"}},
		{"BeamFileStartsItsBeam", resolved, "b", "/opt/lym/bin/lym", []string{"beam", "start", "b"}},
		{
			"UnresolvedBinaryFallsBackToBareName",
			func() (string, error) { return "/partial/lym", errors.New("no lym binary") },
			"b", "lym", []string{"beam", "start", "b"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			LymBinary = tt.lymBinary

			members := WorkspaceContent("/hub", tt.beam, "/hub/anchor")

			var got struct {
				Tasks []struct {
					Command string   `json:"command"`
					Args    []string `json:"args"`
					Options struct {
						Cwd string `json:"cwd"`
					} `json:"options"`
				} `json:"tasks"`
			}
			if err := json.Unmarshal(members["tasks"], &got); err != nil {
				t.Fatalf("WorkspaceContent(%q) tasks member is not JSON: %v\n%s", tt.beam, err, members["tasks"])
			}
			if len(members) != 1 || len(got.Tasks) != 1 {
				t.Fatalf("WorkspaceContent(%q) = %s; want the tasks member alone, holding one task", tt.beam, members)
			}
			task := got.Tasks[0]
			if task.Command != tt.wantCommand || !slices.Equal(task.Args, tt.wantArgs) || task.Options.Cwd != "/hub/anchor" {
				t.Errorf("WorkspaceContent(%q) task = %+v; want command %q, args %v and cwd /hub/anchor", tt.beam, task, tt.wantCommand, tt.wantArgs)
			}
		})
	}
}
