// boltreplayers_integration_test.go proves the registry of Bolt replayers.
// It covers what a replay, the ended-set read and the owner read do with no replayer or run ledger registered.
// It also covers how a replayer other than the run ledger's is set aside.
//
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// fakeReplayer is a Bolt replayer named fake.
// It claims `notes/fake.json`, writes the commit's bytes of it, and reports one loss.
type fakeReplayer struct{}

func (fakeReplayer) Name() string { return "fake" }

func (fakeReplayer) Claims(path string) bool { return path == "notes/fake.json" }

func (fakeReplayer) Apply(req fabriclayout.ReplayRequest) (fabriclayout.ReplayResult, error) {
	for _, file := range req.Files {
		if err := os.MkdirAll(filepath.Join(req.Dir, filepath.Dir(file.Path)), 0o755); err != nil {
			return fabriclayout.ReplayResult{}, err
		}
		if err := os.WriteFile(filepath.Join(req.Dir, file.Path), file.After, 0o644); err != nil {
			return fabriclayout.ReplayResult{}, err
		}
	}
	return fabriclayout.ReplayResult{Lost: []fabriclayout.ReplayFinding{{Entry: "x", Reason: "origin changed it too"}}}, nil
}

// fakeRunLedger is a run ledger and replayer that claims `notes/ledger.json` and names no run for any commit.
type fakeRunLedger struct{}

func (fakeRunLedger) Name() string { return "fake-ledger" }

func (fakeRunLedger) Claims(path string) bool { return path == "notes/ledger.json" }

func (fakeRunLedger) Apply(fabriclayout.ReplayRequest) (fabriclayout.ReplayResult, error) {
	return fabriclayout.ReplayResult{Empty: true}, nil
}

func (fakeRunLedger) File() string { return "notes/ledger.json" }

func (fakeRunLedger) Runs([]byte) ([]fabriclayout.LedgerRun, error) { return nil, nil }

func (fakeRunLedger) CommitRuns(_, _ []byte, _ []string) ([]string, error) { return nil, nil }

