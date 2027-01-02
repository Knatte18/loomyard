// tacklerconsume_test.go — tier 0 tests for consuming a tackler's resume verdict, over a real status file in a temp dir.

package sheddriver

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestConsumeTacklerAttempt covers the consume path over a temp status file and attempt directory with the real shedengine.Relaunch.
// Refusal rows assert the message, which names the attempt directory, and the applied mark as it was before the call; success rows assert the mark and where the run stands.
func TestConsumeTacklerAttempt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	baseStatus := shedengine.Status{
		CurrentProducer: "Plan-Bouncer",
		State:           shedengine.StateBlocked,
		History:         []shedengine.HistoryEntry{{Producer: "Plan-Write", Outcome: shedengine.Done}, {Producer: "Plan-Bouncer", Outcome: shedengine.Done}},
	}
	resumeEnvelope := TacklerEnvelope{Verdict: TacklerVerdictResume, Reason: "safe"}
	gotoPlanWriteEnvelope := TacklerEnvelope{Verdict: TacklerVerdictResume, Reason: "safe", Goto: "Plan-Write"}
	// verdictInEffect leaves the run as the verdict's own goto to Plan-Write would.
	verdictInEffect := func(st *shedengine.Status) {
		st.History = append(st.History, shedengine.HistoryEntry{Producer: "Plan-Write", Outcome: shedengine.OutcomeGoto})
		st.CurrentProducer = "Plan-Write"
		st.State = shedengine.StatePaused
	}
	tests := []struct {
		name string
		// envelope is written as envelope.json unless nil.
		envelope *TacklerEnvelope
		applied  bool
		// mutate changes the status file after the attempt recorded its stop key and pause conditions.
		mutate func(st *shedengine.Status)
		// guard is the told goto guard on the base request, nil for none;
		// a refusal carries the guard's own text, not the consume's.
		guard       shedengine.GotoGuard
		wantErr     string
		wantProduce string
		// wantHistory is the history length asserted on a success row when non-zero.
		wantHistory int
		// failStatusWrite consumes once with a status write that fails, then retries over the restored status file.
		failStatusWrite bool
	}{
		{name: "missing envelope", wantErr: "unusable: the tackler call left no envelope"},
		{
			name:     "hand-back envelope",
			envelope: &TacklerEnvelope{Verdict: TacklerVerdictHandBack, Reason: "r", Question: "q"}, wantErr: "not a resume",
		},
		{name: "already applied", envelope: &resumeEnvelope, applied: true, wantErr: "already applied"},
		{
			name: "stop key moved since the spawn", envelope: &resumeEnvelope,
			mutate: func(st *shedengine.Status) {
				st.History = append(st.History, shedengine.HistoryEntry{Producer: "Plan-Write", Outcome: shedengine.OutcomeGoto})
			},
			wantErr: "the run moved since the tackler spawned",
		},
		{
			name: "pause condition added since the spawn", envelope: &resumeEnvelope,
			mutate:  func(st *shedengine.Status) { st.PauseBefore = "Plan-Bouncer" },
			wantErr: "paused since the tackler spawned",
		},
		{
			name: "verdict already in effect is consumed with no second goto", envelope: &gotoPlanWriteEnvelope,
			mutate: verdictInEffect, wantProduce: "Plan-Write", wantHistory: 3,
		},
		{
			name: "a refusing guard refuses the goto and writes no applied mark", envelope: &gotoPlanWriteEnvelope,
			guard:   func(string) (string, error) { return "a settled review would re-run", nil },
			wantErr: "a settled review would re-run",
		},
		{name: "resume without a goto leaves the status as it was", envelope: &resumeEnvelope, wantProduce: "Plan-Bouncer"},
		{
			name:     "resume with a goto moves the run",
			envelope: &TacklerEnvelope{Verdict: TacklerVerdictResume, Reason: "safe", Goto: "Plan-Write"}, wantProduce: "Plan-Write",
		},
		{
			name: "a failed status write leaves no applied mark, and the retry moves the run", envelope: &gotoPlanWriteEnvelope,
			failStatusWrite: true, wantProduce: "Plan-Write",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			statusPath := filepath.Join(root, "status.json")
			statusLock := filepath.Join(root, "scratch", "status.lock")
			runLock := filepath.Join(root, "scratch", "run.lock")
			attemptDir := filepath.Join(root, "tackler", "attempt-1")

			if err := os.MkdirAll(filepath.Dir(statusLock), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := state.WriteJSON(statusPath, statusLock, baseStatus); err != nil {
				t.Fatal(err)
			}
			if err := WriteTacklerAttempt(attemptDir, TacklerAttempt{Number: 1, StopKey: StopKeyOf(baseStatus)}); err != nil {
				t.Fatal(err)
			}
			if tt.envelope != nil {
				if err := WriteTacklerEnvelope(TacklerEnvelopePath(attemptDir), *tt.envelope); err != nil {
					t.Fatal(err)
				}
			}
			if tt.applied {
				if err := MarkTacklerApplied(attemptDir); err != nil {
					t.Fatal(err)
				}
			}
			if tt.mutate != nil {
				written := baseStatus
				tt.mutate(&written)
				if err := state.WriteJSON(statusPath, statusLock, written); err != nil {
					t.Fatal(err)
				}
			}
			producers := []shedengine.ProducerDef{{Name: "Plan-Write"}, {Name: "Plan-Bouncer"}, {Name: "Publish"}}

			statusBefore, err := os.ReadFile(statusPath)
			if err != nil {
				t.Fatal(err)
			}

			request := shedengine.RelaunchRequest{StatusPath: statusPath, LockPath: runLock, StatusLockPath: statusLock, Producers: producers, RunID: "self", Guard: tt.guard}
			if tt.failStatusWrite {
				// The guard runs after the status is read and before it is written,
				// and no write replaces a directory with a file.
				failing := request
				failing.Guard = func(string) (string, error) {
					if err := os.Remove(statusPath); err != nil {
						return "", err
					}
					return "", os.Mkdir(statusPath, 0o755)
				}
				if err := ConsumeTacklerAttempt(attemptDir, failing); err == nil {
					t.Fatal("consume with a failing status write = nil; want the write's error")
				}
				if applied, err := TacklerApplied(attemptDir); err != nil || applied {
					t.Fatalf("applied mark after the failed status write = %v, %v; want false, nil", applied, err)
				}
				if err := os.Remove(statusPath); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(statusPath, statusBefore, 0o644); err != nil {
					t.Fatal(err)
				}
			}

			err = ConsumeTacklerAttempt(attemptDir, request)

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("consume error = %v; want it to contain %q", err, tt.wantErr)
				}
				if tt.guard == nil && (!strings.Contains(err.Error(), attemptDir) || !strings.Contains(err.Error(), "way forward:")) {
					t.Fatalf("consume error = %v; want it to name the attempt directory and a way forward", err)
				}
				if statusAfter, readErr := os.ReadFile(statusPath); readErr != nil || !bytes.Equal(statusBefore, statusAfter) {
					t.Errorf("status file changed on a refusal: %s -> %s (read error %v)", statusBefore, statusAfter, readErr)
				}
				if applied, _ := TacklerApplied(attemptDir); applied != tt.applied {
					t.Errorf("applied mark = %v after a refusal; want %v, as before the call", applied, tt.applied)
				}
				return
			}

			if err != nil {
				t.Fatalf("consume error = %v; want nil", err)
			}
			if applied, _ := TacklerApplied(attemptDir); !applied {
				t.Error("applied mark is absent after a consumed attempt; want it written")
			}
			got, _, readErr := state.ReadJSON[shedengine.Status](statusPath, statusLock)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if got.CurrentProducer != tt.wantProduce {
				t.Errorf("current producer = %q; want %q", got.CurrentProducer, tt.wantProduce)
			}
			if tt.wantHistory != 0 && len(got.History) != tt.wantHistory {
				t.Errorf("history length = %d; want %d", len(got.History), tt.wantHistory)
			}
		})
	}
}
