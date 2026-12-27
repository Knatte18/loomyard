// recordsfamily_beam_test.go drives the production closures of a pawl run over real beam pairs and real git:
// its beam mark and its landing record seams.

package loomcli

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pawlengine"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

const (
	beamPullRequestURL = "https://github.com/o/r/pull/7"

	// recordsMarkedPair is a plain pair, whose beam mark is the step's own work.
	recordsMarkedPair = "marked-pair"
	// recordsGoalPair is the plain pair of a project whose goal is approved.
	recordsGoalPair = "goal-pair"
)

func TestRecordsFamily_BeamPairClosuresWriteTheirRecords(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := copyHubTemplate(t, beamHubRegistration)
	// The beam testBeam sees a hub with no beam config of its own.
	// The other two pairs are added after the hub's beam config is seeded, so they fork holding that config.
	// Each step works on a pair of its own, so the steps share the hub and not a pair's state.
	hubforge.SeedConfig(t, h, map[string]string{beamsetting.Module: "account: A\ntask_account: B\nautonomy: \"off\"\npull_request: trail\nmax_runs: 3\n"})
	hubforge.AddPair(t, h, recordsMarkedPair)
	hubforge.AddPair(t, h, recordsGoalPair)
	resolve := func(t *testing.T, slug string) *lymcwd.Location {
		t.Helper()
		location, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
		if err != nil {
			t.Fatalf("lymcwd.ResolveWorktree(%s) error = %v; want nil", slug, err)
		}
		return location
	}

	// The first mark of a new beam keeps neither the account keys nor the autonomy level its parent's beam.yaml set.
	// It follows the account and the level set above it.
	// Its pull_request is off whatever its parent set, its other keys stay, and the file is committed.
	// A pull_request set on the marked beam survives a second call, as a resumed run makes.
	t.Run("MarkBeamGivesANewBeamItsStartSettingsOnce", func(t *testing.T) {
		beam := resolve(t, recordsMarkedPair)
		anchor := beam.AnchorPath()
		deps, err := pawlDeps(beam, recordsMarkedPair)
		if err != nil {
			t.Fatalf("pawlDeps(%s) error = %v; want nil", recordsMarkedPair, err)
		}
		// An away an earlier beam of the same slug left.
		away, orch, err := hubgeom.OrchAway(h.Location.HubPath, recordsMarkedPair)
		if err != nil {
			t.Fatalf("OrchAway(%s) = %v; want nil", recordsMarkedPair, err)
		}
		if _, _, err := away.Set(orch, slackengine.AwayOn, time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)); err != nil {
			t.Fatalf("set away on %s: %v", orch, err)
		}

		if err := deps.MarkBeam(); err != nil {
			t.Fatalf("MarkBeam() error = %v; want nil", err)
		}

		if got, err := away.Read(orch); err != nil || !got.Inherited || got.On {
			t.Errorf("away of %s = %+v, %v after the first mark; want it inherited from a present operator", orch, got, err)
		}

		for _, key := range []string{beamsetting.AccountKey, beamsetting.TaskAccountKey, beamsetting.AutonomyKey} {
			if file, err := dobbyengine.OwnSettingFile(configengine.Dirs{Anchor: anchor}, key); err != nil || file != "" {
				t.Errorf("OwnSettingFile(%s, %s) = %q, %v after the first mark; want no file of the beam's setting it", recordsMarkedPair, key, file, err)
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

	// The approval of the goal at full auto turns auto and away on for the beam alone.
	// Its parent's beam.yaml sets auto off, and the operator is present at the prime.
	t.Run("MarkBeamSetsTheApprovedLevelOnTheBeam", func(t *testing.T) {
		boardkit.InstallReplay(t)
		cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
		if err != nil {
			t.Fatalf("load board config: %v", err)
		}
		cfg.Path = h.BoardDir()
		board := boardengine.New(cfg)
		if _, err := board.UpsertTask(map[string]any{
			"slug": recordsGoalPair, "kind": "project", "title": "Goal", "labels": []string{"bug"},
			"body":   "## Goal\n\nShip it.\n\n## Checks\n\n- M1 must\n  - run: make\n  - expect: exit code 0\n",
			"budget": map[string]any{"hours": 1000000, "runs": 1, "evaluations": 1},
		}); err != nil {
			t.Fatalf("seed the project %s: %v", recordsGoalPair, err)
		}
		if _, _, err := board.ApproveGoal(recordsGoalPair, stopclass.BeamFullAuto); err != nil {
			t.Fatalf("approve the goal of %s: %v", recordsGoalPair, err)
		}
		machine, err := machinename.Name()
		if err != nil {
			t.Fatalf("machinename.Name() = %v; want nil", err)
		}
		request := boardengine.OwnerRequest{Machine: machine, Slugs: []string{recordsGoalPair}, Beam: true, SelfDriven: true}
		if _, err := boardengine.SetOwners(h.BoardDir(), request); err != nil {
			t.Fatalf("SetOwners(%+v): %v", request, err)
		}
		beam := resolve(t, recordsGoalPair)
		deps, err := pawlDeps(beam, recordsGoalPair)
		if err != nil {
			t.Fatalf("pawlDeps(%s) error = %v; want nil", recordsGoalPair, err)
		}

		if err := deps.MarkBeam(); err != nil {
			t.Fatalf("MarkBeam() error = %v; want nil", err)
		}

		for key, want := range map[string]string{beamsetting.AutonomyKey: "on", beamsetting.PullRequestKey: "off"} {
			value, _, set, err := configengine.TopLevelValue(configengine.Dirs{Anchor: beam.AnchorPath()}, dobbyengine.ConfigSpec(), key)
			if err != nil || !set || value != want {
				t.Errorf("TopLevelValue(%s, %s) = %v, set %v, %v after the mark; want %s", recordsGoalPair, key, value, set, err, want)
			}
		}
		for slug, want := range map[string]bool{recordsGoalPair: true, "": false} {
			record, orch, err := hubgeom.OrchAway(h.Location.HubPath, slug)
			if err != nil {
				t.Fatalf("OrchAway(%q) = %v; want nil", slug, err)
			}
			if away, err := record.Read(orch); err != nil || away.On != want || away.Inherited {
				t.Errorf("away of %s = %+v, %v after the mark; want its own, on %v", orch, away, err, want)
			}
		}
		geometry, err := hubgeom.DobbyGeometry(h.Location, recordsGoalPair)
		if err != nil {
			t.Fatalf("DobbyGeometry(%s) = %v; want nil", recordsGoalPair, err)
		}
		if record, _, err := dobbyengine.ReadState(geometry.StatePath); err != nil || record.GoalWork != "going" {
			t.Errorf("state record goal work = %q, %v after the mark; want going", record.GoalWork, err)
		}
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
