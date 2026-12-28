// underadopt_integration_test.go pins that UnderOwnHold reads the hub's Bolt holds.
// A hold covers the beam it names only when it is this machine's and the board reads.

package orchcli

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestUnderOwnHold(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	here, err := boardengine.EnsureIdentity()
	if err != nil {
		t.Fatalf("EnsureIdentity() = %v; want nil", err)
	}
	tests := []struct {
		name    string
		machine machinename.Identity
		corrupt bool
		want    bool
	}{
		{name: "AHoldOfThisMachineCoversItsBeam", machine: here, want: true},
		{name: "AnotherMachinesHoldCoversNothing", machine: machinename.Identity{ID: "id-other", Name: "other-machine"}},
		{name: "AnUndecodableBoardCoversNothing", machine: here, corrupt: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			boardkit.InstallReplay(t)
			h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
			hubforge.AddPairWith(t, h, "b", fabricengine.AddOptions{SkipPush: true, Beam: true})
			cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
			if err != nil {
				t.Fatalf("load board config: %v", err)
			}
			cfg.Path = h.BoardDir()
			if _, err := boardengine.New(cfg).UpsertTask(map[string]any{"slug": "b", "kind": "project", "title": "b", "labels": []string{"bug"}}); err != nil {
				t.Fatalf("seed the board entry b: %v", err)
			}
			if _, err := boardengine.SetOwners(h.BoardDir(), boardengine.OwnerRequest{Machine: here.Name, Slugs: []string{"b"}, Beam: true}); err != nil {
				t.Fatalf("flag b as a beam: %v", err)
			}
			adopt := boardengine.AdoptRequest{Machine: tt.machine.Name, Identity: tt.machine, Slugs: []string{"b"}, Now: time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)}
			if _, err := boardengine.WriteAdopt(h.BoardDir(), adopt); err != nil {
				t.Fatalf("WriteAdopt() = %v; want nil", err)
			}
			if tt.corrupt {
				if err := os.WriteFile(filepath.Join(h.BoardDir(), "board.json"), []byte("not json"), 0o644); err != nil {
					t.Fatalf("corrupt board.json: %v", err)
				}
			}

			if got := UnderOwnHold(h.Location)("b"); got != tt.want {
				t.Errorf(`UnderOwnHold()("b") = %v; want %v`, got, tt.want)
			}
		})
	}
}
