// serverlock_test.go pins at tier0 that a boot holds the hub-wide server lock from its session check through its spawn.

package reedengine

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// serverLockHeld reports whether something holds the server lock filed in dir.
// It tries to take the lock and releases it at once.
func serverLockHeld(t *testing.T, dir string) bool {
	t.Helper()
	l, locked, err := lock.TryAcquireWriteLock(filepath.Join(dir, serverLockFileName))
	if err != nil {
		t.Errorf("try the server lock: %v", err)
		return false
	}
	if locked {
		l.Release()
	}
	return !locked
}

// TestEnsureServerAndSession_HoldsTheServerLockFromItsSessionCheckThroughItsSpawn pins the boot's lock discipline.
// A boot holds the server lock on every session check it makes and on the spawn that follows them.
// A sibling worktree's Down then cannot find the server empty and end it between that check and the spawn.
func TestEnsureServerAndSession_HoldsTheServerLockFromItsSessionCheckThroughItsSpawn(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	e, fake := reviveTestEngine(t)
	// A told tmux runs the spawn's new-session through the fake, so the fake sees whether the spawn holds the lock.
	e.toldTmux = true
	spawnRefused := errors.New("spawn refused")
	var locked, unlocked []string
	record := func(verb string, err error) {
		fake.answerFunc(verb, func([]string) (string, error) {
			if serverLockHeld(t, e.geom.LogsDir) {
				locked = append(locked, verb)
			} else {
				unlocked = append(unlocked, verb)
			}
			return "", err
		})
	}
	record("has-session", exitCodeErr{code: 1})
	record("list-sessions", nil)
	record("new-session", spawnRefused)

	_, _, err := e.ensureServerAndSessionLocked()

	if !errors.Is(err, spawnRefused) {
		t.Fatalf("ensureServerAndSessionLocked() error = %v; want the scripted spawn refusal", err)
	}
	if len(unlocked) != 0 {
		t.Errorf("boot calls made without the server lock = %v; want none", unlocked)
	}
	if !slices.Contains(locked, "has-session") || !slices.Contains(locked, "new-session") {
		t.Errorf("boot calls made under the server lock = %v; want has-session and new-session among them", locked)
	}
}
