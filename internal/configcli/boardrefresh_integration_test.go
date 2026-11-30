// boardrefresh_integration_test.go pins that a config write re-renders the board over a real hub.

package configcli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestConfigWriteRerendersTheBoard pins when a config write from the prime re-renders the board's README.
// It does so only for a write of a key the board's settings show.
// Its subtests run in order on one hub, each starting with the README removed.
// It does not call t.Parallel: it clears the strand name and sets the skip variables with t.Setenv.
func TestConfigWriteRerendersTheBoard(t *testing.T) {
	tiergate.Require(t, 1)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	t.Setenv(agentname.StrandNameEnv, "")
	t.Setenv("FABRIC_SKIP_GIT", "1")
	t.Setenv("FABRIC_SKIP_PUSH", "1")
	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: fabriclayout.BoltDir(h.Location.HubPath)}, "board")
	if err != nil {
		t.Fatalf("boardengine.LoadConfig() = %v; want nil", err)
	}
	readme := filepath.Join(fabriclayout.BoardDir(h.Location.HubPath), cfg.Readme)

	tests := []struct {
		name       string
		args       []string
		wantRender bool
	}{
		{
			name:       "a write of a shown key re-renders the board",
			args:       []string{"desktop", "--layer", "machine", "--set", "window_placement=next"},
			wantRender: true,
		},
		{
			name: "a write of a key the board does not show leaves it unrendered",
			args: []string{"desktop", "--layer", "machine", "--set", "window_wait_ms=10"},
		},
		{
			name:       "a write of the gate slots re-renders the board",
			args:       []string{"gate", "--layer", "machine", "--set", "slots=3"},
			wantRender: true,
		},
		{
			name:       "an unset of a shown key re-renders the board",
			args:       []string{"gate", "--layer", "machine", "--unset", "slots"},
			wantRender: true,
		},
		{
			name:       "a write of a shown beam key re-renders the board",
			args:       []string{"beam", "--layer", "local", "--set", "max_runs=2"},
			wantRender: true,
		},
		{
			name:       "a write of the hub's max runs re-renders the board",
			args:       []string{"beam", "--layer", "machine", "--set", "hub_max_runs=2"},
			wantRender: true,
		},
		{
			name: "a write of a beam key the board does not show leaves it unrendered",
			args: []string{"beam", "--layer", "local", "--set", "board_tidy_every=5"},
		},
		{
			name:       "a write of a dotted key below a shown entry re-renders the board",
			args:       []string{"profiles", "--layer", "default", "--set", "defaults.darn=solid"},
			wantRender: true,
		},
		{
			name:       "a write of the default recipe re-renders the board",
			args:       []string{"board", "--layer", "default", "--set", "default_recipe=darn"},
			wantRender: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := os.Remove(readme); err != nil && !os.IsNotExist(err) {
				t.Fatalf("remove %s: %v", readme, err)
			}
			var out bytes.Buffer
			if code := clihelp.ExecuteIn(Command(), h.Location.WorktreePath(), &out, tt.args); code != 0 {
				t.Fatalf("lym config %v = %d; want 0; output: %s", tt.args, code, out.String())
			}
			_, statErr := os.Stat(readme)
			if rendered := statErr == nil; rendered != tt.wantRender {
				t.Errorf("after lym config %v, %s rendered = %v; want %v (stat: %v)", tt.args, cfg.Readme, rendered, tt.wantRender, statErr)
			}
		})
	}
}
