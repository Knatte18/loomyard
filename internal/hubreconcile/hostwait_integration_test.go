// hostwait_integration_test.go pins what a reconcile does under the hub lock while origin's host has a standing wait.

package hubreconcile_test

import (
	"context"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hostwait"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestEnsureSleepsNoHostWaitUnderTheHubLock(t *testing.T) {
	tiergate.Require(t, 1)
	// Not parallel: it installs the process-wide host gate and probe.
	h := newStaleHub(t)
	geom := geometryOf(h)
	deleteBoardLoomDefault(t, h)
	// The hermetic git environment refuses the https transport, so no call reaches the network.
	gitkit.Git(t, h.BoardDir(), "remote", "set-url", "origin", "https://github.com/o/r.git")
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	var underLock time.Duration
	gate := hostwait.Gate{
		Dir: t.TempDir(),
		Now: func() time.Time { return now },
		Sleep: func(d time.Duration) {
			held, err := lock.Held(geom.LockPath())
			if err != nil {
				t.Errorf("Held() = %v; want nil", err)
			}
			if held {
				underLock += d
			}
			now = now.Add(d)
		},
	}
	t.Cleanup(gitexec.SetHostGate(gate))
	t.Cleanup(gitexec.SetHostProbe(func(context.Context, string, string) bool { return false }))
	// Five calls in a row did not reach the host, so its wait has grown to the longest one.
	for range 5 {
		if err := gate.NoteNetworkFailure("github.com", now); err != nil {
			t.Fatalf("NoteNetworkFailure() = %v; want nil", err)
		}
	}

	err := hubreconcile.Ensure(geom, hubreconcile.Options{})

	if underLock > 0 {
		t.Errorf("host wait slept while the hub lock was held = %v (Ensure() = %v); want none, since every other lym command gives up on that lock after %v",
			underLock, err, hubreconcile.DefaultLockWait)
	}
	assertStamped(t, geom, false, "although the board could not be brought up to date")
}
