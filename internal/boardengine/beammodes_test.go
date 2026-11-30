// beammodes_test.go pins how a render reads the beam modes through the installed reader.

package boardengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRenderToDisk_ReadsTheInstalledBeamModes pins that a render asks the installed reader for the open beams alone.
// A done beam and a plain project are left out.
// It pins that a reader's failure still renders the README.
// It installs the process-wide reader, so it does not run in parallel.
func TestRenderToDisk_ReadsTheInstalledBeamModes(t *testing.T) {
	tiergate.Require(t, 0)
	done := boardengine.StatusDone
	tasks := []boardengine.Task{
		{ID: 0, Handle: "P1", Slug: "beam-a", Title: "Beam A", Kind: boardengine.KindProject, Beam: true},
		{ID: 1, Handle: "P2", Slug: "beam-b", Title: "Beam B", Kind: boardengine.KindProject, Beam: true},
		{ID: 2, Handle: "P3", Slug: "beam-done", Title: "Beam done", Kind: boardengine.KindProject, Beam: true, Status: &done},
		{ID: 3, Handle: "P4", Slug: "grouping", Title: "Grouping", Kind: boardengine.KindProject},
	}
	tests := []struct {
		name string
		// readErr is the reader's error, nil for a read that answers.
		readErr error
	}{
		{name: "a read that answers"},
		{name: "a failed read", readErr: errors.New("no prime")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotBeams []string
			boardengine.InstallBeamModeReader(func(boardDir string, beams []string) (boardengine.BeamModes, error) {
				gotBeams = beams
				return boardengine.BeamModes{Beams: map[string]boardengine.BeamMode{}}, tt.readErr
			})
			t.Cleanup(func() { boardengine.InstallBeamModeReader(nil) })

			dir := t.TempDir()
			out := boardengine.Config{Readme: "README.md", DesignPrefix: "proposal-"}.Outputs()
			if err := boardengine.RenderToDisk(dir, tasks, "", nil, out, renderTime); err != nil {
				t.Fatalf("RenderToDisk() = %v; want nil", err)
			}
			if want := []string{"beam-a", "beam-b"}; !slices.Equal(gotBeams, want) {
				t.Errorf("reader beams = %v; want %v", gotBeams, want)
			}
			if _, err := os.Stat(filepath.Join(dir, "README.md")); err != nil {
				t.Errorf("stat README.md = %v; want the rendered README", err)
			}
		})
	}
}
