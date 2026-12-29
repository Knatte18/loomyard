// autonomycells_test.go pins the per-cell lookup of beam.autonomy_cells over a chain:
// which places it reads, which entry decides a cell, and which places read as unread.

package dobbyengine

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLookupAutonomyCells(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("ReadsBeamAndBoltFilesNearestFirst", func(t *testing.T) {
		t.Parallel()
		chain := buildChain(t, []placeSpec{
			{
				name: "task", entry: true, worktree: true,
				file:        "autonomy_cells:\n  heddle-rule@on: operator\n",
				runSettings: beamRunSettings(beamsetting.AutonomyCellsKey, map[string]any{"heddle-rule@on": "operator"}),
			},
			{
				// The file is not carried to the current level names yet: its halts and full read as off and on,
				// and its off is of the earlier level off, so other-hub is left to the Bolt file.
				// Of the two names of cancel at on, the stricter verdict counts.
				name: "beam", worktree: true,
				file:  "autonomy_cells:\n  queue-move@halts: operator\n  adopt@full: operator\n  other-hub@off: operator\n  cancel@full: orch\n  cancel@on: operator\n",
				local: "autonomy_cells:\n  cancel@on: operator\n",
			},
			{
				// The file has no marker but holds no earlier level name either, so its off is the current level.
				name: "unmarked", worktree: true,
				file: "autonomy_cells:\n  adopt@off: operator\n  queue-move@off: orch\n",
			},
			{
				// The accept-held, hard-cap-extend, resume and task-from-note rows are retired,
				// and an off release-draft does not take the orch, so each leftover is skipped, whatever its verdict.
				// The off entry of other-hub wins over the one under its earlier name.
				// A cancel at on takes no module, so it is refused.
				board: true, currentCells: true,
				file: "autonomy_cells:\n  queue-move@off: orch\n  other-hub@halts: operator\n  other-hub@off: orch\n  cancel@on: module\n" +
					"  accept-held@on: held\n  hard-cap-extend@on: none\n  resume@off: orch\n" +
					"  task-from-note@on: operator\n  release-draft@off: orch\n",
			},
		})
		beamFile := configengine.ConfigFile(chain.Places[1].Anchor, beamsetting.Module)
		unmarkedFile := configengine.ConfigFile(chain.Places[2].Anchor, beamsetting.Module)
		boltFile := configengine.ConfigFile(chain.Places[3].Board, beamsetting.Module)

		got := LookupAutonomyCells(chain)

		wantOverrides := map[stopclass.Cell]stopclass.Override{
			{Action: stopclass.ActionAdopt, Level: stopclass.LevelOff}:     {Verdict: stopclass.VerdictOperator, Source: unmarkedFile},
			{Action: stopclass.ActionQueueMove, Level: stopclass.LevelOff}: {Verdict: stopclass.VerdictOperator, Source: beamFile},
			{Action: stopclass.ActionAdopt, Level: stopclass.LevelOn}:      {Verdict: stopclass.VerdictOperator, Source: beamFile},
			{Action: stopclass.ActionCancel, Level: stopclass.LevelOn}:     {Verdict: stopclass.VerdictOperator, Source: beamFile},
			{Action: stopclass.ActionOtherHub, Level: stopclass.LevelOff}:  {Verdict: stopclass.VerdictOrch, Source: boltFile},
		}
		if !reflect.DeepEqual(got.Overrides, wantOverrides) {
			t.Errorf("LookupAutonomyCells().Overrides = %v; want %v", got.Overrides, wantOverrides)
		}
		reading := got.Reading(AutonomyOff, true)
		if reading.Level != stopclass.LevelOff || !reading.Read || !reflect.DeepEqual(reading.Overrides, wantOverrides) {
			t.Errorf("Reading(off, true) = %+v; want level off, read, with the overrides", reading)
		}
		if len(got.Refused) != 1 {
			t.Fatalf("LookupAutonomyCells().Refused = %v; want one entry", got.Refused)
		}
		refused := got.Refused[0]
		if refused.Name != "cancel@on" || refused.Value != "module" || refused.Source != boltFile {
			t.Errorf("Refused[0] = %+v; want cancel@on = module from %s", refused, boltFile)
		}
		for _, want := range []string{"operator", "orch", "--layer default"} {
			if !strings.Contains(refused.WayForward, want) {
				t.Errorf("Refused[0].WayForward = %q; want it to name %q", refused.WayForward, want)
			}
		}
		if len(got.Unread) != 0 {
			t.Errorf("LookupAutonomyCells().Unread = %v; want none", got.Unread)
		}
	})

	t.Run("AbsentAndUnparsedPlacesAreUnread", func(t *testing.T) {
		t.Parallel()
		chain := buildChain(t, []placeSpec{
			{name: "task", entry: true},
			{name: "gone", absent: true},
			{board: true, file: "autonomy_cells: [\n"},
		})
		chain.AbsentParents = []string{"parent"}
		boltFile := configengine.ConfigFile(chain.Places[2].Board, beamsetting.Module)

		got := LookupAutonomyCells(chain)

		wantPlaces := []string{`the beam "gone"`, boltFile, `the beam "parent"`}
		if len(got.Unread) != len(wantPlaces) {
			t.Fatalf("LookupAutonomyCells().Unread = %v; want places %q", got.Unread, wantPlaces)
		}
		for index, want := range wantPlaces {
			if got.Unread[index].Place != want {
				t.Errorf("Unread[%d].Place = %q; want %q", index, got.Unread[index].Place, want)
			}
		}
		if want := `make the worktree of "gone" on this machine`; got.Unread[0].WayForward != want {
			t.Errorf("Unread[0].WayForward = %q; want %q", got.Unread[0].WayForward, want)
		}
		if !strings.HasPrefix(got.Unread[1].WayForward, "fix "+boltFile+": ") {
			t.Errorf("Unread[1].WayForward = %q; want it to open with fix %s", got.Unread[1].WayForward, boltFile)
		}
		if len(got.Overrides) != 0 {
			t.Errorf("LookupAutonomyCells().Overrides = %v; want none", got.Overrides)
		}
		if unread := got.Reading(AutonomyOff, true).Unread; len(unread) != len(wantPlaces) {
			t.Errorf("Reading(off, true).Unread = %v; want places %q", unread, wantPlaces)
		}
	})

	t.Run("LocalLayerRefusesTheKey", func(t *testing.T) {
		t.Parallel()
		document := []byte("autonomy_cells:\n  queue-move@on: operator\n")
		if err := configengine.ValidateLocal(ConfigSpec(), document); err == nil {
			t.Errorf("ValidateLocal(ConfigSpec(), %q) = nil; want a refusal", document)
		}
	})
}

