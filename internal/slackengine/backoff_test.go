// backoff_test.go covers the waits a relay loop takes between passes and the floor the loops share.

package slackengine

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLoopWait(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// step is one call on one of the two loops that share a floor, and the wait it returns.
	type step struct {
		call func(first, second *loopWait) time.Duration
		want time.Duration
	}
	activity := func(first, _ *loopWait) time.Duration { return first.afterActivity() }
	otherActivity := func(_, second *loopWait) time.Duration { return second.afterActivity() }
	idle := func(first, _ *loopWait) time.Duration { return first.afterIdle() }
	emptyPoll := func(elapsed time.Duration) func(first, second *loopWait) time.Duration {
		return func(first, _ *loopWait) time.Duration { return first.afterEmptyPoll(elapsed) }
	}
	rateLimit := func(retryAfter time.Duration) func(first, second *loopWait) time.Duration {
		return func(first, _ *loopWait) time.Duration {
			return first.afterRateLimit(&RateLimitError{RetryAfter: retryAfter})
		}
	}

	tests := []struct {
		name  string
		steps []step
	}{
		{"ActivityReturnsToTheFloor", []step{{idle, 10 * time.Second}, {idle, 20 * time.Second}, {activity, 5 * time.Second}}},
		{"IdleDoublesUpToTheCeiling", []step{
			{idle, 10 * time.Second},
			{idle, 20 * time.Second},
			{idle, 40 * time.Second},
			{idle, 60 * time.Second},
			{idle, 60 * time.Second},
		}},
		{"APollThatLastedTheFloorWaitsNothingAndResets", []step{
			{idle, 10 * time.Second},
			{emptyPoll(5 * time.Second), 0},
			{idle, 10 * time.Second},
			{emptyPoll(30 * time.Second), 0},
		}},
		{"AShorterPollBacksOffAsIdleDoes", []step{
			{emptyPoll(4 * time.Second), 10 * time.Second},
			{emptyPoll(time.Second), 20 * time.Second},
		}},
		{"ARateLimitRaisesTheSharedFloor", []step{
			{rateLimit(7 * time.Second), 7 * time.Second},
			{otherActivity, 10 * time.Second},
			{rateLimit(3 * time.Second), 3 * time.Second},
			{otherActivity, 20 * time.Second},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			floor := newSharedFloor()
			first, second := newLoopWait(floor), newLoopWait(floor)
			for i, s := range tt.steps {
				if got := s.call(first, second); got != s.want {
					t.Errorf("step %d returned %s; want %s", i, got, s.want)
				}
			}
		})
	}
}
