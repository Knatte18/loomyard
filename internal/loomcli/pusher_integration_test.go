// pusher_integration_test.go drives the board target's pusher seams over a hubforge hub, serially.

package loomcli

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestPusherDeps_BoardPushCommitsTheBoardWrite pins the board target's level read and push over a bare origin:
// the push commits an uncommitted board write, and an unreachable origin leaves it owed with no failed-push record.
// It is not parallel: it sets BOARD_SKIP_PUSH, which is process-global state.
func TestPusherDeps_BoardPushCommitsTheBoardWrite(t *testing.T) {
	tiergate.Require(t, 1)

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	boardDir := fabriclayout.BoardDir(h.Location.HubPath)
	board := gitrepo.New(boardDir)
	deps := pusherDeps(h.Location, runpusher.BoardTarget(h.Location), prePushCheck{}, nil)

	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(boardDir, name), []byte(name+"\n"), 0o644); err != nil {
			t.Fatalf("write %s to the board: %v", name, err)
		}
	}
	requireAhead := func(want bool, when string) {
		t.Helper()
		if ahead, err := deps.Ahead(); ahead != want || err != nil {
			t.Fatalf("Ahead() %s = %v, %v; want %v, nil", when, ahead, err, want)
		}
	}

	write("first.txt")
	requireAhead(true, "with an uncommitted write")
	if err := deps.Push(); err != nil {
		t.Fatalf("Push() = %v; want nil", err)
	}
	requireAhead(false, "after the push")
	head, err := board.CurrentSHA()
	if err != nil {
		t.Fatalf("CurrentSHA() = %v; want nil", err)
	}
	branch, err := board.CurrentBranch()
	if err != nil {
		t.Fatalf("CurrentBranch() = %v; want nil", err)
	}
	if got, err := gitrepo.NewBare(h.RecordsBare).ResolveSHA("refs/heads/" + branch); err != nil || got != head {
		t.Errorf("origin's board = %q, %v; want the pushed commit %q", got, err, head)
	}

	// git refuses this URL with `connection refused`, which reads as a transport failure.
	gitkit.AllowHTTPTransport(t, boardDir)
	gitkit.Git(t, boardDir, "remote", "set-url", "origin", "http://127.0.0.1:1/x")
	write("second.txt")
	if err := deps.Push(); !fabricengine.IsPushOwed(err) {
		t.Fatalf("Push() over an unreachable origin = %v; want an owed failure", err)
	}
	if uncommitted, err := fabricengine.NewBolt(boardDir).HasUncommitted(); err != nil || uncommitted {
		t.Errorf("HasUncommitted() = %v, %v; want the write committed", uncommitted, err)
	}
	failed, err := fabricengine.ListFailedPushes(h.Location.HubPath)
	if err != nil || slices.ContainsFunc(failed, func(record fabriclayout.FailedPush) bool { return record.Repo == fabriclayout.RepoBolt }) {
		t.Errorf("failed-push records = %+v, %v; want none of the board", failed, err)
	}
	requireAhead(true, "with the commit owed")

	t.Setenv("BOARD_SKIP_PUSH", "1")
	requireAhead(false, "with pushes off and the commit unpushed")
}
