// recordsfamily_beam_test.go drives the production closures of a pawl run over real beam pairs and real git:
// its autonomy seam, its beam mark and its landing record seams.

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

const (
	beamPullRequestURL = "https://github.com/o/r/pull/7"

	// recordsAutonomyBeam and recordsLandingBeam are the beam pairs, marked as beams when the template is built.
	recordsAutonomyBeam = "autonomy-beam"
	recordsLandingBeam  = "landing-beam"
	// recordsMarkedPair and recordsHaltedPair are plain pairs, whose beam mark is the step's own work.
	recordsMarkedPair = "marked-pair"
	recordsHaltedPair = "halted-pair"
)

// recordsBeamPairsRegistration is the template of a hub holding two beam pairs and two plain pairs.
// The beam pairs are added first, so they see a hub with no beam config of its own.
// The hub's beam config sets both account keys and max_runs.
// It is committed before the plain pairs are added, so they fork holding it.
var recordsBeamPairsRegistration = &hubforge.Registration{
	Key:  "loomcli-records-beam-pairs",
	Base: hubforge.Shape{Anchor: "."},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		hubforge.AddPairWith(tb, h, recordsAutonomyBeam, fabricengine.AddOptions{Beam: true})
		hubforge.AddPairWith(tb, h, recordsLandingBeam, fabricengine.AddOptions{Beam: true})
		hubforge.SeedConfig(tb, h, map[string]string{beamsetting.Module: "account: A\ntask_account: B\nmax_runs: 3\n"})
		hubforge.AddPair(tb, h, recordsMarkedPair)
		hubforge.AddPair(tb, h, recordsHaltedPair)
	},
}

