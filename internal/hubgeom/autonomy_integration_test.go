// autonomy_integration_test.go drives Autonomy over one real hub from hubforge:
// what the reader adds to the per-task lookup, its start at the named worktree and its warn-once failure.

package hubgeom_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writeAutonomy writes beam.autonomy under anchor as value, or removes the file when value is empty.
func writeAutonomy(t *testing.T, anchor, value string) {
	t.Helper()
	path := configengine.ConfigFile(anchor, "beam")
	if value == "" {
		if err := os.RemoveAll(path); err != nil {
			t.Fatalf("remove %s: %v", path, err)
		}
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte("autonomy: "+value+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
}

// writeCells appends the autonomy_cells flow map cells to the beam file under anchor.
// It writes nothing when cells is empty.
func writeCells(t *testing.T, anchor, cells string) {
	t.Helper()
	if cells == "" {
		return
	}
	path := configengine.ConfigFile(anchor, "beam")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("OpenFile(%q) = %v; want nil", path, err)
	}
	defer file.Close()
	if _, err := file.WriteString("autonomy_cells: " + cells + "\n"); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// TestAutonomy pins what the reader adds to the per-task lookup:
// it starts at the worktree it is named.
// It reads the prime's name as the prime's chain.
// It reads off with one warning for a failed read.
// It carries the cell overrides of the Bolt file and of a beam's file in the reading.
// The rows rewrite the one hub's beam files and capture the process-wide logger, so they run serially.
func TestAutonomy(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location
	const (
		beamPair = "au-beam"
		task     = "au-task"
	)
	hubforge.AddPairWith(t, h, beamPair, fabricengine.AddOptions{SkipPush: true})
	beamLocation, err := lymcwd.Resolve(fabricengine.WorktreePath(l, beamPair))
	if err != nil {
		t.Fatalf("lymcwd.Resolve(beam pair): %v", err)
	}
	if _, err := h.Topology.Add(beamLocation, task, fabricengine.AddOptions{SkipPush: true}); err != nil {
		t.Fatalf("Add(%q) from the beam pair: %v", task, err)
	}
	board := `{"version":1,"entries":[` +
		`{"id":0,"slug":"` + beamPair + `","title":"Beam","kind":"project","labels":["bug"],"beam":true},` +
		`{"id":1,"slug":"` + task + `","title":"Task","kind":"task","labels":["bug"],"project":"` + beamPair + `"}]}`
	if err := os.WriteFile(filepath.Join(h.BoardDir(), "board.json"), []byte(board), 0o644); err != nil {
		t.Fatalf("write board.json: %v", err)
	}
	taskAnchor := fabricengine.WorktreePath(l, task)
	beamAnchor := fabricengine.WorktreePath(l, beamPair)

	tests := []struct {
		name string
		// taskValue and beamValue are the autonomy each worktree's file sets, empty meaning no file.
		// primeValue is the autonomy the Bolt checkout's file sets, which is the prime's own file.
		taskValue, beamValue, primeValue string
		// beamCells and primeCells are the autonomy_cells flow map the beam's file and the Bolt file set, empty meaning none.
		beamCells, primeCells string
		// slug is the worktree the reader is named.
		slug string
		want dobbyengine.AutonomyLevel
		// wantCell is the cell the reading must carry as an operator override; the zero cell wants no override.
		// fromBeam says the beam's file sets it, otherwise the Bolt file does.
		wantCell stopclass.Cell
		fromBeam bool
	}{
		{name: "a task halts under a beam off reads halts", taskValue: "halts", beamValue: "off", slug: task, want: dobbyengine.AutonomyHalts},
		{name: "a task that sets nothing under a beam halts reads halts", beamValue: "halts", slug: task, want: dobbyengine.AutonomyHalts},
		{name: "a task off under a beam halts reads off", taskValue: "off", beamValue: "halts", slug: task, want: dobbyengine.AutonomyOff},
		{name: "a task full under a beam halts reads full", taskValue: "full", beamValue: "halts", slug: task, want: dobbyengine.AutonomyFull},
		{name: "a task under a beam that sets nothing reads the Bolt file's value", primeValue: "full", slug: task, want: dobbyengine.AutonomyFull},
		{name: "the beam's own name starts at the beam, not at its parent", beamValue: "halts", primeValue: "off", slug: beamPair, want: dobbyengine.AutonomyHalts},
		{name: "the prime's own name reads the prime's chain", primeValue: "halts", slug: l.WorktreeName, want: dobbyengine.AutonomyHalts},
		{
			name: "the Bolt file's override reaches the prime's reading with the Bolt file as its source", primeValue: "halts",
			primeCells: "{queue-move@halts: operator}", slug: l.WorktreeName, want: dobbyengine.AutonomyHalts,
			wantCell: stopclass.Cell{Action: "queue-move", Level: stopclass.LevelHalts},
		},
		{
			name: "a beam's override reaches its task's reading with the beam's file as its source", beamValue: "halts",
			beamCells: "{scope-note@full: operator}", slug: task, want: dobbyengine.AutonomyHalts,
			wantCell: stopclass.Cell{Action: "scope-note", Level: stopclass.LevelFull}, fromBeam: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			writeAutonomy(t, taskAnchor, tt.taskValue)
			writeAutonomy(t, beamAnchor, tt.beamValue)
			writeAutonomy(t, h.BoardDir(), tt.primeValue)
			writeCells(t, beamAnchor, tt.beamCells)
			writeCells(t, h.BoardDir(), tt.primeCells)
			reading, refusal := hubgeom.AutonomyWithRefusal(l, tt.slug)
			if reading.Level != tt.want || refusal != nil || !reading.Read {
				t.Errorf("AutonomyWithRefusal(%q) = %q, %v, %v; want %q, nil, true", tt.slug, reading.Level, refusal, reading.Read, tt.want)
			}
			if tt.wantCell == (stopclass.Cell{}) {
				if len(reading.Overrides) != 0 {
					t.Errorf("AutonomyWithRefusal(%q) overrides = %v; want none", tt.slug, reading.Overrides)
				}
				return
			}
			sourceAnchor := h.BoardDir()
			if tt.fromBeam {
				sourceAnchor = beamAnchor
			}
			want := stopclass.Override{Verdict: stopclass.VerdictOperator, Source: configengine.ConfigFile(sourceAnchor, "beam")}
			if got := reading.Overrides[tt.wantCell]; got != want {
				t.Errorf("AutonomyWithRefusal(%q) override of %s = %+v; want %+v", tt.slug, tt.wantCell.Name(), got, want)
			}
		})
	}

	const warning = "hubgeom: read autonomy failed"
	t.Run("a refused value reads off, hands back its refusal and warns once", func(t *testing.T) {
		logs := logcapture.Capture(t)
		writeAutonomy(t, taskAnchor, "")
		writeAutonomy(t, beamAnchor, `"yes"`)
		writeAutonomy(t, h.BoardDir(), "")
		for call := 1; call <= 2; call++ {
			reading, refusal := hubgeom.AutonomyWithRefusal(l, task)
			if reading.Level != dobbyengine.AutonomyOff || reading.Read {
				t.Errorf("AutonomyWithRefusal(%q) call %d = %q, read %v; want %q, false", task, call, reading.Level, reading.Read, dobbyengine.AutonomyOff)
			}
			if refusal == nil || !strings.Contains(refusal.Error(), "lym config beam --set autonomy=") {
				t.Errorf("AutonomyWithRefusal(%q) call %d refusal = %v; want one naming the way forward", task, call, refusal)
			}
		}
		if got := strings.Count(logs.String(), warning); got != 1 {
			t.Errorf("warnings = %d; want 1 in %q", got, logs.String())
		}
		if !strings.Contains(logs.String(), beamPair) {
			t.Errorf("log %q does not name the beam's worktree %q", logs.String(), beamPair)
		}
	})

	t.Run("a location that is no git worktree reads off with a warning and no refusal", func(t *testing.T) {
		logs := logcapture.Capture(t)
		plain := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "au-plain", AnchorRel: "."}
		if reading, refusal := hubgeom.AutonomyWithRefusal(plain, ""); reading.Level != dobbyengine.AutonomyOff || refusal != nil || reading.Read {
			t.Errorf("AutonomyWithRefusal(plain, \"\") = %q, %v, %v; want %q, nil, false", reading.Level, refusal, reading.Read, dobbyengine.AutonomyOff)
		}
		if got := strings.Count(logs.String(), warning); got != 1 {
			t.Errorf("warnings = %d; want 1 in %q", got, logs.String())
		}
	})
}