func TestCheckAutonomyCells(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// document is the worktree layer's beam.yaml.
		document string
		// currentCells marks that layer as naming its cells by the current level names.
		currentCells bool
		wantErr      []string
	}{
		{
			name:     "entries a build retired are skipped, whatever their verdict",
			document: "autonomy_cells:\n  task-from-note@full: operator\n  queue-move@off: module\n  release-draft@halts: orch\n",
		},
		{
			name:     "a verdict its cell does not allow is refused under the name the file holds",
			document: "autonomy_cells:\n  cancel@full: module\n",
			wantErr:  []string{"cancel@full", "module", "operator, orch"},
		},
		{
			name:         "an off entry of a marked file is checked, also beside an entry at an earlier name",
			document:     "autonomy_cells:\n  queue-move@halts: orch\n  queue-move@off: module\n",
			currentCells: true,
			wantErr:      []string{"queue-move@off", "module", "operator, orch"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			board, anchor := t.TempDir(), t.TempDir()
			writeBeamLayer(t, board, ConfigTemplate())
			writeBeamLayer(t, anchor, tt.document)
			if tt.currentCells {
				markCellsCurrent(t, anchor)
			}

			err := CheckAutonomyCells(configengine.Dirs{Anchor: anchor, Board: board})

			if tt.wantErr == nil {
				if err != nil {
					t.Errorf("CheckAutonomyCells() = %v; want nil", err)
				}
				return
			}
			if err == nil || !errors.Is(err, configengine.ErrInvalid) {
				t.Fatalf("CheckAutonomyCells() = %v; want an error marked configengine.ErrInvalid", err)
			}
			for _, want := range tt.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("CheckAutonomyCells() error = %q; want it to contain %q", err.Error(), want)
				}
			}
		})
	}
}
