// newdeps_conditions_integration_test.go drives the start conditions NewDeps fills, over a hub.

package runpusher_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// pairBoardEntry is the board line of the pair task1 as a task.
const pairBoardEntry = `{"slug":"task1","title":"task1"}`

// recordCodeRefusal returns a block that records a refused push of class for the code branch of the pair task1.
// With beam set it also makes task1 a beam on the board.
func recordCodeRefusal(class fabriclayout.PushFailureClass, beam bool) func(*testing.T, *hubforge.Hub, *lymcwd.Location) {
	return func(t *testing.T, h *hubforge.Hub, pair *lymcwd.Location) {
		t.Helper()
		if beam {
			boardkit.WriteBoard(t, fabriclayout.BoardDir(h.Path), `{"slug":"task1","title":"task1","beam":true}`)
		}
		record := fabriclayout.FailedPush{
			Repo:     fabriclayout.RepoCode,
			RepoPath: pair.WorktreePath(),
			Branch:   gitkit.CurrentBranch(t, pair.WorktreePath()),
			Class:    class,
		}
		if err := fabricengine.RecordPushFailure(h.Path, record, time.Now()); err != nil {
			t.Fatalf("RecordPushFailure() = %v; want nil", err)
		}
	}
}

// writeMarkOfTask1 writes this machine's hand-over mark of the run task1 to the machine oslo, as written at written.
func writeMarkOfTask1(t *testing.T, h *hubforge.Hub, written time.Time) {
	t.Helper()
	mark := fabriclayout.HandOverMark{Machine: "oslo", At: "2026-11-15T09:00:00Z", Written: written}
	if err := fabricengine.WriteHandOverMark(h.Path, "task1", mark); err != nil {
		t.Fatalf("write the hand-over mark: %v", err)
	}
}

// takeTask1Back pushes a takeover entry of this machine in the run status of task1.
// It leaves the mark of an earlier hand-over beside it.
// A takeover that died before its last action leaves the same state.
func takeTask1Back(t *testing.T, h *hubforge.Hub, _ *lymcwd.Location) {
	t.Helper()
	_, statusRel, err := shedrun.TreeRunFileRels("task1")
	if err != nil {
		t.Fatalf("TreeRunFileRels(task1) = %v; want nil", err)
	}
	machine, err := machinename.Name()
	if err != nil {
		t.Fatalf("machinename.Name() = %v; want nil", err)
	}
	status, err := json.Marshal(shedengine.Status{
		State:    shedengine.StateRunning,
		Takeover: &shedengine.Takeover{Machine: machine, Subject: "root", At: "2026-11-16T09:00:00Z"},
	})
	if err != nil {
		t.Fatalf("encode the run status: %v", err)
	}
	records := h.PairRecordsSibling("task1")
	gitkit.CommitFile(t, records, statusRel, string(status), "takeover of task1")
	gitkit.Git(t, records, "push", "origin", "HEAD")
	writeMarkOfTask1(t, h, time.Date(2026, 11, 15, 9, 5, 0, 0, time.UTC))
}

