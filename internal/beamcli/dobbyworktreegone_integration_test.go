//go:build !windows

// dobbyworktreegone_integration_test.go drives a beam's dobby over a real hub and tmux server.
// The beam's worktree was removed with no teardown, which leaves the beam's session up.

package beamcli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
	"github.com/Knatte18/loomyard/internal/triageagent"
)

func TestDobbyLeavesNoHelperAgentBehindAVanishedBeamWorktree(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()

	h := hubforge.CopyRegistered(t, &taskHub)
	prime := h.Location
	cfg, err := reedengine.LoadConfig(fabricengine.ConfigDirs(prime), "reed")
	if err != nil {
		t.Fatalf("LoadConfig(reed) = %v; want nil", err)
	}
	if _, err := exec.LookPath(cfg.Tmux); err != nil {
		t.Skipf("the configured multiplexer %q is not on this machine: %v", cfg.Tmux, err)
	}
	socket := reedengine.ServerName(h.Path)
	tmuxkit.KillOnCleanup(t, cfg.Tmux, socket)

	beam, err := lymcwd.NamedWorktreeForWrite(prime.HubPath, "task1")
	if err != nil {
		t.Fatalf("NamedWorktreeForWrite(task1) = %v; want nil", err)
	}
	reed, _, err := hubgeom.ReedEngine(beam)
	if err != nil {
		t.Fatalf("ReedEngine(task1) = %v; want nil", err)
	}
	guids := map[string]string{}
	for _, role := range []string{"board-tidy", "piecer", "triage"} {
		strand, err := reed.AddStrand(reedengine.AddSpec{Role: role, Cmd: "sleep 300", Display: render.Display{Anchor: render.AnchorOwnWindow}})
		if err != nil {
			t.Fatalf("AddStrand(%s) = %v; want nil", role, err)
		}
		guids[role] = strand.GUID
	}

	geom, err := hubgeom.DobbyGeometry(prime, "task1")
	if err != nil {
		t.Fatalf("DobbyGeometry(task1) = %v; want nil", err)
	}
	if err := os.MkdirAll(filepath.Dir(geom.StatePath), 0o755); err != nil {
		t.Fatalf("MkdirAll() = %v; want nil", err)
	}
	deadline := time.Now().Add(time.Hour)
	err = dobbyengine.UpdateState(geom.StatePath, func(s *dobbyengine.State) error {
		s.Tidy = &dobbyengine.TidyState{StrandGUID: guids["board-tidy"], Deadline: deadline}
		s.Piecers = []dobbyengine.PiecerState{{Slug: "member", Key: "driver", StrandGUID: guids["piecer"], Deadline: deadline}}
		return nil
	})
	if err != nil {
		t.Fatalf("UpdateState() = %v; want nil", err)
	}
	record := triageagent.Record{StrandGUID: guids["triage"], Dir: t.TempDir(), Deadline: deadline}
	if err := state.WriteJSON(geom.TriageRecord, geom.TriageRecord+".lock", record); err != nil {
		t.Fatalf("WriteJSON(triage record) = %v; want nil", err)
	}

	deps, err := hubDobbyDeps(prime, geom)
	if err != nil {
		t.Fatalf("hubDobbyDeps(task1) = %v; want nil", err)
	}
	// These act on the machine or on the test process: the process registry, a memory scope, the journal and the launcher.
	deps.Locked, deps.Confine, deps.OOMKills, deps.Watch, deps.CatchUp = nil, nil, nil, nil, dobbyengine.CatchUpDeps{}
	if err := os.Remove(filepath.Join(beam.WorktreePath(), ".git")); err != nil {
		t.Fatalf("remove the beam's git link: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	if err := dobbyengine.Run(ctx, geom, deps); err != nil {
		t.Fatalf("Run() = %v; want nil", err)
	}

	if ctx.Err() != nil {
		t.Fatal("the dobby ran until the test's deadline; want it ended by the vanished worktree")
	}
	session := reedengine.SessionName(beam.WorktreePath())
	sessions, err := reedengine.ListSessions(cfg.Tmux, socket)
	if err != nil && !reedengine.IsNoServer(err) {
		t.Fatalf("ListSessions() = %v; want nil or no server", err)
	}
	if slices.Contains(sessions, session) {
		t.Errorf("the session %s is up after the dobby ended; want it ended", session)
		rows, err := reed.Directory()
		if err != nil {
			t.Fatalf("Directory() = %v; want nil", err)
		}
		for _, row := range rows {
			t.Errorf("the helper agent %s after the dobby ended: live = %t; want its session ended", row.Name, row.Live)
		}
	}
}
