// wiring_request_test.go checks the two bases the capture and compare requests carry,
// and the directory a detached capture starts in.

package driftcli

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestWorktreeRequests_JoinOnTheWorktreeRootAndStartInTheAnchor(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// The worktree is anchored at a subdirectory, so the worktree root and the anchored directory differ.
	location := &lymcwd.Location{HubPath: filepath.Join(t.TempDir(), "hub"), WorktreeName: "pair", AnchorRel: "backend"}
	root, anchor := filepath.Join(location.HubPath, "pair"), filepath.Join(location.HubPath, "pair", "backend")
	step := driftengine.CommandStep{Command: "p {baseline_dir}", Dir: "tests", TimeoutMin: 3}

	capture, err := captureRequest(location, step)
	if err != nil {
		t.Fatal(err)
	}
	if capture.WorktreeDir != root || capture.AnchorDir != anchor || capture.Timeout != 3*time.Minute || capture.Step.Dir != "tests" {
		t.Errorf("captureRequest() = %+v; want WorktreeDir %q, AnchorDir %q, a 3m timeout and the step", capture, root, anchor)
	}
	compare, err := compareRequest(location, step)
	if err != nil {
		t.Fatal(err)
	}
	if compare.WorktreeDir != root || compare.AnchorDir != anchor || compare.Timeout != 3*time.Minute || compare.Step.Dir != "tests" {
		t.Errorf("compareRequest() = %+v; want WorktreeDir %q, AnchorDir %q, a 3m timeout and the step", compare, root, anchor)
	}
	spawn := SpawnRequest(location, "lym")
	if wait := filepath.Join(anchor, ".lym", "gate"); spawn.AnchorDir != anchor || spawn.WaitDir != wait || spawn.Owner != "pair" || spawn.Executable != "lym" {
		t.Errorf("SpawnRequest() = %+v; want AnchorDir %q, WaitDir %q, owner pair and executable lym", spawn, anchor, wait)
	}
}
