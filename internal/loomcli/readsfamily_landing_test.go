// readsfamily_landing_test.go holds the landing deps' seam steps of the reads family.
// The pair step reads a pair's committed config files through real branches.
// It also reads its task branch against its parent, the orch strand state and the landed commit record.
// The beam steps read a beam's member, a beam's merged head and the pull-request mode of a member of a beam.

package loomcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// seamDeps builds the landing deps of the run named branch at location, landing on parentBranch, with no agent wired.
func seamDeps(location *lymcwd.Location, recipe, branch, parentBranch string) landingshed.Deps {
	return landingDeps(location, recipe, weaverengine.Geometry{}, branch, parentBranch,
		true, modelspec.Registry{}, &shuttleengine.Runner{}, landingshed.Config{}, "", nil, nil, nil, planVerifySource(location), parentLockDeps(location, shedrun.SelfRunID, "", ""))
}

// readsLandingSeamsStep asserts the seams the template pair's landing deps read over h.
// The config changes report a per-worktree module's changed config file, never a hub-wide module's.
// A notice posts nothing without a recorded orch strand, and fails with the notice line once one is recorded.
// A wake counts as recent only within the shipped notice threshold.
// The task-commits check reads the task head against its parent
// once the task branch holds a commit the parent lacks.
// The landed commit is written where the dobby reads,
// and the run's pull-request record is committed on the records side.
// The substeps share the hub and one prime orch state in order.
func readsLandingSeamsStep(t *testing.T, h *hubforge.Hub) {
	const slug = hubforge.TemplatePairSlug
	taskRecords := h.PairRecordsSibling(slug)
	gitkit.CommitFile(t, taskRecords, configengine.ConfigFileRel("loom"), "task_setting: changed\n", "task: change loom config")
	gitkit.CommitFile(t, taskRecords, configengine.ConfigFileRel("board"), "task_setting: changed\n", "task: change board config")

	taskLocation, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree(%s) error = %v; want nil", slug, err)
	}
	deps := seamDeps(taskLocation, shedrun.RecipeTapestry, slug, "main")

	t.Run("ConfigChangesReportsThePerWorktreeFileAndNotTheHubWideOne", func(t *testing.T) {
		changes, err := deps.ConfigChanges()
		if err != nil {
			t.Fatalf("ConfigChanges() error = %v; want nil", err)
		}
		want := filepath.ToSlash(configengine.ConfigFileRel("loom"))
		if len(changes.Files) != 1 || changes.Files[0] != want {
			t.Errorf("ConfigChanges().Files = %q; want exactly [%q]", changes.Files, want)
		}
	})

	t.Run("NotifyPostsOnlyToARecordedOrchStrand", func(t *testing.T) {
		if err := deps.Notify("loom: a notice"); err != nil {
			t.Fatalf("Notify() with no orch strand recorded error = %v; want nil", err)
		}

		if err := orchengine.SaveState(orchcli.PrimePaths(h.Location), orchengine.State{Strand: "orch-strand-guid"}); err != nil {
			t.Fatalf("SaveState() error = %v; want nil", err)
		}
		// No creel daemon answers under go test, so the post fails and the error carries the line.
		err := deps.Notify("loom: a notice")
		if err == nil || !strings.Contains(err.Error(), "loom: a notice") {
			t.Errorf("Notify() with an orch strand recorded error = %v; want an error holding the notice line", err)
		}
	})

	geometry, err := hubgeom.DobbyGeometry(h.Location, h.Location.WorktreeName)
	if err != nil {
		t.Fatalf("hubgeom.DobbyGeometry() error = %v; want nil", err)
	}
	for _, wake := range []struct {
		ago  time.Duration
		want bool
	}{{2 * time.Hour, false}, {time.Minute, true}} {
		err := dobbyengine.UpdateState(geometry.StatePath, func(s *dobbyengine.State) error {
			end := time.Now().Add(-wake.ago)
			s.Sleeps = []pauserecord.Interval{{Start: end.Add(-time.Hour), End: end}}
			return nil
		})
		if err != nil {
			t.Fatalf("dobbyengine.UpdateState() error = %v; want nil", err)
		}
		if got := deps.WokeRecently(); got != wake.want {
			t.Errorf("WokeRecently() %v after a wake = %v; want %v", wake.ago, got, wake.want)
		}
	}

	t.Run("TaskHasCommitsIsTrueOneCommitBeyondTheParent", func(t *testing.T) {
		gitkit.CommitFile(t, h.PairCodeWorktree(slug), "task.txt", "work\n", "task: add work")
		got, err := deps.PullRequest.TaskHasCommits()
		if err != nil || !got {
			t.Errorf("TaskHasCommits() = %v, %v; want true, nil after one commit on the task branch", got, err)
		}
	})

	// RecordLanding writes the commit and its empty-diff flag into the prime's scratch of the run named for the pair.
	t.Run("RecordLandingWritesWhereTheDobbyReads", func(t *testing.T) {
		if err := deps.RecordLanding("abc123", true); err != nil {
			t.Fatalf("RecordLanding() error = %v; want nil", err)
		}

		got, err := shedrun.ReadLandedCommit(h.Location, slug)
		if want := (shedrun.LandedCommit{Commit: "abc123", EmptyDiff: true}); err != nil || got != want {
			t.Errorf("ReadLandedCommit(prime, task) = %+v, %v; want %+v, nil", got, err, want)
		}
	})

	// Each commit is pushed synchronously, so origin's records branch holds it once the committer returns.
	t.Run("CommitRecordCommitsTheRunsRecordAndPushesEachCommit", func(t *testing.T) {
		recordsBranch := gitkit.Git(t, taskRecords, "rev-parse", "--abbrev-ref", "HEAD")
		originTip := func() string {
			t.Helper()
			return gitkit.RevParse(t, h.RecordsBare, "refs/heads/"+recordsBranch)
		}
		// A run at Finalize skips the pre-push check, so the committer pushes with no origin reconcile.
		writeStatusFixture(t, shedrun.StatusFile(taskLocation, shedrun.SelfRunID), shedrun.StatusLock(taskLocation, shedrun.SelfRunID), `{"current_producer":"`+loomshed.NameFinalize+`","state":"running"}`)
		t.Cleanup(func() { _ = os.Remove(shedrun.StatusFile(taskLocation, shedrun.SelfRunID)) })
		prDeps := deps.PullRequest
		rel := filepath.ToSlash(shedrun.PullRequestRecordRel(taskLocation, shedrun.SelfRunID))
		// commit commits the record and asserts the records HEAD then lists change.
		commit := func(when, change string) {
			t.Helper()
			if err := prDeps.CommitRecord(); err != nil {
				t.Fatalf("CommitRecord() %s error = %v; want nil", when, err)
			}
			if got := gitkit.Git(t, taskRecords, "show", "--name-status", "--format=", "HEAD"); got != change {
				t.Errorf("records HEAD %s = %q; want %q", when, got, change)
			}
		}
		requireOriginAtHead := func(when string) {
			t.Helper()
			if origin, head := originTip(), gitkit.RevParse(t, taskRecords, "HEAD"); origin != head {
				t.Errorf("origin's records branch %s = %s; want the committed head %s", when, origin, head)
			}
		}
		write := func(number int) {
			t.Helper()
			if err := os.MkdirAll(filepath.Dir(prDeps.RecordPath), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := pullrequest.WriteRecord(prDeps.RecordPath, prDeps.RecordLockPath, pullrequest.Record{Number: number, URL: "https://example.test/pull"}); err != nil {
				t.Fatalf("WriteRecord() error = %v; want nil", err)
			}
		}

		write(7)
		commit("after a write", "A\t"+rel)
		requireOriginAtHead("after a write")

		if err := pullrequest.RemoveRecord(prDeps.RecordPath, prDeps.RecordLockPath); err != nil {
			t.Fatalf("RemoveRecord() error = %v; want nil", err)
		}
		commit("after a removal", "D\t"+rel)
		requireOriginAtHead("after a removal")

		headBefore := gitkit.RevParse(t, taskRecords, "HEAD")
		commit("with nothing to commit", "D\t"+rel)
		if got := gitkit.RevParse(t, taskRecords, "HEAD"); got != headBefore {
			t.Errorf("records HEAD = %s with nothing to commit; want %s", got, headBefore)
		}
	})
}

