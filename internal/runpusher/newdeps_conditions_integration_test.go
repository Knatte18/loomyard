// newdeps_conditions_integration_test.go drives the start conditions NewDeps fills, over a hub.

package runpusher_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestNewDeps_ConditionsStopOnAHandOverMarkOrARefusedPush(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name  string
		block func(t *testing.T, h *hubforge.Hub, pair *lymcwd.Location)
		// want is why the conditions stop holding, empty while they hold.
		want string
	}{
		{"NothingStandingHolds", func(*testing.T, *hubforge.Hub, *lymcwd.Location) {}, ""},
		{"HandOverMarkOfTheRunStops", func(t *testing.T, h *hubforge.Hub, _ *lymcwd.Location) {
			mark := fabriclayout.HandOverMark{Machine: "oslo", At: "2026-11-15T09:00:00Z", Written: time.Now()}
			if err := fabricengine.WriteHandOverMark(h.Path, "task1", mark); err != nil {
				t.Fatalf("write the hand-over mark: %v", err)
			}
		}, "a hand-over mark names its run, so another machine pushes it"},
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
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
			hubforge.AddPair(t, h, "task1")
			pair, err := lymcwd.ResolveWorktree(h.PairCodeWorktree("task1"))
			if err != nil {
				t.Fatalf("ResolveWorktree(task1) = %v; want nil", err)
			}
			tt.block(t, h, pair)
			deps := runpusher.NewDeps(runpusher.Target{Location: pair, Slug: "task1", Pair: true}, fabricengine.PushTiming{})

			got, err := deps.Conditions()

			if err != nil || got != tt.want {
				t.Errorf("Conditions() = %q, %v; want %q, nil", got, err, tt.want)
			}
			if deps.PauseHolds == nil {
				t.Errorf("PauseHolds = nil for a pair; want the pause read")
			}
			if prime := runpusher.NewDeps(runpusher.Target{Location: h.Location}, fabricengine.PushTiming{}); prime.PauseHolds != nil {
				t.Errorf("PauseHolds set for the prime; want nil")
			}
		})
	}
}
