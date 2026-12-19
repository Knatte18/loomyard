// retryrules_test.go tables the retry window, the owed read, the refusal cap and the retention of a machine message.

package slackengine

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRetryRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)

	t.Run("FailingWindow", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name        string
			failingKey  string
			since       time.Time
			wantSince   time.Time
			wantGivenUp bool
		}{
			{"NewKey", "", time.Time{}, now, false},
			{"SameKeyInside", "C1 1", now.Add(-5*time.Minute + time.Second), now.Add(-5*time.Minute + time.Second), false},
			{"SameKeyAtEnd", "C1 1", now.Add(-5 * time.Minute), now.Add(-5 * time.Minute), true},
			{"KeyChangeRestarts", "C1 0", now.Add(-time.Hour), now, false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				since, givenUp := failingWindow(tt.failingKey, "C1 1", tt.since, now)
				if !since.Equal(tt.wantSince) || givenUp != tt.wantGivenUp {
					t.Errorf("failingWindow(%q, since %v) = %v, %v; want %v, %v", tt.failingKey, tt.since, since, givenUp, tt.wantSince, tt.wantGivenUp)
				}
			})
		}
	})

	t.Run("OwedAfterFailure", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name          string
			err           error
			wantOwed      bool
			wantNotBefore time.Time
		}{
			{"APIRefusal", &APIError{Method: "conversations.history", Code: "not_in_channel"}, false, time.Time{}},
			{"RefusedChannel", fmt.Errorf("%w: name", errChannelRefused), false, time.Time{}},
			{"RateLimit", &RateLimitError{Method: "conversations.history", RetryAfter: 30 * time.Second}, true, now.Add(30 * time.Second)},
			{"Transport", errors.New("connection reset"), true, time.Time{}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				owed, notBefore := owedAfterFailure(tt.err, now)
				if owed != tt.wantOwed || !notBefore.Equal(tt.wantNotBefore) {
					t.Errorf("owedAfterFailure(%v) = %v, %v; want %v, %v", tt.err, owed, notBefore, tt.wantOwed, tt.wantNotBefore)
				}
			})
		}
	})

	t.Run("RefusalDrops", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name     string
			refusals int
			want     bool
		}{
			{"BelowCap", 4, false},
			{"AtCap", 5, true},
			{"OverCap", 6, true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := refusalDrops(tt.refusals); got != tt.want {
					t.Errorf("refusalDrops(%d) = %v; want %v", tt.refusals, got, tt.want)
				}
			})
		}
	})

	t.Run("PastMachineRetention", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name   string
			posted time.Time
			want   bool
		}{
			{"Inside", now.Add(-creelengine.MachineInboundRetention), false},
			{"Before", now.Add(-creelengine.MachineInboundRetention - time.Second), true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := pastMachineRetention(tt.posted, now); got != tt.want {
					t.Errorf("pastMachineRetention(%v) = %v; want %v", tt.posted, got, tt.want)
				}
			})
		}
	})
}