// readsLandingBeamSteps asserts the landing seams of the beam hub's beams and their members.
// The seams read its beam testBeam with the member beamMember forked from it.
// A run-records file left in the recorded parent beam's records is committed, and the prime's stay untouched.
// The missing commits of a pawl run are the beam commits past a merged head.
// They leave out a merge that only brought the parent in.
// So a merged pull request lacks here what `lym beam ready` reads it as lacking.
// The pull-request mode reads beam.pull_request per task: a member with no value of its own reads its parent beam's.
// The steps share the hub in order.
func readsLandingBeamSteps(t *testing.T, h *hubforge.Hub, location func(name string) *lymcwd.Location) {
	// The member is forked from the beam, whose orch is stopped.
	t.Run("ParentRecordsCommitterCommitsTheRecordedParentsRunRecords", func(t *testing.T) {
		member := location(beamMember)
		beamRecords, primeRecords := h.PairRecordsSibling(testBeam), h.PrimeRecords()
		record := filepath.Join(beamRecords, shedrun.RunsRootRel(), "sibling", "status.json")
		if err := os.MkdirAll(filepath.Dir(record), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(record, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		primeHead := gitkit.Git(t, primeRecords, "rev-parse", "HEAD")

		if err := seamDeps(member, shedrun.RecipeTapestry, beamMember, testBeam).CommitParentRecords(); err != nil {
			t.Fatalf("CommitParentRecords() of %s error = %v; want nil", beamMember, err)
		}

		if got := gitkit.Git(t, beamRecords, "status", "--porcelain"); got != "" {
			t.Errorf("beam records status = %q; want the run record committed", got)
		}
		want := "loom: run records checkpoint for landing " + beamMember
		if got := gitkit.Git(t, beamRecords, "log", "-1", "--format=%s"); got != want {
			t.Errorf("beam records commit subject = %q; want %q", got, want)
		}
		if got := gitkit.Git(t, primeRecords, "rev-parse", "HEAD"); got != primeHead {
			t.Errorf("prime records HEAD = %s, was %s; want no commit", got, primeHead)
		}
	})

	t.Run("CommitsMissingLeavesOutAMergeOfTheParent", func(t *testing.T) {
		worktree := h.PairCodeWorktree(testBeam)
		deps := seamDeps(location(testBeam), shedrun.RecipePawl, testBeam, "main")

		gitkit.CommitFile(t, worktree, "widgets.txt", "widgets\n", "Add widgets")
		mergedHead := gitkit.Git(t, worktree, "rev-parse", "HEAD")
		parentTip := gitkit.CommitFile(t, h.PrimeWorktree(), "parent.txt", "parent\n", "parent: progress")
		gitkit.Git(t, worktree, "merge", "--no-ff", "-m", "Merge the parent", parentTip)

		missing, err := deps.PullRequest.CommitsMissing(mergedHead, gitkit.Git(t, worktree, "rev-parse", "HEAD"))
		if err != nil || len(missing) != 0 {
			t.Errorf("CommitsMissing() = %q, %v for a beam past the merged head only by a merge of the parent; want none", missing, err)
		}

		gitkit.CommitFile(t, worktree, "gadgets.txt", "gadgets\n", "Add gadgets")
		missing, err = deps.PullRequest.CommitsMissing(mergedHead, gitkit.Git(t, worktree, "rev-parse", "HEAD"))
		if err != nil || len(missing) != 1 || !strings.HasSuffix(missing[0], " Add gadgets") {
			t.Errorf("CommitsMissing() = %q, %v after a beam commit; want the one commit named by its subject", missing, err)
		}
	})

	t.Run("ModeReadsTheParentBeamsValueForAMemberWithNone", func(t *testing.T) {
		beam, member := location(testBeam), location(beamMember)
		layer := configengine.ConfigFile(beam.AnchorPath(), "beam")
		if err := os.MkdirAll(filepath.Dir(layer), 0o755); err != nil {
			t.Fatalf("create %s: %v", filepath.Dir(layer), err)
		}
		if err := os.WriteFile(layer, []byte("pull_request: \"review\"\n"), 0o644); err != nil {
			t.Fatalf("write %s: %v", layer, err)
		}

		mode, err := seamDeps(member, shedrun.RecipeTapestry, member.WorktreeName, "main").PullRequest.Mode()
		if err != nil || mode != "review" {
			t.Errorf("Mode() = %q, %v; want %q, nil", mode, err, "review")
		}
	})
}
