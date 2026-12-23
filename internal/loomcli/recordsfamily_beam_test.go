// recordsfamily_beam_test.go drives the production closures of a pawl run over real beam pairs and real git:
// its beam mark and its landing record seams.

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
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

const (
	beamPullRequestURL = "https://github.com/o/r/pull/7"

	// recordsMarkedPair is a plain pair, whose beam mark is the step's own work.
	recordsMarkedPair = "marked-pair"
)

// TestRecordsFamily_BeamPairClosuresWriteTheirRecords drives the pawl run's production closures.
// They run over one copy of the beam hub, whose beam testBeam sees a hub with no beam config of its own.
// The copy then gets a hub beam config that sets both account keys, pull_request and max_runs.
// It also gets the pair recordsMarkedPair, which forks holding that config.
// The beam mark drops the accounts the beam forked with, turns its pull requests off and commits both.
// The landing record seams read and drop the recorded pull request and commit the landing directory.
// Each step works on a pair of its own, so the steps share the hub and not a pair's state.
func TestRecordsFamily_BeamPairClosuresWriteTheirRecords(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := copyHubTemplate(t, beamHubRegistration)
	hubforge.SeedConfig(t, h, map[string]string{beamsetting.Module: "account: A\ntask_account: B\npull_request: trail\nmax_runs: 3\n"})
	hubforge.AddPair(t, h, recordsMarkedPair)
	resolve := func(t *testing.T, slug string) *lymcwd.Location {
		t.Helper()
		location, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
		if err != nil {
			t.Fatalf("lymcwd.ResolveWorktree(%s) error = %v; want nil", slug, err)
		}
		return location
	}

	// The first mark of a new beam keeps neither account key its parent's beam.yaml set.
	// It follows the account set above it.
	// Its pull_request is off whatever its parent set, its other keys stay, and the file is committed.
	// A pull_request set on the marked beam survives a second call, as a resumed run makes.
	t.Run("MarkBeamGivesANewBeamItsStartSettingsOnce", func(t *testing.T) {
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
		requirePullRequest := func(when, want string) {
			t.Helper()
			value, _, set, err := configengine.TopLevelValue(configengine.Dirs{Anchor: anchor}, dobbyengine.ConfigSpec(), beamsetting.PullRequestKey)
			if err != nil || !set || value != want {
				t.Errorf("TopLevelValue(%s, %s) = %v, set %v, %v after %s; want %s", recordsMarkedPair, beamsetting.PullRequestKey, value, set, err, when, want)
			}
		}
		requirePullRequest("the first mark", "off")
		if got := gitkit.Git(t, fabricengine.RecordsWorktree(beam), "status", "--porcelain"); got != "" {
			t.Errorf("records status = %q after the first mark; want the start settings committed", got)
		}

		review := []yamlengine.KV{{Key: beamsetting.PullRequestKey, Value: "review"}}
		if _, err := configengine.Set(fabricengine.ConfigDirs(beam), dobbyengine.ConfigSpec(), configengine.LayerWorktree, review); err != nil {
			t.Fatalf("set %s on the marked beam: %v", beamsetting.PullRequestKey, err)
		}
		if err := deps.MarkBeam(); err != nil {
			t.Fatalf("second MarkBeam() error = %v; want nil", err)
		}
		requirePullRequest("a second call on the marked beam", "review")
	})

	// The read seam names the pull request the landing record holds.
	// The drop seam rewrites the record with none and commits the landing directory.
	t.Run("LandingRecordDropRewritesTheRecordAndCommitsTheLandingDirectory", func(t *testing.T) {
		beam := resolve(t, testBeam)
		path, lockPath := loomengine.BeamLandingPath(beam), loomengine.BeamLandingLockPath(beam)
		held := pawlengine.LandingPullRequest{Number: 7, URL: beamPullRequestURL, PushedHead: "abc"}
		err := pawlengine.UpdateLanding(path, lockPath, testBeam, func(rec *pawlengine.LandingRecord) error {
			rec.PullRequest = &held
			return nil
		})
		if err != nil {
			t.Fatalf("UpdateLanding() error = %v; want nil", err)
		}
		read, drop := beamLandingRecordSeams(beam, testBeam)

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
		if got, want := gitkit.Git(t, records, "log", "-1", "--format=%s"), "loom: drop the landed pull request from the landing record of "+testBeam; got != want {
			t.Errorf("records commit subject = %q; want %q", got, want)
		}
		if got := gitkit.Git(t, records, "status", "--porcelain"); got != "" {
			t.Errorf("records status = %q; want the rewritten landing record committed", got)
		}
	})
}
