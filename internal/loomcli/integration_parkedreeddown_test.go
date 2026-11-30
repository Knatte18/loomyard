// integration_parkedreeddown_test.go pins the reed down that closes a parked run's session, against a real tmux server.
// The down a dobby takes meets a run whose batten state reads running, under the dobby's own live record.
// It lets that run through only once its park mark is committed.

package loomcli

import (
	"context"
	"errors"
	"os/exec"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/reedcli"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// TestIntegrationParkedReedDown_ClosesTheSessionOnlyOnceTheMarkIsCommitted brings up the parked run's reed session.
// The run's batten state reads running and a live dobby record stands under its parent.
// With the park mark written but not committed, the down refuses the run as running and the session stays.
// Once the mark is committed, the same down ends the session.
func TestIntegrationParkedReedDown_ClosesTheSessionOnlyOnceTheMarkIsCommitted(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	tmuxPath := tmuxBinaryPath(t)
	a := newAwaitHub(t)
	hubforge.SeedConfig(t, a.h, map[string]string{"reed": reedengine.ConfigTemplate()})

	cfg, err := reedengine.LoadConfig(fabricengine.ConfigDirs(a.location), "reed")
	if err != nil {
		t.Fatalf("reedengine.LoadConfig() error = %v", err)
	}
	geom, err := hubgeom.ReedGeometry(a.location)
	if err != nil {
		t.Fatalf("hubgeom.ReedGeometry() error = %v", err)
	}
	tmuxkit.KillOnCleanup(t, tmuxPath, geom.SocketKey)
	eng := reedengine.New(cfg, geom, shuttleengines.EnvScrub())
	if _, err := eng.Up(); err != nil {
		t.Fatalf("reed Up() error = %v", err)
	}
	t.Cleanup(func() { _, _ = eng.Down() })
	sessionLive := func() bool {
		return exec.Command(tmuxPath, "-L", geom.SocketKey, "has-session", "-t", "="+eng.SessionName()).Run() == nil
	}

	a.seedRunningBattenRun()
	// This process stands in for the dobby, which is the caller of the down and is spared by it.
	if err := runproc.Register(fabriclayout.RunProcDir(a.h.Path), runproc.HubOwner, runproc.SelfRecord(runproc.RoleDobby)); err != nil {
		t.Fatalf("register the dobby: %v", err)
	}

	a.seedRecord(loomshed.AheadVerdictWait)
	err = loomshed.UpdatePlanAhead(loomengine.PlanAheadRecordPath(a.location), loomengine.PlanAheadRecordLockPath(a.location),
		func(record loomshed.PlanAheadRecord, _ bool) (loomshed.PlanAheadRecord, error) {
			record.Parked = loomshed.NameAheadAwait
			return record, nil
		})
	if err != nil {
		t.Fatalf("write the park mark: %v", err)
	}

	if _, err := reedcli.DownWorktree(context.Background(), a.location); !errors.Is(err, pairteardown.ErrRunRunning) {
		t.Fatalf("DownWorktree() with the mark uncommitted error = %v; want one wrapping ErrRunRunning", err)
	}
	if !sessionLive() {
		t.Fatalf("the session is gone after the refused down; want it live")
	}

	rel := loomengine.PlanAheadRecordRel()
	if _, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), a.location, []string{rel}, "test: park the run", fabricengine.EnvSyncOptions()); err != nil {
		t.Fatalf("commit the park mark: %v", err)
	}
	if _, err := reedcli.DownWorktree(context.Background(), a.location); err != nil {
		t.Fatalf("DownWorktree() with the mark committed error = %v; want none", err)
	}
	if sessionLive() {
		t.Errorf("the session is live after the down of the parked run; want it ended")
	}
}
