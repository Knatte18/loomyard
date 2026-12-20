// status_test.go covers reading a status record's bytes and marking a halted run with its resumer.

package shedengine

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStatusCodec(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// history is written into the record through the status writers' own write.
		history []HistoryEntry
		// rewrite changes the written bytes; nil keeps them.
		rewrite     func(data []byte) []byte
		wantMachine string
		wantErr     bool
	}{
		{
			name:        "TwoEntriesNameTheSecondsMachine",
			history:     []HistoryEntry{{Producer: "A", Machine: "first"}, {Producer: "B", Machine: "second"}},
			wantMachine: "second",
		},
		{name: "NoHistory"},
		{
			name:    "UnknownKeyIsTolerated",
			history: []HistoryEntry{{Producer: "A", Machine: "first"}},
			rewrite: func(data []byte) []byte {
				return bytes.Replace(data, []byte("{"), []byte(`{"from_a_newer_binary": 1,`), 1)
			},
			wantMachine: "first",
		},
		{name: "NoJSON", rewrite: func([]byte) []byte { return []byte("not json") }, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "status.json")
			err := state.UpdateJSON(path, path+".lock", func(Status, bool) (Status, error) {
				return Status{State: StateRunning, History: tt.history}, nil
			})
			if err != nil {
				t.Fatalf("UpdateJSON() error = %v", err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read the status record: %v", err)
			}
			if tt.rewrite != nil {
				data = tt.rewrite(data)
			}

			machine, machineErr := StatusLastMachine(data)
			recorded, recordedErr := StatusRecorded(data)

			if (machineErr != nil) != tt.wantErr || machine != tt.wantMachine {
				t.Errorf("StatusLastMachine() = %q, %v; want %q, error %v", machine, machineErr, tt.wantMachine, tt.wantErr)
			}
			if (recordedErr != nil) != tt.wantErr || recorded == tt.wantErr {
				t.Errorf("StatusRecorded() = %v, %v; want %v, error %v", recorded, recordedErr, !tt.wantErr, tt.wantErr)
			}
		})
	}
}

// TestRecordResumer pins which statuses the waiter's marking touches: halted runs with no label pending, and nothing else.
func TestRecordResumer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		seed        *Status
		by          string
		wantPending string
	}{
		{name: "blocked is marked", seed: pendingSeed(StateBlocked, "A", ""), by: "orch", wantPending: "orch"},
		{name: "failed is marked", seed: pendingSeed(StateFailed, "A", ""), by: "orch", wantPending: "orch"},
		{name: "awaiting is marked", seed: pendingSeed(StateAwaiting, "A", ""), by: "orch", wantPending: "orch"},
		{name: "running is left unmarked", seed: pendingSeed(StateRunning, "A", ""), by: "orch"},
		{name: "paused is left unmarked", seed: pendingSeed(StatePaused, "A", ""), by: "orch"},
		{name: "the first label stands", seed: pendingSeed(StateBlocked, "A", "orch"), by: "driver", wantPending: "orch"},
		{name: "an empty label marks nothing", seed: pendingSeed(StateBlocked, "A", ""), by: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shed, statusPath, _, statusLockPath := newTestShed(t)
			seedStatus(t, statusPath, statusLockPath, *tt.seed)
			if err := RecordResumer(statusPath, statusLockPath, tt.by); err != nil {
				t.Fatalf("RecordResumer(...) = %v; want nil", err)
			}
			if got := readStatus(t, shed.StatusPath, statusLockPath); got.PendingBy != tt.wantPending {
				t.Errorf("PendingBy = %q; want %q", got.PendingBy, tt.wantPending)
			}
		})
	}

	t.Run("an absent status file returns nil and creates none", func(t *testing.T) {
		t.Parallel()
		_, statusPath, _, statusLockPath := newTestShed(t)
		if err := os.MkdirAll(filepath.Dir(statusLockPath), 0o755); err != nil {
			t.Fatalf("create status lock parent: %v", err)
		}
		if err := RecordResumer(statusPath, statusLockPath, "orch"); err != nil {
			t.Fatalf("RecordResumer(absent) = %v; want nil", err)
		}
		if _, err := os.Stat(statusPath); !os.IsNotExist(err) {
			t.Errorf("os.Stat(status) = %v; want not-exist", err)
		}
	})

	t.Run("an undecodable status file returns an error", func(t *testing.T) {
		t.Parallel()
		_, statusPath, _, statusLockPath := newTestShed(t)
		if err := os.MkdirAll(filepath.Dir(statusLockPath), 0o755); err != nil {
			t.Fatalf("create status lock parent: %v", err)
		}
		if err := os.WriteFile(statusPath, []byte("{"), 0o644); err != nil {
			t.Fatalf("write corrupt status: %v", err)
		}
		if err := RecordResumer(statusPath, statusLockPath, "orch"); err == nil {
			t.Error("RecordResumer(undecodable) = nil; want a read error")
		}
	})
}
