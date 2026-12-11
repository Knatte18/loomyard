// tenting_test.go covers the hub's Tenting seam where it needs no hub:
// what it reads of an orch from the orch's state and the launch record that state names.

package creelcli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/orchroute"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestHubTenting_ReadsTheOrchsLaunchRecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		orch string
		// record is the run.json of the run the prime orch's state names; empty writes no orch state.
		record string
		want   bool
	}{
		{"APrimeOrchWithNoStateIsUntented", "repo:orch", "", false},
		{"ABeamOrchWithNoStateIsUntented", "repo:beam:orch", "", false},
		{"AnOrchWhoseLaunchRanInATentIsTented", "repo:orch", `{"tented":true}`, true},
		{"AnOrchWhoseLaunchRanOutsideEveryTentIsUntented", "repo:orch", `{}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			hubPath := filepath.Join(t.TempDir(), "repo-LYMHUB")
			if err := os.MkdirAll(filepath.Join(hubPath, "repo"), 0o755); err != nil {
				t.Fatalf("MkdirAll() = %v", err)
			}
			if tt.record != "" {
				location, err := lymcwd.NamedWorktree(hubPath, "repo")
				if err != nil {
					t.Fatalf("NamedWorktree() = %v", err)
				}
				runDir := t.TempDir()
				if err := os.WriteFile(filepath.Join(runDir, "run.json"), []byte(tt.record), 0o644); err != nil {
					t.Fatalf("WriteFile() = %v", err)
				}
				if err := orchengine.SaveState(orchroute.Paths(location), orchengine.State{RunDir: runDir}); err != nil {
					t.Fatalf("SaveState() = %v", err)
				}
			}
			seam := newHubTenting(creelengine.Geometry{HubPath: hubPath, Shortname: "repo"}, hubPath)

			tented, err := seam.StrandTented(creelengine.Strand{Name: tt.orch})
			if err != nil || tented != tt.want {
				t.Errorf("StrandTented(%q) = %v, %v; want %v, nil", tt.orch, tented, err, tt.want)
			}
		})
	}
}