func TestBoltReplayers(t *testing.T) {
	tiergate.Require(t, 1)
	// Not parallel: it empties and fills the process-wide registry of Bolt replayers.

	// divergedBolt commits rel on the Bolt checkout and moves origin past it.
	// It returns the fixture, the checkout and the local commit.
	divergedBolt := func(t *testing.T, rel, content string) (f *recordsFixture, board, local string) {
		t.Helper()
		f = newRecordsFixture(t)
		board = f.hub.BoardDir()
		branch := gitkit.CurrentBranch(t, board)
		local = gitkit.CommitFile(t, board, rel, content, "local "+rel)
		f.originCommit(branch, "notes/up.md", "up\n", "upstream work")
		gitkit.Git(t, board, "fetch")
		return f, board, local
	}

	t.Run("With no replayer registered a commit touching no claimed file replays by cherry-pick", func(t *testing.T) {
		f, board, local := divergedBolt(t, "stencils/x.md", "local\n")
		defer fabricengine.WithoutBoltReplayersForTest()()

		outcome, err := fabricengine.ReplayBoltForTest(f.hub.Location, board, nil)
		if err != nil {
			t.Fatalf("ReplayBoltForTest: %v", err)
		}
		if !slices.Equal(outcome.Replayed, []string{local}) || len(outcome.SetAside) != 0 {
			t.Errorf("outcome = %+v, want only %s replayed", outcome, local)
		}
		requireClean(t, board)
	})

	t.Run("With only a replayer that is no run ledger registered a claimed commit fails naming the registration and leaves the tip", func(t *testing.T) {
		f, board, local := divergedBolt(t, "notes/fake.json", "{}\n")
		defer fabricengine.WithoutBoltReplayersForTest()()
		defer fabricengine.RegisterBoltReplayer(fakeReplayer{})()

		_, err := fabricengine.ReplayBoltForTest(f.hub.Location, board, nil)
		if !errors.Is(err, fabricengine.ErrReplayerMissing) || !strings.Contains(err.Error(), "RegisterBoltReplayer") {
			t.Fatalf("ReplayBoltForTest error = %v, want ErrReplayerMissing naming RegisterBoltReplayer", err)
		}
		if got := gitkit.RevParse(t, board, "HEAD"); got != local {
			t.Errorf("HEAD = %s, want the starting tip %s", got, local)
		}
	})

	t.Run("With no replayer registered the ended-set read and the owner read fail with ErrReplayerMissing", func(t *testing.T) {
		f := newRecordsFixture(t)
		board := f.hub.BoardDir()
		branch := gitkit.CurrentBranch(t, board)
		pair := newMovesPair(t)
		writeStatus(t, pair.originHub, "task", "Land")
		defer fabricengine.WithoutBoltReplayersForTest()()

		if _, err := fabricengine.ReadEndedSetForTest(board, "refs/remotes/origin/"+branch, []string{"a"}, nil); !errors.Is(err, fabricengine.ErrReplayerMissing) {
			t.Errorf("ReadEndedSetForTest error = %v, want ErrReplayerMissing", err)
		}
		seams := fabricengine.OriginSeams{OwnerOf: func(string, []byte, string) (string, string, bool, error) { return "", "", false, nil }}
		if _, err := fabricengine.ReconcileOrigin(pair.Location, fabriclayout.ReconcileScope{}, seams, fabricengine.ReconcileOptions{}); !errors.Is(err, fabricengine.ErrReplayerMissing) {
			t.Errorf("ReconcileOrigin error = %v, want it to wrap ErrReplayerMissing", err)
		}
	})

	t.Run("A replayer beside the board's that reports a loss has its kept change committed and the original tagged under its name", func(t *testing.T) {
		f, board, local := divergedBolt(t, "notes/fake.json", "{\"kept\":true}\n")
		defer fabricengine.WithoutBoltReplayersForTest()()
		defer fabricengine.RegisterBoltReplayer(fakeRunLedger{})()
		defer fabricengine.RegisterBoltReplayer(fakeReplayer{})()
		upstream := gitkit.RevParse(t, board, "@{u}")

		snapshot, outcome, err := fabricengine.ReplaySnapshotForTest(f.hub.Location, board, upstream, nil, fabriccore.StoreBolt)
		if err != nil {
			t.Fatalf("ReplaySnapshotForTest: %v", err)
		}
		if want := []fabriccore.Phase{fabriccore.PhaseUnderLock}; !slices.Equal(snapshot.Phases, want) {
			t.Errorf("phases read = %v, want %v", snapshot.Phases, want)
		}
		wantClaimants := map[string]string{"notes/fake.json": "fake"}
		if commits := snapshot.Replay.Commits; len(commits) != 1 || !maps.Equal(commits[0].Claimants, wantClaimants) {
			t.Errorf("commits read = %+v, want one claimed as %v", commits, wantClaimants)
		}
		if !snapshot.Replay.BaselineRead || snapshot.Replay.AfterPicks != upstream || len(snapshot.Replay.Baseline) != 0 {
			t.Errorf("baseline = %q %v, read %v; want the upstream %s with no changed file", snapshot.Replay.AfterPicks, snapshot.Replay.Baseline, snapshot.Replay.BaselineRead, upstream)
		}
		var ran []fabriccore.ActionKind
		for _, o := range snapshot.Outcomes {
			ran = append(ran, o.Action.Kind)
		}
		wantRan := []fabriccore.ActionKind{fabriccore.ActionReplayPick, fabriccore.ActionByEntryApply, fabriccore.ActionSetAsideTag, fabriccore.ActionByEntryCommit}
		if !slices.Equal(ran, wantRan) {
			t.Errorf("actions run = %v, want %v", ran, wantRan)
		}

		wantTag := "set-aside/replayer/fake/" + local[:12]
		if !slices.Equal(outcome.Replayed, []string{local}) || len(outcome.SetAside) != 1 || outcome.SetAside[0].Tag != wantTag || len(outcome.Lost) != 1 {
			t.Errorf("outcome = %+v, want %s replayed, one loss and the original tagged %s", outcome, local, wantTag)
		}
		if got := gitkit.RevParse(t, board, wantTag+"^{commit}"); got != local {
			t.Errorf("tag %s names %s, want %s", wantTag, got, local)
		}
		if data, err := os.ReadFile(filepath.Join(board, "notes", "fake.json")); err != nil || string(data) != "{\"kept\":true}\n" {
			t.Errorf("notes/fake.json = %q, %v; want the replayer's kept bytes", data, err)
		}
		requireClean(t, board)
	})
}
