// formatstep_test.go covers the gate config's switches over the format step, with no git repository behind it.

package loomcli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestSwitchedByGateConfig pins which parts of the format step the hub's gate config runs, and their order.
// A gate config that does not load runs none.
func TestSwitchedByGateConfig(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const removed, formatted = "imports removed since base", "formatted since base"
	tests := []struct {
		name string
		// gateYAML is the hub's gate.yaml; empty writes none.
		gateYAML string
		// removeErr is what the removal fails with.
		removeErr error
		wantNotes []string
		wantErr   bool
	}{
		{"NoGateConfig_FormatsAlone", "", nil, []string{formatted}, false},
		{"Defaults_FormatAlone", "slots: 2\n", nil, []string{formatted}, false},
		{"FormatFalse_RunsNothing", "slots: 2\nformat: false\n", nil, nil, false},
		{"RemoveTrue_RemovesThenFormats", "slots: 2\nunused_imports: {remove: true}\n", nil, []string{removed, formatted}, false},
		{"RemoveTrueFormatFalse_RemovesAlone", "slots: 2\nformat: false\nunused_imports: {remove: true}\n", nil, []string{removed}, false},
		{"AFailedRemoval_StillFormats", "slots: 2\nunused_imports: {remove: true}\n", errors.New("git failed"), []string{removed, formatted}, true},
		{"ConfigRefused_RunsNothing", "slots: 0\n", nil, nil, true},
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
			removeImports := func(_ context.Context, _ gateslot.Config, base string) ([]string, error) {
				return []string{"imports removed since " + base}, tt.removeErr
			}
			format := func(_ context.Context, base string) ([]string, error) {
				return []string{"formatted since " + base}, nil
			}
			step := switchedByGateConfig(configengine.Dirs{Anchor: t.TempDir(), Board: board}, removeImports, format)

			notes, err := step(context.Background(), "base")
			if (err != nil) != tt.wantErr {
				t.Errorf("step(base) error = %v; want error %v", err, tt.wantErr)
			}
			if !slices.Equal(notes, tt.wantNotes) {
				t.Errorf("step(base) = %q; want %q", notes, tt.wantNotes)
			}
		})
	}
}
