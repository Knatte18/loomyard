// awaitrunlock_integration_test.go covers the pre-end run-lock wait.
// It runs over a real task worktree with a hub's pause and parent lock files.

package pairteardown

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestAwaitRunLockOrPass holds a pair's run lock and reads whether the wait passes its holder, the unfinished step's pid.
// The pair's agents are at a question throughout, and no row's request reads that as quiet.
func TestAwaitRunLockOrPass(t *testing.T) {
	tiergate.Require(t, 1)
	tests := []struct {
		name   string
		paused bool
		// parentLock records a live parent lock owned by the slug; waiting writes a waiting marker carrying the holder's pid.
		parentLock, waiting bool
		wantErr             error
	}{
		{name: "APausedHolderUnderAParentLockIsRefused", paused: true, parentLock: true, wantErr: ErrDriverBusy},
		{name: "AHolderWaitingAtTheNetworkGatePassesUnderAParentLock", parentLock: true, waiting: true},
		{name: "APausedHolderPasses", paused: true},
		{name: "AHolderAtAQuestionIsRefusedWhenItIsNotReadAsQuiet", wantErr: ErrDriverBusy},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hub := t.TempDir()
			if err := os.MkdirAll(filepath.Join(hub, ".git"), 0o755); err != nil {
				t.Fatalf("mark the hub's prime: %v", err)
			}
			taskRoot := filepath.Join(hub, "slug")
			if err := os.MkdirAll(taskRoot, 0o755); err != nil {
				t.Fatalf("create the task root: %v", err)
			}
			gitkit.MustRun(t, taskRoot, "git", "init")
			task, err := lymcwd.ResolveWorktree(taskRoot)
			if err != nil {
				t.Fatalf("ResolveWorktree: %v", err)
			}
			stepsDir := shedrun.StepsDir(task, shedrun.SelfRunID)
			if err := os.MkdirAll(stepsDir, 0o755); err != nil {
				t.Fatalf("create the steps directory: %v", err)
			}
			pid := os.Getpid()
			step := fmt.Sprintf(`{"trace_id":"step","pid":%d,"started_at":"2026-09-01T12:00:00Z"}`, pid)
			if err := os.WriteFile(filepath.Join(stepsDir, "step.inflight.json"), []byte(step), 0o644); err != nil {
				t.Fatalf("write the in-flight record: %v", err)
			}
			held := mustHoldLock(t, shedrun.RunLock(task, shedrun.SelfRunID))
			t.Cleanup(func() { _ = held.Release() })

			prime := &lymcwd.Location{HubPath: hub, AnchorRel: "."}
			startTime, _ := proc.StartTime(pid)
			if tt.parentLock {
				store := &parentlock.Store{Dir: parentlock.Dir(fabriclayout.BoardDir(hub))}
				owner := parentlock.Owner{Slug: "slug", RunID: "run", PID: pid, StartTime: startTime}
				if attempt, err := store.TryAcquire("main", owner); err != nil || !attempt.Granted {
					t.Fatalf("TryAcquire = %+v, %v; want the lock", attempt, err)
				}
			}
			if tt.waiting {
				geometry, err := hubgeom.PauseGeometry(prime)
				if err != nil {
					t.Fatalf("PauseGeometry: %v", err)
				}
				dir := pauserecord.WaitingDir(geometry.RecordPath)
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatalf("create the waiting directory: %v", err)
				}
				data, err := json.Marshal(pauserecord.WaitingMarker{PID: pid, StartTime: startTime, Slug: "slug"})
				if err != nil {
					t.Fatalf("encode the waiting marker: %v", err)
				}
				if err := os.WriteFile(filepath.Join(dir, "marker.json"), data, 0o644); err != nil {
					t.Fatalf("write the waiting marker: %v", err)
				}
			}
			td := &Teardown{
				prime:      prime,
				goos:       "linux",
				sleep:      func(context.Context, time.Duration) error { return nil },
				atQuestion: func(string) bool { return true },
			}

			if err := td.awaitRunLockOrPass(context.Background(), "slug", tt.paused, false, false, "the removal"); !errors.Is(err, tt.wantErr) {
				t.Errorf("awaitRunLockOrPass() = %v; want %v", err, tt.wantErr)
			}
		})
	}
}
