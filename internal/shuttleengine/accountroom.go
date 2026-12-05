// accountroom.go holds a launch attempt until its engine finds an account with room for the launch's session,
// and no pause covers the launch.
// The wait asks the engine again on a backing-off timer.
// The engine keeps the wait where an account overview reads it.

package shuttleengine

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

const (
	// accountRoomWaitBase is the first wait between two asks for account room.
	accountRoomWaitBase = 15 * time.Second
	// accountRoomWaitCeiling is the longest wait between two asks for account room.
	// An engine shows a launch's wait while its asks come at least this often.
	accountRoomWaitCeiling = time.Minute
)

// LaunchRoomKeeper is the optional capability of an engine whose fresh launches may wait for account room.
type LaunchRoomKeeper interface {
	// ReserveLaunchRoom asks whether an account has room for the session a fresh launch of spec starts now.
	// expected is how long that session is expected to run, zero when unknown.
	// A known time admits the launch only on an account whose usage windows have room for the session to its end.
	// An admitted answer lets the launch go, and the engine holds the room for the launch's Prepare to take.
	// A refusal names the account the engine would take first and why it refuses,
	// and the engine keeps the wait for an account overview until a later ask is admitted or the asks stop.
	// A launch the engine never holds, such as one held to a fixed account, is admitted at once.
	// A non-nil error refuses the launch, naming why the engine cannot judge it and the way forward.
	ReserveLaunchRoom(spec Spec, expected time.Duration) (LaunchRoom, error)
}

// SetLaunchEstimate sets the function that tells how long the session a fresh launch of a spec is expected to run.
// The wait for account room asks it once per launch attempt and hands its answer to every ask; zero means unknown.
// A nil fn, the default, leaves every launch's time unknown.
func (r *Runner) SetLaunchEstimate(fn func(Spec) time.Duration) {
	r.launchEstimate = fn
}

// LaunchRoom is the answer to one ask for a fresh launch's account room.
type LaunchRoom struct {
	// Admitted reports that the launch may go now.
	Admitted bool
	// Account is the account the engine would take first; zero when admitted.
	Account AccountPick
	// Forecast is that account's window forecasts with the session, such as `5h 97%, 7d 60%`; empty when admitted.
	Forecast string
	// Reason says why that account admits no session; empty when admitted.
	Reason string
}

// waitForLaunchClearance holds one launch attempt of spec until its engine admits it and no pause covers it.
// A pause that began during the wait for room is honoured.
// Room is asked for again once such a pause lifts, since the room the first admission held may have lapsed meanwhile.
// It repeats until a pass finds no pause holding the launch.
func (r *Runner) waitForLaunchClearance(engine Engine, spec Spec) error {
	for {
		if err := r.waitForAccountRoom(engine, spec); err != nil {
			return err
		}
		held, err := r.waitWhileCoveredReporting(r.pause.Slug)
		if err != nil {
			return fmt.Errorf("shuttle: wait for the pause to lift: %w", err)
		}
		if !held {
			return nil
		}
	}
}

// waitWhileCovered returns once no pause covers slug, at once for a runner told no pause geometry.
// It writes its one line to stderr and to the trace, and sleeps on the runner's clock.
func (r *Runner) waitWhileCovered(slug string) error {
	_, err := r.waitWhileCoveredReporting(slug)
	return err
}

// waitWhileCoveredReporting is waitWhileCovered that also reports whether a pause held it.
func (r *Runner) waitWhileCoveredReporting(slug string) (bool, error) {
	if r.pause.RecordPath == "" {
		return false, nil
	}
	held := false
	err := pauserecord.WaitUncovered(context.Background(), r.pause.RecordPath, slug, pauserecord.Waiter{
		Notify: func(line string) {
			held = true
			fmt.Fprintln(os.Stderr, line)
			logger.Info("shuttle: run start held by a pause", "line", line)
		},
		Sleep: func(ctx context.Context, d time.Duration) error {
			r.clock.Sleep(d)
			return ctx.Err()
		},
	})
	return held, err
}

// waitForAccountRoom holds a fresh launch of spec until engine admits it.
// The wait between two asks starts at accountRoomWaitBase and doubles to accountRoomWaitCeiling.
// It returns at once for a resume, whose session keeps its account, and for an engine without the capability.
// Every ask carries the session's expected time, which the launch estimate tells once before the first.
// The first refusal is told on stderr and logged, and so is the admission that ends a wait.
func (r *Runner) waitForAccountRoom(engine Engine, spec Spec) error {
	keeper, keeps := engine.(LaunchRoomKeeper)
	if !keeps || spec.ResumeSessionID != "" {
		return nil
	}
	var expected time.Duration
	if r.launchEstimate != nil {
		expected = r.launchEstimate(spec)
	}
	wait := accountRoomWaitBase
	var since time.Time
	for {
		room, err := keeper.ReserveLaunchRoom(spec, expected)
		if err != nil {
			return fmt.Errorf("shuttle: ask for account room: %w", err)
		}
		if room.Admitted {
			if !since.IsZero() {
				logger.Info("shuttle: an account has room for the held launch", "waited", r.clock.Now().Sub(since))
			}
			return nil
		}
		if since.IsZero() {
			since = r.clock.Now()
			account := fmt.Sprintf("%s [%d]", room.Account.Letter, room.Account.Number)
			fmt.Fprintf(os.Stderr, "lym: launch held until an account has room; %s, forecast %s: %s\n", account, room.Forecast, room.Reason)
			logger.Info("shuttle: launch waits for account room", "account", account, "forecast", room.Forecast, "reason", room.Reason, "expected", expected)
		}
		r.clock.Sleep(wait)
		wait = min(wait*2, accountRoomWaitCeiling)
	}
}
