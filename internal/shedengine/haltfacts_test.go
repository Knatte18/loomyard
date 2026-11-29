// haltfacts_test.go pins RecordHaltFacts: it writes the facts on the named entry alone.
// It changes nothing for an index or producer the history no longer holds.

package shedengine

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRecordHaltFacts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	facts := HaltFacts{Class: "unnamed", Settle: "orch", HaltsAtRow: 2, Halt: "Build/s-1"}
	history := []HistoryEntry{
		{Producer: "Plan", Outcome: Done, At: "t0"},
		{Producer: "Build", Outcome: Stuck, At: "t1"},
	}
	tests := []struct {
		name         string
		index        int
		producer     string
		wantRecorded bool
	}{
		{name: "the named entry takes the facts", index: 1, producer: "Build", wantRecorded: true},
		{name: "an index past the history changes nothing", index: 2, producer: "Build"},
		{name: "an entry at another producer changes nothing", index: 0, producer: "Build"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			statusPath, lockPath := filepath.Join(dir, "status.json"), filepath.Join(dir, "status.json.lock")
			seeded := Status{State: StateBlocked, CurrentProducer: "Build", Error: "stuck", History: cloneHistory(history)}
			if err := state.WriteJSON(statusPath, lockPath, seeded); err != nil {
				t.Fatalf("WriteJSON: %v", err)
			}
			recorded, err := RecordHaltFacts(statusPath, lockPath, tt.index, tt.producer, facts)
			if err != nil {
				t.Fatalf("RecordHaltFacts: %v", err)
			}
			if recorded != tt.wantRecorded {
				t.Errorf("RecordHaltFacts recorded = %t; want %t", recorded, tt.wantRecorded)
			}
			want := seeded
			want.History = cloneHistory(history)
			if tt.wantRecorded {
				want.History[tt.index].HaltFacts = facts
			}
			if got := readStatus(t, statusPath, lockPath); !reflect.DeepEqual(got.History, want.History) || got.Error != want.Error || got.State != want.State {
				t.Errorf("status after RecordHaltFacts = %+v; want %+v", got, want)
			}
		})
	}

	t.Run("a missing status file is an error", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if _, err := RecordHaltFacts(filepath.Join(dir, "status.json"), filepath.Join(dir, "status.json.lock"), 0, "Build", facts); err == nil {
			t.Error("RecordHaltFacts over a missing status file = nil; want an error")
		}
	})
}
