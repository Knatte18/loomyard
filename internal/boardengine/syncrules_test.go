// syncrules_test.go covers the sync's progress rule and the check that keeps a rewritten push ledger entry.

package boardengine

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSyncRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("Progress", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name      string
			committed bool
			losses    int
			want      bool
		}{
			{"CommittedWithNoLoss", true, 0, true},
			{"LossWithNoCommit", false, 1, true},
			{"CommittedAndLoss", true, 1, true},
			{"Neither", false, 0, false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := syncStepProgressed(tt.committed, tt.losses); got != tt.want {
					t.Errorf("syncStepProgressed(%v, %d) = %v; want %v", tt.committed, tt.losses, got, tt.want)
				}
			})
		}
	})

	t.Run("OwedEntry", func(t *testing.T) {
		t.Parallel()
		first := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
		last := time.Date(2026, 12, 9, 9, 5, 0, 0, time.UTC)
		later := time.Date(2026, 12, 9, 9, 10, 0, 0, time.UTC)
		owed := pushledger.Entry{FirstOwed: first, LastAttempt: last}
		tests := []struct {
			name  string
			cur   pushledger.Entry
			found bool
			want  bool
		}{
			{"NoEntryFound", pushledger.Entry{}, false, false},
			{"EntryEqualToTheOwedOne", pushledger.Entry{FirstOwed: first, LastAttempt: last}, true, false},
			{"LaterFirstOwed", pushledger.Entry{FirstOwed: later, LastAttempt: last}, true, true},
			{"LaterLastAttempt", pushledger.Entry{FirstOwed: first, LastAttempt: later}, true, true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := owedEntryStands(tt.cur, tt.found, owed); got != tt.want {
					t.Errorf("owedEntryStands(%+v, %v) = %v; want %v", tt.cur, tt.found, got, tt.want)
				}
			})
		}
	})
}
