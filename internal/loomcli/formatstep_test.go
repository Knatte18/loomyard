// formatstep_test.go covers the gate.format switch over the format step, with no git repository behind it.

package loomcli

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestSwitchedByGateFormat pins the gate.format switch over the format step:
// the step runs unless the hub's gate config sets the key false, and a gate config that does not load runs no step.
func TestSwitchedByGateFormat(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// gateYAML is the hub's gate.yaml; empty writes none.
		gateYAML  string
		wantNotes []string
		wantErr   bool
	}{
		{"NoGateConfig", "", []string{"formatted since base"}, false},
		{"KeyOnByDefault", "slots: 2\n", []string{"formatted since base"}, false},
		{"KeyFalse", "slots: 2\nformat: false\n", nil, false},
		{"ConfigRefused", "slots: 0\n", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			board := t.TempDir()
			if tt.gateYAML != "" {
				path := configengine.ConfigFile(board, "gate")
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(tt.gateYAML), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			step := switchedByGateFormat(configengine.Dirs{Anchor: t.TempDir(), Board: board}, func(base string) ([]string, error) {
				return []string{"formatted since " + base}, nil
			})

			notes, err := step("base")
			if (err != nil) != tt.wantErr {
				t.Errorf("step(base) error = %v; want error %v", err, tt.wantErr)
			}
			if !slices.Equal(notes, tt.wantNotes) {
				t.Errorf("step(base) = %q; want %q", notes, tt.wantNotes)
			}
		})
	}
}
