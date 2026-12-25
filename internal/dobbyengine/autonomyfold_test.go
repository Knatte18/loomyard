// autonomyfold_test.go pins the carry of a hub's beam.yaml bytes to the autonomy levels off and on.

package dobbyengine

import (
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestReinterpretAutonomyOffOn_AfterTheTwoLevelsNotice(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		noLevelFlag  = "sets no beam.autonomy"
		wideningFlag = "sets beam.autonomy: off, which hands the orch the start queue's moves"
	)
	tests := []struct {
		name     string
		existing string
		// wantAutonomy is the beam.autonomy the rewritten file holds, empty for none.
		wantAutonomy string
		// wantCells are the beam.autonomy_cells entries the rewritten file holds.
		wantCells map[string]string
		// wantRewrote holds, for each rewrote line in order, the fragments it must contain.
		wantRewrote [][]string
		// wantFlag is the one of the two flags the notice holds, empty for neither.
		wantFlag string
	}{
		{
			name:         "an earlier off stays and is flagged for the steps it now hands the orch",
			existing:     "autonomy: off\nmax_runs: 3\n",
			wantAutonomy: "off",
			wantFlag:     wideningFlag,
		},
		{
			name:         "a halts becomes off",
			existing:     "autonomy: halts\n",
			wantAutonomy: "off",
			wantRewrote:  [][]string{{"beam.autonomy: halts is retired; it now reads off, which keeps what it meant"}},
		},
		{
			name:         "a full becomes on",
			existing:     "autonomy: \"full\"\n",
			wantAutonomy: "on",
			wantRewrote:  [][]string{{"beam.autonomy: full is retired; it now reads on, which keeps what it meant"}},
		},
		{
			name:         "a cell moves to its level's current name, and one of the earlier level off goes",
			existing:     "autonomy: on\nautonomy_cells:\n  cancel@full: operator\n  queue-move@halts: orch\n  queue-move@off: operator\n",
			wantAutonomy: "on",
			wantCells:    map[string]string{"cancel@on": "operator", "queue-move@off": "orch"},
			wantRewrote: [][]string{
				{"cancel@full: operator moves to cancel@on"},
				{"queue-move@halts: orch moves to queue-move@off"},
				{"queue-move@off: operator goes"},
			},
		},
		{
			name:         "the old note cells become note-to-task at their level, the strictest verdict winning",
			existing:     "autonomy: on\nautonomy_cells:\n  task-from-note@full: operator\n  darn-from-triage@full: orch\n",
			wantAutonomy: "on",
			wantCells:    map[string]string{"note-to-task@on": "operator"},
			wantRewrote: [][]string{
				{"darn-from-triage@full: orch moves to note-to-task@on"},
				{"task-from-note@full: operator moves to note-to-task@on"},
			},
		},
		{
			name:         "a stricter folded cell wins over a note-to-task entry whose name sorts after it",
			existing:     "autonomy: on\nautonomy_cells:\n  darn-from-note@full: operator\n  note-to-task@full: orch\n",
			wantAutonomy: "on",
			wantCells:    map[string]string{"note-to-task@on": "operator"},
			wantRewrote: [][]string{
				{"darn-from-note@full: operator moves to note-to-task@on"},
				{"note-to-task@full: orch moves to note-to-task@on"},
			},
		},
		{
			name:         "a folded note cell whose verdict no cell takes goes and leaves the others' fold alone",
			existing:     "autonomy: on\nautonomy_cells:\n  darn-from-triage@full: lym\n  task-from-note@full: operator\n",
			wantAutonomy: "on",
			wantCells:    map[string]string{"note-to-task@on": "operator"},
			wantRewrote: [][]string{
				{"darn-from-triage@full: lym goes, since its row is gone"},
				{"task-from-note@full: operator moves to note-to-task@on"},
			},
		},
		{
			name:         "a note cell at halts that gave the orch goes with no note-to-task entry",
			existing:     "autonomy: on\nautonomy_cells:\n  task-from-note@halts: orch\n",
			wantAutonomy: "on",
			wantRewrote: [][]string{
				{"task-from-note@halts: orch moves to note-to-task@off"},
				{"note-to-task@off: orch goes"},
			},
		},
		{
			name:         "a release-draft cell at halts that gave the orch goes",
			existing:     "autonomy: on\nautonomy_cells:\n  release-draft@halts: orch\n",
			wantAutonomy: "on",
			wantRewrote: [][]string{
				{"release-draft@halts: orch moves to release-draft@off"},
				{"release-draft@off: orch goes"},
			},
		},
		{
			name:         "run-stop cells the operator kept go and are named in one line",
			existing:     "autonomy: on\nautonomy_cells:\n  resume@halts: operator\n  accept-held@full: held\n",
			wantAutonomy: "on",
			wantRewrote:  [][]string{{"steps the operator had kept that the orch now takes", "accept-held@full: held, resume@halts: operator"}},
		},
		{
			name:     "a file that sets no level is flagged with the template's off",
			existing: "max_runs: 3\n",
			wantFlag: noLevelFlag,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			noticed, noticeRewrote, flagged, err := ReinterpretAutonomyTwoLevels([]byte(tt.existing), nil)
			if err != nil || string(noticed) != tt.existing || len(noticeRewrote) != 0 {
				t.Fatalf("ReinterpretAutonomyTwoLevels() = %q, rewrote %q, %v; want the file back unchanged", noticed, noticeRewrote, err)
			}
			for _, flag := range []string{noLevelFlag, wideningFlag} {
				flags := slices.ContainsFunc(flagged, func(line string) bool { return strings.Contains(line, flag) })
				if want := tt.wantFlag == flag; flags != want {
					t.Errorf("flagged = %q; want a line containing %q: %v", flagged, flag, want)
				}
			}

			got, rewrote, flagged, err := ReinterpretAutonomyOffOn(noticed, nil)
			if err != nil || len(flagged) != 0 {
				t.Fatalf("ReinterpretAutonomyOffOn() flagged = %q, %v; want neither", flagged, err)
			}
			if len(rewrote) != len(tt.wantRewrote) {
				t.Fatalf("ReinterpretAutonomyOffOn() rewrote = %q; want %d lines", rewrote, len(tt.wantRewrote))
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
		})
	}
}
