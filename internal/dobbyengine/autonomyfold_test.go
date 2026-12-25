// autonomyfold_test.go pins the carry of a hub's beam.yaml bytes across the move of beam.autonomy to two levels.

package dobbyengine

import (
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestReinterpretAutonomyTwoLevels(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const noLevelFlag = "sets no beam.autonomy"
	tests := []struct {
		name     string
		existing string
		// wantAutonomy is the beam.autonomy the rewritten file holds, empty for none.
		wantAutonomy string
		// wantCells are the beam.autonomy_cells entries the rewritten file holds.
		wantCells map[string]string
		// wantRewrote holds, for each rewrote line in order, the fragments it must contain.
		wantRewrote [][]string
	}{
		{
			name:         "a retired off becomes halts",
			existing:     "autonomy: off\nmax_runs: 3\n",
			wantAutonomy: "halts",
			wantRewrote:  [][]string{{"beam.autonomy: off is retired; it now reads halts"}},
		},
		{
			name:         "the old note cells become note-to-task at their level, the strictest verdict winning",
			existing:     "autonomy: full\nautonomy_cells:\n  task-from-note@full: operator\n  darn-from-triage@full: orch\n",
			wantAutonomy: "full",
			wantCells:    map[string]string{"note-to-task@full": "operator"},
			wantRewrote: [][]string{
				{"darn-from-triage@full: orch moves to note-to-task@full"},
				{"task-from-note@full: operator moves to note-to-task@full"},
			},
		},
		{
			name:         "a stricter folded cell wins over a note-to-task entry whose name sorts after it",
			existing:     "autonomy: full\nautonomy_cells:\n  darn-from-note@full: operator\n  note-to-task@full: orch\n",
			wantAutonomy: "full",
			wantCells:    map[string]string{"note-to-task@full": "operator"},
			wantRewrote:  [][]string{{"darn-from-note@full: operator moves to note-to-task@full"}},
		},
		{
			name:         "a folded note cell whose verdict no cell takes goes and leaves the others' fold alone",
			existing:     "autonomy: full\nautonomy_cells:\n  darn-from-triage@full: lym\n  task-from-note@full: operator\n",
			wantAutonomy: "full",
			wantCells:    map[string]string{"note-to-task@full": "operator"},
			wantRewrote: [][]string{
				{"darn-from-triage@full: lym goes, since its row is gone"},
				{"task-from-note@full: operator moves to note-to-task@full"},
			},
		},
		{
			name:         "a note cell at halts that gave the orch goes with no note-to-task entry",
			existing:     "autonomy: halts\nautonomy_cells:\n  task-from-note@halts: orch\n",
			wantAutonomy: "halts",
			wantRewrote: [][]string{
				{"task-from-note@halts: orch moves to note-to-task@halts"},
				{"note-to-task@halts: orch goes"},
			},
		},
		{
			name:         "a release-draft cell at halts that gave the orch goes",
			existing:     "autonomy: halts\nautonomy_cells:\n  release-draft@halts: orch\n",
			wantAutonomy: "halts",
			wantRewrote:  [][]string{{"release-draft@halts: orch goes"}},
		},
		{
			name:         "a cell at the level off goes",
			existing:     "autonomy: full\nautonomy_cells:\n  cancel@off: operator\n",
			wantAutonomy: "full",
			wantRewrote:  [][]string{{"cancel@off: operator goes"}},
		},
		{
			name:         "run-stop cells the operator kept go and are named in one line",
			existing:     "autonomy: full\nautonomy_cells:\n  resume@halts: operator\n  accept-held@full: held\n",
			wantAutonomy: "full",
			wantRewrote:  [][]string{{"steps the operator had kept that the orch now takes", "accept-held@full: held, resume@halts: operator"}},
		},
		{
			name:         "a cell the table still allows stays",
			existing:     "autonomy: full\nautonomy_cells:\n  cancel@full: operator\n",
			wantAutonomy: "full",
			wantCells:    map[string]string{"cancel@full": "operator"},
		},
		{
			name:     "a file that sets no level is flagged with the template's move to halts",
			existing: "max_runs: 3\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, rewrote, flagged, err := ReinterpretAutonomyTwoLevels([]byte(tt.existing), nil)

			if err != nil {
				t.Fatalf("ReinterpretAutonomyTwoLevels() error = %v; want nil", err)
			}
			if len(rewrote) != len(tt.wantRewrote) {
				t.Fatalf("ReinterpretAutonomyTwoLevels() rewrote = %q; want %d lines", rewrote, len(tt.wantRewrote))
			}
			for i, fragments := range tt.wantRewrote {
				for _, fragment := range fragments {
					if !strings.Contains(rewrote[i], fragment) {
						t.Errorf("rewrote[%d] = %q; want it to contain %q", i, rewrote[i], fragment)
					}
				}
			}
			var decoded map[string]any
			if err := yaml.Unmarshal(got, &decoded); err != nil {
				t.Fatalf("output %q does not parse: %v", got, err)
			}
			if autonomy, _ := decoded[AutonomyKey].(string); autonomy != tt.wantAutonomy {
				t.Errorf("output beam.autonomy = %v; want %q", decoded[AutonomyKey], tt.wantAutonomy)
			}
			cells, _ := decoded["autonomy_cells"].(map[string]any)
			if len(cells) != len(tt.wantCells) {
				t.Errorf("output autonomy_cells = %v; want %v", cells, tt.wantCells)
			}
			for name, want := range tt.wantCells {
				if cells[name] != want {
					t.Errorf("output autonomy_cells[%s] = %v; want %q", name, cells[name], want)
				}
			}
			flagsNoLevel := slices.ContainsFunc(flagged, func(line string) bool { return strings.Contains(line, noLevelFlag) })
			if wantFlag := tt.wantAutonomy == ""; flagsNoLevel != wantFlag {
				t.Errorf("flagged = %q; want a line containing %q: %v", flagged, noLevelFlag, wantFlag)
			}
		})
	}
}
