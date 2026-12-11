// tenting_test.go covers the hub's Tenting seam where it needs no hub.
// It covers what the seam reads of an orch from the orch's state and the launch record that state names.
// It also covers how the seam pairs the reed server's live panes with the strand identity records.

package creelcli

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/orchroute"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestPlacedPanes_PairsARecordWithTheLivePaneOfItsIDAndPID(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	bindings := []reedengine.PaneBinding{{PaneID: "%1", PanePID: 100}, {PaneID: "%2", PanePID: 200}}
	records := []reedengine.StrandIdentity{
		{Name: "repo:alpha:driver", Binding: &reedengine.PaneBinding{PaneID: "%1", PanePID: 100}},
		{Name: "repo:orch", Binding: &reedengine.PaneBinding{PaneID: "%2", PanePID: 999}},
		{Name: "repo:beta:driver", Binding: &reedengine.PaneBinding{PaneID: "%3", PanePID: 200}},
		{Name: "repo:held:driver"},
	}
	got := placedPanes(bindings, records)
	want := []creelengine.PlacedPane{{PID: 100, Strand: "repo:alpha:driver"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("placedPanes() = %+v; want %+v", got, want)
	}
}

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
