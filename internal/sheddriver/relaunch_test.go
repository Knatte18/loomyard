// relaunch_test.go — tier 0 tests for a re-launch on a recorded attempt, over a real status file in a temp dir.

package sheddriver

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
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
	const (
		resumeEnvelope        = `{"verdict":"resume","reason":"safe"}`
		gotoPlanWriteEnvelope = `{"verdict":"resume","reason":"safe","goto":"Plan-Write"}`
	)
	// verdictInEffect leaves the run as the verdict's own goto to Plan-Write would.
	verdictInEffect := func(st *shedengine.Status) {
		st.History = append(st.History, shedengine.HistoryEntry{Producer: "Plan-Write", Outcome: shedengine.OutcomeGoto})
		st.CurrentProducer = "Plan-Write"
		st.State = shedengine.StatePaused
	}
	pausedBefore := func(a *Attempt) { a.PauseBefore = "Plan-Bouncer" }
	type consumeCase struct {
		name string
		// envelope is written as envelope.json unless empty.
		envelope string
		// verdictYAML is written as the agent's own verdict.yaml unless empty.
		verdictYAML string
		applied     bool
		// spawn changes the attempt record before it is written.
		spawn func(a *Attempt)
		// statusWriteFails has a first call fail on the status write, so the asserted call is its retry.
		statusWriteFails bool
		// mutate changes the status file after the attempt recorded its stop key and pause conditions.
		mutate func(st *shedengine.Status)
		// guard is the told goto guard on the base request, nil for none;
		// a refusal carries the guard's own text, not the consume's.
		guard       shedengine.GotoGuard
		wantErr     string
		wantProduce string
		// wantHistory is the history length asserted on a success row when non-zero.
		wantHistory int
	}
	tests := []consumeCase{
		{name: "missing envelope", wantErr: "unusable: the tackler call left no envelope"},
		{name: "unparseable envelope", envelope: "{", wantErr: "unusable"},
		{name: "hand-back envelope", envelope: `{"verdict":"hand-back","reason":"r","question":"q"}`, wantErr: "not a resume"},
		{
			name:        "verdict file says resume under a precondition hand-back envelope",
			envelope:    `{"verdict":"hand-back","reason":"r","question":"q","cause":"precondition"}`,
			verdictYAML: tacklerResumeVerdict, wantErr: "not a resume",
		},
		{name: "already applied", envelope: resumeEnvelope, applied: true, wantErr: "already applied"},
		{
			name: "stop key moved since the spawn", envelope: resumeEnvelope,
			mutate: func(st *shedengine.Status) {
				st.History = append(st.History, shedengine.HistoryEntry{Producer: "Plan-Write", Outcome: shedengine.OutcomeGoto})
			},
			wantErr: "the run moved since the tackler spawned",
		},
		{
			name: "a plain pause left by an older binary is carried through", envelope: resumeEnvelope,
			mutate:      func(st *shedengine.Status) { st.PauseRequested = true },
			wantProduce: "Plan-Bouncer",
		},
		{
			name: "pause condition added since the spawn", envelope: resumeEnvelope,
			mutate:  func(st *shedengine.Status) { st.PauseBefore = "Plan-Bouncer" },
			wantErr: "paused since the tackler spawned",
		},
		{
			name: "pause after a row added since the spawn", envelope: resumeEnvelope,
			mutate:  func(st *shedengine.Status) { st.PauseAfter = "Plan-Write" },
			wantErr: "paused since the tackler spawned",
		},
		{
			name: "an unmoved run whose pause was cleared by hand is refused", envelope: resumeEnvelope,
			spawn: pausedBefore, wantErr: "paused since the tackler spawned",
		},
		{
			name: "verdict already in effect is consumed with no second goto", envelope: gotoPlanWriteEnvelope,
			mutate: verdictInEffect, wantProduce: "Plan-Write", wantHistory: 3,
		},
		{
			name: "a pause the goto cleared does not refuse the in-effect admit", envelope: gotoPlanWriteEnvelope,
			spawn: pausedBefore, mutate: verdictInEffect, wantProduce: "Plan-Write", wantHistory: 3,
		},
		{
			name: "a pause added since the spawn refuses the in-effect admit", envelope: gotoPlanWriteEnvelope,
			mutate: func(st *shedengine.Status) {
				verdictInEffect(st)
				st.PauseAfter = "Plan-Write"
			},
			wantErr: "paused since the tackler spawned",
		},
		{
			name: "moved by a goto to another row is refused", envelope: gotoPlanWriteEnvelope,
			mutate: func(st *shedengine.Status) {
				st.History = append(st.History, shedengine.HistoryEntry{Producer: "Plan-Bouncer", Outcome: shedengine.OutcomeGoto})
				st.State = shedengine.StatePaused
			},
			wantErr: "the run moved",
		},
		{
			name: "moved by a goto and then stepped is refused", envelope: gotoPlanWriteEnvelope,
			mutate: func(st *shedengine.Status) {
				verdictInEffect(st)
				st.History = append(st.History, shedengine.HistoryEntry{Producer: "Plan-Write", Outcome: shedengine.Stuck})
				verdictInEffect(st)
			},
			wantErr: "the run moved",
		},
		{
			name: "a refusing guard refuses the goto and writes no applied mark", envelope: gotoPlanWriteEnvelope,
			guard:   func(string) (string, error) { return "a settled review would re-run", nil },
			wantErr: "a settled review would re-run",
		},
		{name: "resume without a goto leaves the status as it was", envelope: resumeEnvelope, wantProduce: "Plan-Bouncer"},
		{name: "resume with a goto moves the run", envelope: gotoPlanWriteEnvelope, wantProduce: "Plan-Write"},
	}
	// Windows and root both ignore the permission bits that make the status write fail.
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		tests = append(tests, consumeCase{
			name: "a retry after a failed status write moves the run", envelope: gotoPlanWriteEnvelope,
			statusWriteFails: true, wantProduce: "Plan-Write", wantHistory: 3,
		})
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
			attempt := Attempt{Number: 1, StopKey: StopKeyOf(baseStatus)}
			if tt.spawn != nil {
				tt.spawn(&attempt)
			}
			if err := WriteAttempt(attemptDir, attempt); err != nil {
				t.Fatal(err)
			}
			if tt.envelope != "" {
				writeTacklerFile(t, AttemptEnvelopePath(attemptDir), tt.envelope)
			}
			if tt.verdictYAML != "" {
				writeTacklerFile(t, AttemptVerdictPath(attemptDir), tt.verdictYAML)
			}
			if tt.applied {
				if err := MarkAttemptApplied(attemptDir); err != nil {
					t.Fatal(err)
				}
			}
			written := baseStatus
			if tt.mutate != nil {
				tt.mutate(&written)
			}
			if err := state.WriteJSON(statusPath, statusLock, written); err != nil {
				t.Fatal(err)
			}
			producers := []shedengine.ProducerDef{{Name: "Plan-Write"}, {Name: "Plan-Bouncer"}, {Name: "Publish"}}

			statusBefore, err := os.ReadFile(statusPath)
			if err != nil {
				t.Fatal(err)
			}

			request := shedengine.RelaunchRequest{StatusPath: statusPath, LockPath: runLock, StatusLockPath: statusLock, Producers: producers, RunID: "self", Guard: tt.guard}
			if tt.statusWriteFails {
				permkit.Chmod(t, root, 0o555)
				if err := ConsumeTacklerAttempt(attemptDir, request); !errors.Is(err, fs.ErrPermission) {
					t.Fatalf("consume error with an unwritable status directory = %v; want the status write's permission error", err)
				}
				permkit.Chmod(t, root, 0o755)
				if applied, err := AttemptApplied(attemptDir); err != nil || applied {
					t.Errorf("AttemptApplied() after the failed status write = %v, %v; want false, nil", applied, err)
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
				if applied, _ := AttemptApplied(attemptDir); applied != tt.applied {
					t.Errorf("applied mark = %v after a refusal; want %v, as before the call", applied, tt.applied)
				}
				return
			}

			if err != nil {
				t.Fatalf("consume error = %v; want nil", err)
			}
			if applied, _ := AttemptApplied(attemptDir); !applied {
				t.Error("applied mark is absent after a consumed attempt; want it written")
			}
			got, _, readErr := state.ReadJSON[shedengine.Status](statusPath, statusLock)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if got.CurrentProducer != tt.wantProduce {
				t.Errorf("current producer = %q; want %q", got.CurrentProducer, tt.wantProduce)
			}
			if got.PauseRequested != written.PauseRequested {
				t.Errorf("pause_requested = %v; want %v, as before the call", got.PauseRequested, written.PauseRequested)
			}
			if tt.wantHistory != 0 && len(got.History) != tt.wantHistory {
				t.Errorf("history length = %d; want %d", len(got.History), tt.wantHistory)
			}
		})
	}
}