func TestNewDeps_ConditionsStopOnAHandOverMarkOrARefusedPush(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, h, "task1")
	pair, err := lymcwd.ResolveWorktree(h.PairCodeWorktree("task1"))
	if err != nil {
		t.Fatalf("ResolveWorktree(task1) = %v; want nil", err)
	}
	codeBranch := gitkit.CurrentBranch(t, pair.WorktreePath())
	target := runpusher.Target{Location: pair, Slug: "task1", Pair: true}
	if deps := runpusher.NewDeps(t.Context(), target, fabricengine.PushTiming{}); deps.PauseHolds == nil {
		t.Errorf("PauseHolds = nil for a pair; want the pause read")
	}
	if prime := runpusher.NewDeps(t.Context(), runpusher.Target{Location: h.Location}, fabricengine.PushTiming{}); prime.PauseHolds != nil {
		t.Errorf("PauseHolds set for the prime; want nil")
	}

	const handedOver = "a hand-over mark names its run, so another machine pushes it"
	steps := []struct {
		name  string
		block func(t *testing.T, h *hubforge.Hub, pair *lymcwd.Location)
		// want is why the conditions stop holding, empty while they hold.
		want string
	}{
		{"NothingStandingHolds", func(*testing.T, *hubforge.Hub, *lymcwd.Location) {}, ""},
		{"AnAuthRefusalStopsAPair", recordCodeRefusal(fabriclayout.PushFailureAuth, false),
			"a refused push of its branch stands until its way forward runs"},
		{"AMarkFromBeforeTheRunWasTakenBackHoldsNothing", takeTask1Back, ""},
		// The step before left an older takeover entry of this machine on origin, which must not make this mark stale.
		{"HandOverMarkOfTheRunStops", func(t *testing.T, h *hubforge.Hub, _ *lymcwd.Location) {
			writeMarkOfTask1(t, h, time.Now())
		}, handedOver},
		{"ANotFastForwardRefusalHoldsNoPair", recordCodeRefusal(fabriclayout.PushFailureNotFastForward, false), ""},
		{"ARewoundRefusalHoldsNoPair", recordCodeRefusal(fabriclayout.PushFailureRewound, false), ""},
		{"AGoneRefusalHoldsNoPair", recordCodeRefusal(fabriclayout.PushFailureGone, false), ""},
		{"ANotFastForwardRefusalHoldsNoBeamPair", recordCodeRefusal(fabriclayout.PushFailureNotFastForward, true), ""},
		// This step must stay last, since its refusing hook and record stay.
		{"RefusedPushOfTheRecordsBranchStops", func(t *testing.T, h *hubforge.Hub, pair *lymcwd.Location) {
			hook := filepath.Join(h.RecordsBare, "hooks", "pre-receive")
			if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
				t.Fatalf("create the hooks directory: %v", err)
			}
			if err := os.WriteFile(hook, []byte("#!/bin/sh\necho 'declined' >&2\nexit 1\n"), 0o755); err != nil {
				t.Fatalf("write the hook: %v", err)
			}
			gitkit.CommitFile(t, h.PairRecordsSibling("task1"), "local.txt", "local\n", "local")
			options := fabricengine.SyncOptions{BackoffSleep: func(time.Duration) {}}
			if _, err := fabricengine.PushPairAnchored(pair, options, fabriclayout.PairPush{LockWait: fabriclayout.LockWaitUnbounded}); err == nil {
				t.Fatal("PushPairAnchored() against a refusing remote = nil; want the refusal")
			}
		}, "a refused push of its branch stands until its way forward runs"},
	}
	for _, step := range steps {
		passed := t.Run(step.name, func(t *testing.T) {
			step.block(t, h, pair)

			got, err := runpusher.NewDeps(t.Context(), target, fabricengine.PushTiming{}).Conditions()

			if err != nil || got != step.want {
				t.Errorf("Conditions() = %q, %v; want %q, nil", got, err, step.want)
			}
			if _, marked, err := fabricengine.ReadHandOverMark(h.Path, "task1"); err != nil || marked != (step.want == handedOver) {
				t.Errorf("ReadHandOverMark() after the read = found %v, %v; want only a mark that stops the pusher kept", marked, err)
			}
			// The next step must start from a pair nothing stops.
			if err := fabricengine.ClearPushFailure(h.Path, fabriclayout.RepoCode, codeBranch); err != nil {
				t.Fatalf("ClearPushFailure() = %v; want nil", err)
			}
			if err := fabricengine.DropHandOverMark(h.Path, "task1"); err != nil {
				t.Fatalf("DropHandOverMark() = %v; want nil", err)
			}
			boardkit.WriteBoard(t, fabriclayout.BoardDir(h.Path), pairBoardEntry)
		})
		if !passed {
			return
		}
	}
}
