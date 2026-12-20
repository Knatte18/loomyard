// handoffvoucher_test.go is the untagged suite for the handoff voucher.
// It tests recordHandoffVoucher and consumeHandoffVoucher directly.
// Every test runs against t.TempDir() paths through the production state primitives.
// It uses no tmux, no git and no real run.

package loomcli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// handoffVoucherPaths returns a voucher path and lock path rooted in a fresh temp dir.
func handoffVoucherPaths(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	return filepath.Join(dir, "handoff-voucher.json"), filepath.Join(dir, "handoff-voucher.json.lock")
}

//testtiming:keep pins the voucher matching only on an equal history length and state, a grown history, a changed state or an absent voucher not matching, and the voucher being deleted on every read; the step flow reaches the voucher only through the entry observation and asserts no deletion
func TestConsumeHandoffVoucher(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name            string
		record          bool
		recordedHistory int
		recordedState   shedengine.State
		observedHistory int
		observedState   shedengine.State
		want            bool
	}{
		{
			name:   "Match_Suppresses",
			record: true, recordedHistory: 3, recordedState: shedengine.StateRunning,
			observedHistory: 3, observedState: shedengine.StateRunning,
			want: true,
		},
		{
			// A driver that resumed from the handoff and appended history before dying must be
			// reported as a crash, so a grown history mismatches.
			name:   "HistoryGrew_NoMatch",
			record: true, recordedHistory: 3, recordedState: shedengine.StateRunning,
			observedHistory: 4, observedState: shedengine.StateRunning,
			want: false,
		},
		{
			name:   "StateDiffers_NoMatch",
			record: true, recordedHistory: 3, recordedState: shedengine.StateRunning,
			observedHistory: 3, observedState: shedengine.StateBlocked,
			want: false,
		},
		{
			name:            "AbsentMarker_NoMatch",
			record:          false,
			observedHistory: 3, observedState: shedengine.StateRunning,
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			voucherPath, lockPath := handoffVoucherPaths(t)
			if tt.record {
				recordHandoffVoucher(voucherPath, lockPath, tt.recordedHistory, tt.recordedState)
				if _, err := os.Stat(voucherPath); err != nil {
					t.Fatalf("recordHandoffVoucher left no voucher at %s: %v", voucherPath, err)
				}
			}

			voucher, found, got := consumeHandoffVoucher(voucherPath, lockPath, tt.observedHistory, tt.observedState)
			if got != tt.want {
				t.Errorf("consumeHandoffVoucher(recorded %v/%d/%s, observed %d/%s) matches = %v; want %v",
					tt.record, tt.recordedHistory, tt.recordedState, tt.observedHistory, tt.observedState, got, tt.want)
			}
			wantVoucher := handoffVoucher{}
			if tt.record {
				wantVoucher = handoffVoucher{HistoryLength: tt.recordedHistory, State: string(tt.recordedState)}
			}
			if found != tt.record || voucher != wantVoucher {
				t.Errorf("consumeHandoffVoucher read (%+v, found %v); want (%+v, found %v)", voucher, found, wantVoucher, tt.record)
			}

			// The voucher is one-shot: consumed (deleted) on every read, match or not,
			// so a driver crash after a consumed handoff is never suppressed by a stale voucher.
			if tt.record {
				if _, err := os.Stat(voucherPath); !os.IsNotExist(err) {
					t.Errorf("voucher still present after consume (stat err=%v); want it deleted", err)
				}
			}
		})
	}
}
