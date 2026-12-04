// pawlwiring_integration_test.go drives the production closures of a pawl run over a real beam pair and real git:
// its landing record seams, its autonomy seam and its beam mark.

package loomcli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pawlengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const beamPullRequestURL = "https://github.com/o/r/pull/7"

// TestPawlDeps_AutonomousReadsFullAsOn pins that the seam asks whether the beam's autonomy is halts or full.
func TestPawlDeps_AutonomousReadsFullAsOn(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPairWith(t, h, "b", fabricengine.AddOptions{SkipPush: true, Beam: true})
	beam, err := lymcwd.ResolveWorktree(h.PairCodeWorktree("b"))
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree(b) error = %v; want nil", err)
	}
	writeConfigFile(t, configengine.ConfigFile(beam.AnchorPath(), "beam"), "autonomy: full\n")

	deps, err := pawlDeps(beam, "b")
	if err != nil {
		t.Fatalf("pawlDeps(b) error = %v; want nil", err)
	}

	if !deps.Autonomous() {
		t.Error("Autonomous() = false under beam.autonomy full; want true")
	}
}

// TestPawlDeps_MarkBeamDropsTheAccountsTheBeamForkedWith pins the first mark of a new beam.
// The beam keeps neither account key its parent's beam.yaml set, so it follows the account set above it.
// Its other keys stay, and the drop is committed.
// A key set in the beam after its mark is its own, and a later mark leaves it.
// A removal that an earlier call wrote and did not commit is committed by the first mark.
func TestPawlDeps_MarkBeamDropsTheAccountsTheBeamForkedWith(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.SeedConfig(t, h, map[string]string{beamsetting.Module: "account: A\ntask_account: B\nmax_runs: 3\n"})
	hubforge.AddPairWith(t, h, "b", fabricengine.AddOptions{SkipPush: true})
	beam, err := lymcwd.ResolveWorktree(h.PairCodeWorktree("b"))
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree(b) error = %v; want nil", err)
	}
	anchor := beam.AnchorPath()
	deps, err := pawlDeps(beam, "b")
	if err != nil {
		t.Fatalf("pawlDeps(b) error = %v; want nil", err)
	}

	if err := deps.MarkBeam(); err != nil {
		t.Fatalf("MarkBeam() error = %v; want nil", err)
	}

	for _, key := range []string{beamsetting.AccountKey, beamsetting.TaskAccountKey} {
		if file, err := dobbyengine.OwnAccountFile(anchor, key); err != nil || file != "" {
			t.Errorf("OwnAccountFile(b, %s) = %q, %v after the first mark; want no file of the beam's setting it", key, file, err)
		}
	}
	if value, _, set, err := configengine.TopLevelValue(configengine.Dirs{Anchor: anchor}, dobbyengine.ConfigSpec(), dobbyengine.MaxRunsKey); err != nil || !set || value != 3 {
		t.Errorf("TopLevelValue(b, %s) = %v, set %v, %v after the first mark; want 3 kept", dobbyengine.MaxRunsKey, value, set, err)
	}
	if got := gitkit.Git(t, fabricengine.RecordsWorktree(beam), "status", "--porcelain"); got != "" {
		t.Errorf("records status = %q after the first mark; want the drop committed", got)
	}

	worktreeFile := configengine.ConfigFile(anchor, beamsetting.Module)
	writeConfigFile(t, worktreeFile, "account: C\n")
	if err := deps.MarkBeam(); err != nil {
		t.Fatalf("MarkBeam() on the marked pair error = %v; want nil", err)
	}
	if file, err := dobbyengine.OwnAccountFile(anchor, beamsetting.AccountKey); err != nil || file != worktreeFile {
		t.Errorf("OwnAccountFile(b, %s) = %q, %v after a later mark; want %q, the beam's own setting kept", beamsetting.AccountKey, file, err, worktreeFile)
	}

	hubforge.AddPairWith(t, h, "c", fabricengine.AddOptions{SkipPush: true})
	halted, err := lymcwd.ResolveWorktree(h.PairCodeWorktree("c"))
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree(c) error = %v; want nil", err)
	}
	writeConfigFile(t, configengine.ConfigFile(halted.AnchorPath(), beamsetting.Module), "max_runs: 3\n")
	haltedDeps, err := pawlDeps(halted, "c")
	if err != nil {
		t.Fatalf("pawlDeps(c) error = %v; want nil", err)
	}
	if err := haltedDeps.MarkBeam(); err != nil {
		t.Fatalf("MarkBeam(c) error = %v; want nil", err)
	}
	if got := gitkit.Git(t, fabricengine.RecordsWorktree(halted), "status", "--porcelain"); got != "" {
		t.Errorf("records status = %q after the mark of c; want the uncommitted removal committed", got)
	}
}

// TestBeamLandingRecordSeams_DropRewritesTheRecordAndCommitsTheLandingDirectory asserts the seams:
// the read seam names the pull request the landing record holds,
// and the drop seam rewrites the record with none and commits the landing directory.
func TestBeamLandingRecordSeams_DropRewritesTheRecordAndCommitsTheLandingDirectory(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPairWith(t, h, "b", fabricengine.AddOptions{SkipPush: true, Beam: true})
	beam, err := lymcwd.ResolveWorktree(h.PairCodeWorktree("b"))
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree(b) error = %v; want nil", err)
	}
	path, lockPath := loomengine.BeamLandingPath(beam), loomengine.BeamLandingLockPath(beam)
	held := pawlengine.LandingPullRequest{Number: 7, URL: beamPullRequestURL, PushedHead: "abc"}
	err = pawlengine.UpdateLanding(path, lockPath, "b", func(rec *pawlengine.LandingRecord) error {
		rec.PullRequest = &held
		return nil
	})
	if err != nil {
		t.Fatalf("UpdateLanding() error = %v; want nil", err)
	}
	read, drop := beamLandingRecordSeams(beam, "b")

	if got, found, err := read(); err != nil || !found || got != (landingshed.BeamPullRequest{Number: 7, URL: beamPullRequestURL}) {
		t.Fatalf("read() = %+v, %v, %v; want the recorded pull request", got, found, err)
	}
	if err := drop(); err != nil {
		t.Fatalf("drop() error = %v; want nil", err)
	}

	if got, found, err := read(); err != nil || found {
		t.Errorf("read() = %+v, %v, %v after the drop; want no pull request", got, found, err)
	}
	records := fabricengine.RecordsWorktree(beam)
	if got, want := gitkit.Git(t, records, "log", "-1", "--format=%s"), "loom: drop the landed pull request from the landing record of b"; got != want {
		t.Errorf("records commit subject = %q; want %q", got, want)
	}
	if got := gitkit.Git(t, records, "status", "--porcelain"); got != "" {
		t.Errorf("records status = %q; want the rewritten landing record committed", got)
	}
}
