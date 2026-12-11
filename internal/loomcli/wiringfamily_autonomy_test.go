// wiringfamily_autonomy_test.go drives the run's autonomy over one real hub with a beam pair and a task pair:
// the keys it forces in loom's and drift's resolved config and in the run's setting lookup, and the raddle run's mode.

package loomcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	// wiringBeamPair is the slug of the beam's pair in the autonomy hub.
	wiringBeamPair = "ra-beam"
	// wiringTaskPair is the slug of the task's pair, added from the beam's pair.
	wiringTaskPair = "ra-task"
)

// wiringBeamRegistration is the hub of a beam pair and, added from it, a task pair.
var wiringBeamRegistration = &hubforge.Registration{
	Key:  "loomcli-wiring-beam-and-task",
	Base: hubforge.Shape{Anchor: "."},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		hubforge.AddPair(tb, h, wiringBeamPair)
		beamLocation, err := lymcwd.Resolve(fabricengine.WorktreePath(h.Location, wiringBeamPair))
		if err != nil {
			tb.Fatalf("lymcwd.Resolve(beam pair): %v", err)
		}
		fromBeam := *h
		fromBeam.Location = beamLocation
		hubforge.AddPair(tb, &fromBeam, wiringTaskPair)
	},
}

// writeConfigFile writes content to path, creating its directory.
func writeConfigFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
}

// TestWiring_RunAutonomyForcesTheRunsKeysOverABeamHub reads the run's autonomy from the task's beam.
// Its hub is a copy of wiringBeamRegistration: a beam pair and a task pair added from it.
// The task sets nothing itself.
// The layers hold the values autonomy forces away from.
// With beam.autonomy halts or full for the beam, every reader of a forced key reads the forced value,
// and a raddle run's mode is parent, whatever loom.raddle.auto_approve holds.
// With it off, every reader reads its layered value, and the mode follows that key.
// The Bouncer's spent-budget hook answers true only at full.
// Its hard-cap hook answers true only under an accept-held@full override.
// The steps rewrite the one hub's beam file, so they run in order and none is parallel.
func TestWiring_RunAutonomyForcesTheRunsKeysOverABeamHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyRegistered(t, wiringBeamRegistration)
	l := h.Location
	task := wiringTaskPair
	board := `{"version":1,"entries":[` +
		`{"id":0,"slug":"` + wiringBeamPair + `","title":"Beam","kind":"project","labels":["bug"],"beam":true},` +
		`{"id":1,"slug":"` + task + `","title":"Task","kind":"task","labels":["bug"],"project":"` + wiringBeamPair + `"}]}`
	writeConfigFile(t, filepath.Join(h.BoardDir(), "board.json"), board)

	taskAnchor := fabricengine.WorktreePath(l, task)
	taskLocation, err := lymcwd.Resolve(taskAnchor)
	if err != nil {
		t.Fatalf("lymcwd.Resolve(task pair): %v", err)
	}
	writeConfigFile(t, configengine.ConfigFile(h.BoardDir(), "drift"), "judge_ask_parent: false\njudge_interactive: true\n")
	writeConfigFile(t, configengine.LocalFile(taskAnchor, "motif"), "discussion: {interactive: true}\n")
	writeConfigFile(t, configengine.LocalFile(taskAnchor, "loom"), "raddle: {auto_approve: false}\n")

	tests := []struct {
		name     string
		beamFile string
		// forced says each key reads its forced value; unset, each reads its layered value.
		forced bool
		// wantEscalates and wantOperatorAlone are what the Bouncer's spent-budget and hard-cap hooks answer.
		wantEscalates, wantOperatorAlone bool
	}{
		{name: "TheBeamsAutonomyHaltsForcesTheTasksKeys", beamFile: "autonomy: halts\n", forced: true},
		{name: "TheBeamsAutonomyFullForcesTheTasksKeys", beamFile: "autonomy: full\n", forced: true, wantEscalates: true},
		{name: "TheBeamsAutonomyOffReadsTheLayeredValues", beamFile: "autonomy: off\n"},
		{
			name: "TheBeamsAcceptHeldOverrideAtFullHoldsTheHardCapRound", beamFile: "autonomy: full\nautonomy_cells: {accept-held@full: held}\n",
			forced: true, wantEscalates: true, wantOperatorAlone: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			writeConfigFile(t, configengine.ConfigFile(fabricengine.WorktreePath(l, wiringBeamPair), "beam"), tt.beamFile)

			drift, err := driftDeps(taskLocation, "", "", driftTables{}).Config()
			if err != nil || drift.JudgeAskParent != tt.forced || drift.JudgeInteractive == tt.forced || drift.Autonomous != tt.forced {
				t.Errorf("driftDeps().Config() = %+v, %v; want judge_ask_parent %v, judge_interactive %v and Autonomous %v", drift, err, tt.forced, !tt.forced, tt.forced)
			}

			c := &loomCLI{runID: shedrun.SelfRunID}
			if err := c.wire(taskLocation, taskLocation.AnchorPath()); err != nil {
				t.Fatalf("wire() = %v; want nil", err)
			}
			if got := c.env.SpentBudgetEscalates(); got != tt.wantEscalates {
				t.Errorf("SpentBudgetEscalates() = %t; want %t", got, tt.wantEscalates)
			}
			if got := c.env.HardCapOperatorAlone(); got != tt.wantOperatorAlone {
				t.Errorf("HardCapOperatorAlone() = %t; want %t", got, tt.wantOperatorAlone)
			}
			seedStencilCopies(t, c.runDeps.Geom.StencilsDir)
			table, err := c.env.DiscussionTable()
			if err != nil {
				t.Fatalf("DiscussionTable() = %v; want nil", err)
			}
			prompts, err := seatengine.Prompts(seatengine.Geometry{
				WorktreeRoot:  taskLocation.WorktreePath(),
				AnchorPath:    taskLocation.AnchorPath(),
				StencilsDir:   c.runDeps.Geom.StencilsDir,
				DefaultEngine: "claude",
				ParentName:    "hub:orch",
				Shortname:     "hub",
				Slug:          task,
			}, table)
			if err != nil {
				t.Fatalf("seatengine.Prompts() = %v; want nil", err)
			}
			const autonomousText = "This session is running autonomously"
			if table.Interactive == tt.forced || strings.Contains(prompts[""], autonomousText) != tt.forced {
				t.Errorf("lead seat interactive %v, prompt names the autonomous mode %v; want interactive %v and autonomous mode %v", table.Interactive, strings.Contains(prompts[""], autonomousText), !tt.forced, tt.forced)
			}
			wantMode := loomengine.RaddleModeInteractive
			if tt.forced {
				wantMode = loomengine.RaddleModeParent
			}
			if mode, err := c.env.RaddleWrite.Deps.Mode(); err != nil || mode != wantMode {
				t.Errorf("RaddleWrite.Deps.Mode() = %q, %v; want %q", mode, err, wantMode)
			}
		})
	}
}
