// pacedwait_test.go covers when each wait ends and what it reports, on the fake clock of a synctest bubble.

package pacedwait_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Knatte18/loomyard/internal/pacedwait"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestPauseEndsOnTheTimerOrAFloorAfterTheLastWake(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const wait = 4 * time.Second
	tests := []struct {
		name string
		// act runs beside the pause; nil leaves the channel silent.
		act      func(changes chan struct{}, cancel context.CancelFunc)
		wantWake pacedwait.Wake
		wantErr  error
		wantTook time.Duration
	}{
		{"NoChange", nil, pacedwait.Wake{}, nil, wait},
		{"ChangeUnderTheFloor", func(changes chan struct{}, _ context.CancelFunc) {
			time.Sleep(300 * time.Millisecond)
			changes <- struct{}{}
		}, pacedwait.Wake{Changed: true}, nil, time.Second},
		{"ChangePastTheFloor", func(changes chan struct{}, _ context.CancelFunc) {
			time.Sleep(2 * time.Second)
			changes <- struct{}{}
		}, pacedwait.Wake{Changed: true}, nil, 2 * time.Second},
		{"ClosedChannel", func(changes chan struct{}, _ context.CancelFunc) {
			close(changes)
		}, pacedwait.Wake{Closed: true}, nil, wait},
		{"CancelledWhileTheFloorPasses", func(changes chan struct{}, cancel context.CancelFunc) {
			changes <- struct{}{}
			time.Sleep(500 * time.Millisecond)
			cancel()
		}, pacedwait.Wake{Changed: true}, context.Canceled, 500 * time.Millisecond},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				changes := make(chan struct{})
				if tt.act != nil {
					go tt.act(changes, cancel)
				}
				pacer := pacedwait.Pacer{Sleep: pacedwait.Sleep, Now: time.Now, Floor: time.Second, Ceiling: time.Minute}
				start := time.Now()

				wake, err := pacedwait.Pause(ctx, pacer, wait, start, changes)

				if wake != tt.wantWake || !errors.Is(err, tt.wantErr) {
					t.Errorf("Pause() = %+v, %v; want %+v, %v", wake, err, tt.wantWake, tt.wantErr)
				}
				if took := time.Since(start); took != tt.wantTook {
					t.Errorf("Pause() took %v; want %v", took, tt.wantTook)
				}
			})
		})
	}
}

func TestNextDoublesBetweenTheFloorAndTheCeiling(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	pacer := pacedwait.Pacer{Floor: time.Second, Ceiling: time.Minute}
	tests := []struct {
		name    string
		current time.Duration
		moved   bool
		want    time.Duration
	}{
		{"DoublesWhileIdle", 4 * time.Second, false, 8 * time.Second},
		{"StartsAtTheFloorFromNothing", 0, false, time.Second},
		{"StopsAtTheCeiling", 40 * time.Second, false, time.Minute},
		{"ReturnsToTheFloorOnAMove", 32 * time.Second, true, time.Second},
	}
	for _, tt := range tests {
		if got := pacer.Next(tt.current, tt.moved); got != tt.want {
			t.Errorf("%s: Next(%v, %t) = %v; want %v", tt.name, tt.current, tt.moved, got, tt.want)
		}
	}
}

func TestSleepWaitsItsTimeOrEndsWithItsContext(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		if err := pacedwait.Sleep(t.Context(), time.Hour); err != nil || time.Since(start) != time.Hour {
			t.Errorf("Sleep(1h) = %v after %v; want nil after an hour", err, time.Since(start))
		}

		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		start = time.Now()
		if err := pacedwait.Sleep(ctx, time.Hour); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != time.Minute {
			t.Errorf("Sleep(1h) under a one-minute context = %v after %v; want its error after a minute", err, time.Since(start))
		}
	})
}
