// wiringfamily_autonomy_test.go drives the run's autonomy over one real hub with a beam pair and its task pair:
// the keys that decide at every level, in loom's and drift's resolved config, and the raddle run's mode.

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
	// wiringBeamPair is the slug of the beam's pair: the pair hub's template pair, which the board lists as a beam.
	wiringBeamPair = hubforge.TemplatePairSlug
	// wiringTaskPair is the slug of the task's pair, added to the copy from the beam's pair.
	wiringTaskPair = "ra-task"
)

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

// TestWiring_RunAutonomyLeavesTheRunsKeysToTheirLayersOverABeamAndItsTask sets the run's autonomy in the task's beam.
// Its hub is a copy of the pair hub.
// There wiringBeamPair holds the beam, and wiringTaskPair is a task pair added to the copy from it.
// The task sets nothing itself.
// The layers hold the values that the four keys that decide at every level would not take by default.
// With beam.autonomy full for the beam, every reader of one of them reads its layered value,
// and a raddle run's mode follows loom.raddle.auto_approve.
func TestWiring_RunAutonomyLeavesTheRunsKeysToTheirLayersOverABeamAndItsTask(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := copyHubTemplate(t, pairHubRegistration)
	hubforge.AddPairWith(t, h, wiringTaskPair, fabricengine.AddOptions{Parent: wiringBeamPair})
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
	writeConfigFile(t, configengine.LocalFile(taskAnchor, "loom"), "raddle: {auto_approve: true}\n")
	writeConfigFile(t, configengine.ConfigFile(fabricengine.WorktreePath(l, wiringBeamPair), "beam"), "autonomy: full\n")

	drift, err := driftDeps(taskLocation, "", "", driftTables{}).Config()
	if err != nil || drift.JudgeAskParent || !drift.JudgeInteractive {
		t.Errorf("driftDeps().Config() = %+v, %v; want judge_ask_parent false and judge_interactive true", drift, err)
	}

	c := &loomCLI{runID: shedrun.SelfRunID}
	if err := c.wire(taskLocation, taskLocation.AnchorPath()); err != nil {
		t.Fatalf("wire() = %v; want nil", err)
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
	if !table.Interactive || strings.Contains(prompts[""], autonomousText) {
		t.Errorf("lead seat interactive %v, prompt names the autonomous mode %v; want interactive true and autonomous mode false", table.Interactive, strings.Contains(prompts[""], autonomousText))
	}
	if mode, err := c.env.RaddleWrite.Deps.Mode(); err != nil || mode != loomengine.RaddleModeAuto {
		t.Errorf("RaddleWrite.Deps.Mode() = %q, %v; want %q", mode, err, loomengine.RaddleModeAuto)
	}
}
