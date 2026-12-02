// revive_test.go pins the revival trigger inside the boot and the Revive predicate against the fake tmux.

package reedengine

import (
	"runtime"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// reviveTestEngine builds an engine whose boot reaches the point where it would create its session:
// the multiplexer probe passes and the session is not live.
func reviveTestEngine(t *testing.T) (*Engine, *fakeTmux) {
	t.Helper()
	e := newTestEngine(t)
	e.cfg.DebugLog = "0"
	e.cfg.Mouse = "off"
	// The boot refuses a shell that does not resolve before any tmux round trip.
	if runtime.GOOS != "windows" {
		e.cfg.Shell = "sh"
	}
	fake := installFakeTmux(t, e)
	fake.answer("-V", fakeVersionOutput, nil)
	fake.answer("list-commands", fakeFullCommandsOutput(), nil)
	fake.answer("has-session", "", exitCodeErr{code: 1})
	return e, fake
}

func recordSession(t *testing.T, e *Engine) {
	t.Helper()
	if err := SaveState(e.stateDir(), &ReedState{Session: e.SessionName()}); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
}

func toldSpawnOrder() func() ([]ReviveEntry, error) {
	return func() ([]ReviveEntry, error) { return nil, nil }
}

// TestEnsureServerAndSession_NoRevivalDueCreatesTheSession pins that the boot creates the session.
// It does so when no revival is due: a first boot, a nil spawn order and the skip each do.
// The nonexistent multiplexer binary refuses that creation as "start tmux".
func TestEnsureServerAndSession_NoRevivalDueCreatesTheSession(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name     string
		recorded bool
		spawn    func() ([]ReviveEntry, error)
		skip     bool
	}{
		{name: "FirstBootCreates", spawn: toldSpawnOrder()},
		{name: "NilSpawnOrderCreates", recorded: true},
		{name: "SkipSetCreates", recorded: true, spawn: toldSpawnOrder(), skip: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, _ := reviveTestEngine(t)
			e.geom.SpawnOrder = tt.spawn
			e.skipRevival = tt.skip
			if tt.recorded {
				recordSession(t, e)
			}

			_, _, err := e.ensureServerAndSessionLocked()

			if err == nil || !strings.Contains(err.Error(), "start tmux") {
				t.Errorf("ensureServerAndSessionLocked() error = %v, want it to reach the session spawn", err)
			}
		})
	}
}

// TestRevive_CreatesNothingWithoutThePredicate pins that Revive reports false and spawns nothing.
// It covers a worktree that records no session and one whose recorded session is live.
func TestRevive_CreatesNothingWithoutThePredicate(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name      string
		recorded  bool
		liveSess  bool
		wantCalls int
	}{
		{name: "NoRecordedSession", wantCalls: 0},
		{name: "SessionLive", recorded: true, liveSess: true, wantCalls: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, fake := reviveTestEngine(t)
			if tt.recorded {
				recordSession(t, e)
			}
			if tt.liveSess {
				fake.answer("has-session", "", nil)
			}

			revived, err := e.Revive()

			if revived || err != nil {
				t.Errorf("Revive() = (%v, %v), want (false, nil)", revived, err)
			}
			if calls := fake.Calls(); len(calls) != tt.wantCalls {
				t.Errorf("Revive() issued tmux calls %v, want %d (only the liveness check)", calls, tt.wantCalls)
			}
		})
	}
}
