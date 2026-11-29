// workspace_test.go covers WorkspaceContent, the hook that gives each workspace file its beam start task.

package ideengine

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestWorkspaceContent is not parallel, since it swaps the LymBinary seam and restores it.
func TestWorkspaceContent(t *testing.T) {
	tiergate.Require(t, 0)
	original := LymBinary
	t.Cleanup(func() { LymBinary = original })

	const anchor = "/hub/prime/anchor"
	resolved := func() (string, error) { return "/opt/lym/bin/lym", nil }
	tests := []struct {
		name        string
		lym         func() (string, error)
		beam        string
		wantBeam    string
		wantCommand string
	}{
		{"HubFileRunsRootInTheAnchor", resolved, "", "root", "/opt/lym/bin/lym"},
		{"BeamFileRunsItsSlug", resolved, "feature", "feature", "/opt/lym/bin/lym"},
		{"UnresolvedLymRunsBareLym", func() (string, error) { return "", errors.New("no lym path") }, "", "root", "lym"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			LymBinary = tt.lym
			members := WorkspaceContent("/hub", tt.beam, anchor)
			var got struct {
				Version string           `json:"version"`
				Tasks   []map[string]any `json:"tasks"`
			}
			if err := json.Unmarshal(members["tasks"], &got); err != nil {
				t.Fatalf("tasks member is not JSON: %v\n%s", err, members["tasks"])
			}
			want := []map[string]any{{
				"label":        "beam start",
				"type":         "process",
				"command":      tt.wantCommand,
				"args":         []any{"beam", "start", tt.wantBeam},
				"options":      map[string]any{"cwd": anchor},
				"presentation": map[string]any{"reveal": "always", "panel": "new", "echo": true, "focus": true},
			}}
			if got.Version != "2.0.0" || !reflect.DeepEqual(got.Tasks, want) {
				t.Errorf("tasks = %v (version %q); want %v at version 2.0.0", got.Tasks, got.Version, want)
			}
		})
	}
}
