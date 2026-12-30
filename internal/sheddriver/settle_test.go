// settle_test.go — tier 0 tests for the Go driver's settle-record file, over a temp file.

package sheddriver

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRestepRecorded(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	status := shedengine.Status{CurrentProducer: "Finalize", State: shedengine.StateFailed, History: make([]shedengine.HistoryEntry, 3)}
	here := StopKeyOf(status)
	earlier := here
	earlier.HistoryLength--

	tests := []struct {
		name    string
		records []shedrun.SettleRecord
		want    bool
	}{
		{"restep_at_the_same_stop", []shedrun.SettleRecord{{StopKey: here, Action: shedrun.SettleRestep}}, true},
		{"restep_at_an_earlier_stop", []shedrun.SettleRecord{{StopKey: earlier, Action: shedrun.SettleRestep}}, false},
		{"other_action_at_the_same_stop", []shedrun.SettleRecord{{StopKey: here, Action: shedrun.SettleHandBack}}, false},
		{"no_records", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := RestepRecorded(tt.records, status); got != tt.want {
				t.Errorf("RestepRecorded(%s) = %v; want %v", tt.name, got, tt.want)
			}
		})
	}
}

// TestSettleRecords pins the append-and-read round trip in order, an absent file reading nil, a torn last line skipped, and the verify-retry cap read.
func TestSettleRecords(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	first := SettleRecord{
		StopKey: StopKey{CurrentProducer: "Plan-Write", HistoryLength: 2, State: "blocked"},
		Settler: shedrun.SettlerGoRule,
		Action:  shedrun.SettleRestep,
		Outcome: "ok",
		At:      time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
	second := SettleRecord{
		StopKey: StopKey{CurrentProducer: "Publish", HistoryLength: 5, State: "blocked"},
		Settler: shedrun.SettlerGoRule,
		Action:  shedrun.SettleVerifyRetry,
		Outcome: "spent",
		At:      time.Date(2026, 1, 2, 3, 5, 5, 0, time.UTC),
		Build:   "abc123",
		Target:  "Publish",
	}

	t.Run("two appends read back in order, and an absent file reads nil", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "friction", "go-settle.jsonl")
		if records, err := ReadSettleRecords(path); records != nil || err != nil {
			t.Fatalf("ReadSettleRecords(absent) = %v, %v; want nil, nil", records, err)
		}
		for _, record := range []SettleRecord{first, second} {
			if err := AppendSettleRecord(path, record); err != nil {
				t.Fatalf("AppendSettleRecord() = %v; want nil", err)
			}
		}
		got, err := ReadSettleRecords(path)
		if err != nil {
			t.Fatalf("ReadSettleRecords() = _, %v; want nil", err)
		}
		if want := []SettleRecord{first, second}; !reflect.DeepEqual(got, want) {
			t.Errorf("ReadSettleRecords() = %+v; want %+v", got, want)
		}
	})

	t.Run("a torn last line is skipped", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "go-settle.jsonl")
		if err := AppendSettleRecord(path, first); err != nil {
			t.Fatalf("AppendSettleRecord() = %v; want nil", err)
		}
		file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.WriteString(`{"stop_key":{"current_prod`); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}

		got, err := ReadSettleRecords(path)
		if err != nil {
			t.Fatalf("ReadSettleRecords() = _, %v; want nil", err)
		}
		if want := []SettleRecord{first}; !reflect.DeepEqual(got, want) {
			t.Errorf("ReadSettleRecords() = %+v; want only the first record, not the torn line", got)
		}

		if err := AppendSettleRecord(path, second); err != nil {
			t.Fatalf("AppendSettleRecord() after a torn line = %v; want nil", err)
		}
		got, err = ReadSettleRecords(path)
		if err != nil {
			t.Fatalf("ReadSettleRecords() = _, %v; want nil", err)
		}
		if want := []SettleRecord{first, second}; !reflect.DeepEqual(got, want) {
			t.Errorf("ReadSettleRecords() = %+v; want the records on both sides of the torn line, %+v", got, want)
		}
	})
}
