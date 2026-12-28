// smoke_conditionpause_test.go holds the flow scenario of a run that stops at its own pause condition:
// the run's terminal session is gone once its driver is, and a resume opens it again.

package loomcli

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
)

// driverStopPatience bounds the wait for a driver with no agent to start to reach its stop and exit.
const driverStopPatience = 60 * time.Second

// runConditionPauseClosesSession starts a go-driven run without batten that pauses after Preflight.
// It checks that the run's session goes with its driver.
// The resume then stops at Record-Seed, which finds no stored record: a halt someone must look at keeps the session.
func runConditionPauseClosesSession(t *testing.T, exe string, loc *lymcwd.Location, worktree string) {
	registerPairTeardown(t, loc, worktree)
	turnStopAgentsOff(t, loc)
	parent := seedGoRun(t, loc, shedrun.RecipeArras)
	if err := loomshed.Seed(shedrun.StatusFile(loc, shedrun.SelfRunID), shedrun.StatusLock(loc, shedrun.SelfRunID), flowConditionPauseSlug, parent); err != nil {
		t.Fatalf("loomshed.Seed: %v", err)
	}
	mustRun := func(args ...string) {
		t.Helper()
		limit := lymVerbTimeout
		if args[1] == "start" {
			limit = loomStartTimeout
		}
		out, code, err := runLoomCLIWithEnvNoFatal(exe, worktree, skipWalkPush, limit, args...)
		if err != nil || code != 0 {
			t.Fatalf("lym %v = exit %d, %v; output: %s", args, code, err, out)
		}
	}
	requireStop := func(want shedengine.State, wantProducer string, wantSession bool) {
		t.Helper()
		var st shedengine.Status
		var err error
		// A resume returns before the driver it spawned holds its lock, so a free lock alone proves no stop.
		stopped := pollkit.Until(driverStopPatience, 50*time.Millisecond, func() bool {
			st, _, err = state.ReadJSON[shedengine.Status](shedrun.StatusFile(loc, shedrun.SelfRunID), shedrun.StatusLock(loc, shedrun.SelfRunID))
			return err == nil && st.State == want && st.CurrentProducer == wantProducer
		})
		if !stopped {
			t.Fatalf("status = %s at %s (error %q), %v; want %s at %s", st.State, st.CurrentProducer, st.Error, err, want, wantProducer)
		}
		waitRunLockFree(t, loc, driverStopPatience)
		_, err = probeReedEngine(t, loc).Status()
		if live := err == nil; live != wantSession {
			t.Errorf("session live at the %s stop = %t (%v); want %t", want, live, err, wantSession)
		}
	}

	mustRun("loom", "pause", "--after", loomshed.NamePreflight)
	mustRun("loom", "start")
	requireStop(shedengine.StatePaused, loomshed.NameRecordSeed, false)

	mustRun("loom", "resume")
	requireStop(shedengine.StateBlocked, loomshed.NameRecordSeed, true)
}