// TestRecordsFamily_BeamPairClosuresWriteTheirRecords drives the pawl run's production closures.
// They run over one copy of the beam hub.
// The autonomy seam reads the beam's autonomy.
// The beam mark drops the accounts the beam forked with and commits the drop.
// The landing record seams read and drop the recorded pull request and commit the landing directory.
// Each step works on a pair of its own, so the steps share the hub and not a pair's state.
func TestRecordsFamily_BeamPairClosuresWriteTheirRecords(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyRegistered(t, recordsBeamPairsRegistration)
	resolve := func(t *testing.T, slug string) *lymcwd.Location {
		t.Helper()
		location, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
		if err != nil {
			t.Fatalf("lymcwd.ResolveWorktree(%s) error = %v; want nil", slug, err)
		}
		return location
	}

	// The seam asks whether the beam's autonomy is halts or full.
	t.Run("AutonomousReadsFullAsOn", func(t *testing.T) {
		beam := resolve(t, recordsAutonomyBeam)
		writeConfigFile(t, configengine.ConfigFile(beam.AnchorPath(), "beam"), "autonomy: full\n")

		deps, err := pawlDeps(beam, recordsAutonomyBeam)
		if err != nil {
			t.Fatalf("pawlDeps(%s) error = %v; want nil", recordsAutonomyBeam, err)
		}

		if !deps.Autonomous() {
			t.Error("Autonomous() = false under beam.autonomy full; want true")
		}
	})

	// The first mark of a new beam keeps neither account key its parent's beam.yaml set.
	// It follows the account set above it.
	// Its other keys stay, and the drop is committed.
	// A key set in the beam after its mark is its own, and a later mark leaves it.
	// A removal that an earlier call wrote and did not commit is committed by the first mark.
	t.Run("MarkBeamDropsTheAccountsTheBeamForkedWith", func(t *testing.T) {
		beam := resolve(t, recordsMarkedPair)
		anchor := beam.AnchorPath()
		deps, err := pawlDeps(beam, recordsMarkedPair)
		if err != nil {
			t.Fatalf("pawlDeps(%s) error = %v; want nil", recordsMarkedPair, err)
		}

		if err := deps.MarkBeam(); err != nil {
			t.Fatalf("MarkBeam() error = %v; want nil", err)
		}

		for _, key := range []string{beamsetting.AccountKey, beamsetting.TaskAccountKey} {
			if file, err := dobbyengine.OwnAccountFile(configengine.Dirs{Anchor: anchor}, key); err != nil || file != "" {
				t.Errorf("OwnAccountFile(%s, %s) = %q, %v after the first mark; want no file of the beam's setting it", recordsMarkedPair, key, file, err)
			}
		}
		if value, _, set, err := configengine.TopLevelValue(configengine.Dirs{Anchor: anchor}, dobbyengine.ConfigSpec(), dobbyengine.MaxRunsKey); err != nil || !set || value != 3 {
			t.Errorf("TopLevelValue(%s, %s) = %v, set %v, %v after the first mark; want 3 kept", recordsMarkedPair, dobbyengine.MaxRunsKey, value, set, err)
		}
		if got := gitkit.Git(t, fabricengine.RecordsWorktree(beam), "status", "--porcelain"); got != "" {
			t.Errorf("records status = %q after the first mark; want the drop committed", got)
		}

		worktreeFile := configengine.ConfigFile(anchor, beamsetting.Module)
		writeConfigFile(t, worktreeFile, "account: C\n")
		if err := deps.MarkBeam(); err != nil {
			t.Fatalf("MarkBeam() on the marked pair error = %v; want nil", err)
		}
		if file, err := dobbyengine.OwnAccountFile(configengine.Dirs{Anchor: anchor}, beamsetting.AccountKey); err != nil || file != worktreeFile {
			t.Errorf("OwnAccountFile(%s, %s) = %q, %v after a later mark; want %q, the beam's own setting kept", recordsMarkedPair, beamsetting.AccountKey, file, err, worktreeFile)
		}

		halted := resolve(t, recordsHaltedPair)
		writeConfigFile(t, configengine.ConfigFile(halted.AnchorPath(), beamsetting.Module), "max_runs: 3\n")
		haltedDeps, err := pawlDeps(halted, recordsHaltedPair)
		if err != nil {
			t.Fatalf("pawlDeps(%s) error = %v; want nil", recordsHaltedPair, err)
		}
		if err := haltedDeps.MarkBeam(); err != nil {
			t.Fatalf("MarkBeam(%s) error = %v; want nil", recordsHaltedPair, err)
		}
		if got := gitkit.Git(t, fabricengine.RecordsWorktree(halted), "status", "--porcelain"); got != "" {
			t.Errorf("records status = %q after the mark of %s; want the uncommitted removal committed", got, recordsHaltedPair)
		}
	})

	// The read seam names the pull request the landing record holds.
	// The drop seam rewrites the record with none and commits the landing directory.
	t.Run("LandingRecordDropRewritesTheRecordAndCommitsTheLandingDirectory", func(t *testing.T) {
		beam := resolve(t, recordsLandingBeam)
		path, lockPath := loomengine.BeamLandingPath(beam), loomengine.BeamLandingLockPath(beam)
		held := pawlengine.LandingPullRequest{Number: 7, URL: beamPullRequestURL, PushedHead: "abc"}
		err := pawlengine.UpdateLanding(path, lockPath, recordsLandingBeam, func(rec *pawlengine.LandingRecord) error {
			rec.PullRequest = &held
			return nil
		})
		if err != nil {
			t.Fatalf("UpdateLanding() error = %v; want nil", err)
		}
		read, drop := beamLandingRecordSeams(beam, recordsLandingBeam)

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
		if got, want := gitkit.Git(t, records, "log", "-1", "--format=%s"), "loom: drop the landed pull request from the landing record of "+recordsLandingBeam; got != want {
			t.Errorf("records commit subject = %q; want %q", got, want)
		}
		if got := gitkit.Git(t, records, "status", "--porcelain"); got != "" {
			t.Errorf("records status = %q; want the rewritten landing record committed", got)
		}
	})
}
