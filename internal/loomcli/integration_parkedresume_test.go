// integration_parkedresume_test.go pins the resume pass of a parked run, against a real tmux server.
// The built lym runs `batten run --resume-parked` in the prime, which spawns the child's own start in the pair.
// That start brings up the reed session the parked run no longer has.

package loomcli

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// TestIntegrationParkedResume_ReopensTheSession runs the resume pass over a run parked at Ahead-Await with no session.
// The dependency stays pending, so the resumed driver parks again without starting an agent.
// The pass must leave the pair's reed session live.
func TestIntegrationParkedResume_ReopensTheSession(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	tmuxPath := tmuxBinaryPath(t)
	exe := lymbin.Build(t)
	a := newAwaitHub(t)
	hubforge.SeedConfig(t, a.h, map[string]string{
		"claude":  claudeConfigWithBinary(providerlessBinary),
		"motif":   fastDeadlineMotifConfig(),
		"reed":    reedengine.ConfigTemplate(),
		"shuttle": providerlessShuttleConfig(),
		"webster": websterengine.ConfigTemplate(),
	})
	worktree := a.h.PairCodeWorktree(hubforge.TemplatePairSlug)
	registerBootstrapTeardown(t, a.location, worktree)

	recorded, found, err := fabricengine.ReadOrigin(a.location)
	if err != nil || !found {
		t.Fatalf("ReadOrigin() = found %v, error %v; want the pair's origin record", found, err)
	}
	childSeed := shedrun.Seed{Recipe: shedrun.RecipeJacquard, Driver: shedrun.DriverGo, Params: map[string]string{"parent": recorded.ParentBranch}}
	if err := shedrun.WriteSeed(a.location, shedrun.SelfRunID, childSeed); err != nil {
		t.Fatalf("WriteSeed() error = %v", err)
	}
	a.parkAtAheadAwait()

	prime := a.prime()
	slug := hubforge.TemplatePairSlug
	a.seedRunningBattenRun()
	geometry, err := hubgeom.DobbyGeometry(prime, prime.WorktreeName)
	if err != nil {
		t.Fatalf("hubgeom.DobbyGeometry() error = %v", err)
	}
	if err := dobbyengine.UpdateState(geometry.StatePath, func(dobby *dobbyengine.State) error {
		dobby.Runs = map[string]dobbyengine.RunState{slug: {}}
		return nil
	}); err != nil {
		t.Fatalf("dobbyengine.UpdateState() error = %v", err)
	}
	// The held lock reads as a live dobby, so the pass starts none that could close the session again.
	a.holdLock(geometry.LockPath)

	engine := probeReedEngine(t, a.location)
	reedGeometry, err := hubgeom.ReedGeometry(a.location)
	if err != nil {
		t.Fatalf("hubgeom.ReedGeometry() error = %v", err)
	}
	sessionLive := func() bool {
		return exec.Command(tmuxPath, "-L", reedGeometry.SocketKey, "has-session", "-t", "="+engine.SessionName()).Run() == nil
	}
	if sessionLive() {
		t.Fatalf("the session is live before the resume pass; want none")
	}

	output, code, err := lymbin.RunWithEnv(exe, filepath.Join(prime.WorktreePath(), prime.AnchorRel), skipWalkPush, 2*time.Minute,
		"batten", "run", slug, "--"+shedrun.ResumeParkedFlag)
	if err != nil || code != 0 {
		t.Fatalf("batten run --resume-parked = exit %d, error %v; output: %s", code, err, output)
	}

	if !sessionLive() {
		t.Errorf("the session is not live after the resume pass; want it reopened; output: %s", output)
	}
}

// seedRunningBattenRun writes batten's seed and a status running at Run-Shed for the pair's run, in the prime.
func (a *awaitHub) seedRunningBattenRun() {
	a.t.Helper()
	prime := a.prime()
	for path, content := range map[string]string{
		shedrun.SeedFile(prime, hubforge.TemplatePairSlug):   `{"recipe":"batten","driver":"go"}`,
		shedrun.StatusFile(prime, hubforge.TemplatePairSlug): `{"state":"running","current_producer":"Run-Shed"}`,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			a.t.Fatalf("create %s: %v", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			a.t.Fatalf("write %s: %v", path, err)
		}
	}
}
