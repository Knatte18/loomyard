// claim_test.go pins the board-claim settlement of a removed pair for the entry statuses a finished run leaves behind,
// and the reads of the run files the settlement is decided from.

package pairteardown

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/locationkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestSettleClaim_DraftEntryOfFinalizeLessRun asserts this of an entry a Finalize-less run released as draft:
// it is kept whatever batten's run reads,
// so a teardown after such a run neither clears nor marks done the entry the run left for its next release.
func TestSettleClaim_DraftEntryOfFinalizeLessRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	draft := boardengine.StatusDraft
	tests := []struct {
		name         string
		battenSeeded bool
		battenState  string
	}{
		{"BattenNeverSeeded", false, ""},
		{"BattenRunDone", true, "done"},
		{"BattenRunPaused", true, "paused"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := settleClaim(&draft, false, tt.battenSeeded, tt.battenState, false); got != claimKeep {
				t.Errorf("settleClaim(draft, landed=false, seeded=%v, %q) = %q; want %q", tt.battenSeeded, tt.battenState, got, claimKeep)
			}
		})
	}
}

// TestClaimReads pins the two run-file reads the settlement takes its inputs from.
// The task worktree's status history answers whether its run landed.
// Batten's seed and status on the prime answer whether batten seeded the run and in what state it stands.
func TestClaimReads(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const slug = "slug"
	finalize := func(outcome shedengine.Outcome) shedengine.Status {
		return shedengine.Status{State: shedengine.StateDone, History: []shedengine.HistoryEntry{{Producer: loomshed.NameFinalize, Outcome: outcome}}}
	}

	t.Run("TaskStatusHistory", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			// status is the task worktree's status file, absent when nil.
			status *shedengine.Status
			want   bool
		}{
			{"NoStatusFileHasNotLanded", nil, false},
			{"FinalizeDoneHasLanded", new(finalize(shedengine.Done)), true},
			{"StuckFinalizeHasNotLanded", new(finalize(shedengine.Stuck)), false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				task := locationkit.Location(t.TempDir(), slug, ".")
				if tt.status != nil {
					writeRunStatus(t, task, shedrun.SelfRunID, *tt.status)
				}
				got, err := finalizeDone(task)
				if err != nil || got != tt.want {
					t.Errorf("finalizeDone() = %v, %v; want %v, nil", got, err, tt.want)
				}
			})
		}
	})

	t.Run("BattenSeedAndStatus", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name   string
			seeded bool
			// status is batten's status file for the slug, absent when nil.
			status     *shedengine.Status
			wantSeeded bool
			wantState  string
		}{
			{"NoSeedReadsUnseeded", false, nil, false, ""},
			{"SeedWithNoStatusReadsSeededWithNoState", true, nil, true, ""},
			{"SeedWithARunningStatusReadsRunning", true, &shedengine.Status{State: shedengine.StateRunning}, true, string(shedengine.StateRunning)},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				prime := locationkit.Location(t.TempDir(), "prime", ".")
				if tt.seeded {
					if err := shedrun.WriteSeed(prime, slug, shedrun.Seed{Recipe: "batten", Driver: shedrun.DriverGo}); err != nil {
						t.Fatalf("write batten's seed: %v", err)
					}
				}
				if tt.status != nil {
					writeRunStatus(t, prime, slug, *tt.status)
				}
				seeded, gotState, err := (&Teardown{prime: prime}).battenRunState(slug)
				if err != nil || seeded != tt.wantSeeded || gotState != tt.wantState {
					t.Errorf("battenRunState() = %v, %q, %v; want %v, %q, nil", seeded, gotState, err, tt.wantSeeded, tt.wantState)
				}
			})
		}
	})
}

// writeRunStatus writes the shed status file of runID under l, creating its directory.
func writeRunStatus(t *testing.T, l *lymcwd.Location, runID string, status shedengine.Status) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(shedrun.StatusLock(l, runID)), 0o755); err != nil {
		t.Fatalf("create the status lock directory: %v", err)
	}
	if err := state.WriteJSON(shedrun.StatusFile(l, runID), shedrun.StatusLock(l, runID), status); err != nil {
		t.Fatalf("write the status of run %q: %v", runID, err)
	}
}
