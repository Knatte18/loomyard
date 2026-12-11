// readsfamily_landing_test.go holds the landing deps' seam steps of the reads family and the beam hub test they run in.
// ConfigChanges reads a pair's committed config files through real branches.
// Notify posts creel mail to the prime's orch.
// The PullRequest seams read the run's beam.pull_request through the per-task lookup and the task branch's commits.

package loomcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// seamDeps builds the landing deps of the run named branch at location, landing on parentBranch, with no agent wired.
func seamDeps(location *lymcwd.Location, recipe, branch, parentBranch string) landingshed.Deps {
	return landingDeps(location, recipe, websterengine.Geometry{}, branch, parentBranch,
		true, modelspec.Registry{}, &shuttleengine.Runner{}, landingshed.Config{}, "", nil, nil, nil, planVerifySource(location), parentLockDeps(location, shedrun.SelfRunID, "", ""))
}

// readsLandingSeamsStep asserts the seams the template pair's landing deps read over h.
// ConfigChanges reports a per-worktree module's changed config file, never a hub-wide module's.
// Notify posts nothing without a recorded orch strand, and fails with the notice line once one is recorded.
// CommitParentRecords commits the parent's run records alone, and nothing while it holds none.
// TaskHasCommits reads the task head against its parent.
// RecordLanding writes where the dobby reads, and CommitRecord commits the run's pull-request record on the records side.
// The substeps share the hub and one prime orch state in order.
// The queueing substep relies on the no-strand substep having queued nothing.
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

	paths := orchcli.PrimePaths(h.Location)

	if !t.Run("NotifyWithNoOrchStrandRecordedReturnsNil", func(t *testing.T) {
		if err := deps.Notify("loom: a notice"); err != nil {
			t.Fatalf("Notify() error = %v; want nil", err)
		}
	}) {
		return
	}

	t.Run("NotifyWithAnOrchStrandRecordedReturnsAnErrorHoldingTheNoticeLine", func(t *testing.T) {
		if err := orchengine.SaveState(paths, orchengine.State{Strand: "orch-strand-guid"}); err != nil {
			t.Fatalf("SaveState() error = %v; want nil", err)
		}
		// No creel daemon answers under go test, so the post fails and the error carries the line.
		err := deps.Notify("loom: a notice")
		if err == nil || !strings.Contains(err.Error(), "loom: a notice") {
			t.Fatalf("Notify() error = %v; want an error holding the notice line", err)
		}
	})

	primeRecords := h.PrimeRecords()
	headBefore := gitkit.Git(t, primeRecords, "rev-parse", "HEAD")
	if !t.Run("CommitParentRecordsCommitsNothingWhileTheParentHoldsNoRunRecord", func(t *testing.T) {
		if err := deps.CommitParentRecords(); err != nil {
			t.Fatalf("CommitParentRecords() error = %v; want nil", err)
		}
		if got := gitkit.Git(t, primeRecords, "rev-parse", "HEAD"); got != headBefore {
			t.Errorf("parent HEAD = %s, was %s; want no commit", got, headBefore)
		}
	}) {
		return
	}

	t.Run("CommitParentRecordsCommitsTheParentsRunRecordsAndLeavesADirtyPathElsewhereAlone", func(t *testing.T) {
		record := filepath.Join(primeRecords, shedrun.RunsRootRel(), "sibling", "status.json")
		if err := os.MkdirAll(filepath.Dir(record), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(record, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		elsewhere := filepath.Join(primeRecords, "elsewhere.txt")
		if err := os.WriteFile(elsewhere, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		if err := deps.CommitParentRecords(); err != nil {
			t.Fatalf("CommitParentRecords() error = %v; want nil", err)
		}
		if got := gitkit.Git(t, primeRecords, "status", "--porcelain"); got != "?? elsewhere.txt" {
			t.Errorf("parent status = %q; want only the path outside the run records left dirty", got)
		}
		want := "loom: run records checkpoint for landing " + taskLocation.WorktreeName
		if got := gitkit.Git(t, primeRecords, "log", "-1", "--format=%s"); got != want {
			t.Errorf("parent commit subject = %q; want %q, naming the landing slug", got, want)
		}
	})

	// TaskHasCommits reports false while the task branch is level with its parent.
	// It reports true once the task branch holds a commit the parent lacks.
	// It reports an error when the parent branch does not resolve.
	taskWorktree := h.PairCodeWorktree(slug)
	taskHasCommits := func(parentBranch string) (bool, error) {
		return seamDeps(taskLocation, shedrun.RecipeTapestry, slug, parentBranch).PullRequest.TaskHasCommits()
	}
	if !t.Run("TaskHasCommitsIsFalseLevelWithTheParent", func(t *testing.T) {
		got, err := taskHasCommits("main")
		if err != nil || got {
			t.Errorf("TaskHasCommits() = %v, %v; want false, nil for a task branch level with its parent", got, err)
		}
	}) {
		return
	}

	t.Run("TaskHasCommitsIsTrueOneCommitBeyondTheParent", func(t *testing.T) {
		gitkit.CommitFile(t, taskWorktree, "task.txt", "work\n", "task: add work")
		got, err := taskHasCommits("main")
		if err != nil || !got {
			t.Errorf("TaskHasCommits() = %v, %v; want true, nil after one commit on the task branch", got, err)
		}
	})

	t.Run("TaskHasCommitsIsAnErrorForAParentBranchThatDoesNotResolve", func(t *testing.T) {
		got, err := taskHasCommits("no-such-branch")
		if err == nil || !strings.Contains(err.Error(), "no-such-branch") || got {
			t.Errorf("TaskHasCommits() = %v, %v; want false and an error naming the parent branch", got, err)
		}
	})

	// RecordLanding writes the commit and its empty-diff flag into the prime's scratch of the run named for the pair.
	// shedrun.ReadLandedCommit reads them there.
	t.Run("RecordLandingWritesWhereTheDobbyReads", func(t *testing.T) {
		if err := deps.RecordLanding("abc123", true); err != nil {
			t.Fatalf("RecordLanding() error = %v; want nil", err)
		}

		got, err := shedrun.ReadLandedCommit(h.Location, slug)
		if want := (shedrun.LandedCommit{Commit: "abc123", EmptyDiff: true}); err != nil || got != want {
			t.Errorf("ReadLandedCommit(prime, task) = %+v, %v; want %+v, nil", got, err, want)
		}
	})

	// A record written through the deps' paths is committed, and so is its removal; a clean call commits nothing.
	// Each commit is pushed synchronously, so origin's records branch holds it once the committer returns.
	// Inside a tent the commit stays local, and the next push outside it carries it.
	t.Run("CommitRecordCommitsTheRunsRecordAndPushesEachCommit", func(t *testing.T) {
		recordsBranch := gitkit.Git(t, taskRecords, "rev-parse", "--abbrev-ref", "HEAD")
		originTip := func() string {
			t.Helper()
			return gitkit.RevParse(t, h.RecordsBare, "refs/heads/"+recordsBranch)
		}
		requireOriginAtHead := func(when string) {
			t.Helper()
			origin, head := originTip(), gitkit.RevParse(t, taskRecords, "HEAD")
			if origin != head {
				t.Errorf("origin's records branch %s = %s; want the committed head %s", when, origin, head)
			}
		}
		check := prePushCheck{slug: slug, skip: func() (bool, error) { return true, nil }}
		prDeps := pullRequestDepsGuardedBy(check, taskLocation, "main", true, &shuttleengine.Runner{})
		rel := filepath.ToSlash(shedrun.PullRequestRecordRel(taskLocation, shedrun.SelfRunID))
		headFiles := func() string {
			t.Helper()
			return gitkit.Git(t, taskRecords, "show", "--name-status", "--format=", "HEAD")
		}

		if err := os.MkdirAll(filepath.Dir(prDeps.RecordPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := pullrequest.WriteRecord(prDeps.RecordPath, prDeps.RecordLockPath, pullrequest.Record{Number: 7, URL: "https://example.test/pull/7"}); err != nil {
			t.Fatalf("WriteRecord() error = %v; want nil", err)
		}
		if err := prDeps.CommitRecord(); err != nil {
			t.Fatalf("CommitRecord() after a write error = %v; want nil", err)
		}
		if got := headFiles(); got != "A\t"+rel {
			t.Errorf("records HEAD after a write = %q; want the record added", got)
		}
		requireOriginAtHead("after a write")

		if err := pullrequest.RemoveRecord(prDeps.RecordPath, prDeps.RecordLockPath); err != nil {
			t.Fatalf("RemoveRecord() error = %v; want nil", err)
		}
		if err := prDeps.CommitRecord(); err != nil {
			t.Fatalf("CommitRecord() after a removal error = %v; want nil", err)
		}
		if got := headFiles(); got != "D\t"+rel {
			t.Errorf("records HEAD after a removal = %q; want the record deleted", got)
		}
		requireOriginAtHead("after a removal")

		originBefore := originTip()
		if err := pullrequest.WriteRecord(prDeps.RecordPath, prDeps.RecordLockPath, pullrequest.Record{Number: 8, URL: "https://example.test/pull/8"}); err != nil {
			t.Fatalf("WriteRecord() error = %v; want nil", err)
		}
		if err := pullRequestRecordCommitter(check, taskLocation, func() bool { return true })(); err != nil {
			t.Fatalf("CommitRecord() inside a tent error = %v; want nil", err)
		}
		if got := headFiles(); got != "A\t"+rel {
			t.Errorf("records HEAD inside a tent = %q; want the record added", got)
		}
		if got := originTip(); got != originBefore {
			t.Errorf("origin's records branch inside a tent = %s; want it left at %s", got, originBefore)
		}
		if err := pullrequest.RemoveRecord(prDeps.RecordPath, prDeps.RecordLockPath); err != nil {
			t.Fatalf("RemoveRecord() error = %v; want nil", err)
		}
		if err := prDeps.CommitRecord(); err != nil {
			t.Fatalf("CommitRecord() outside the tent again error = %v; want nil", err)
		}
		requireOriginAtHead("once outside the tent again")

		headBefore := gitkit.RevParse(t, taskRecords, "HEAD")
		if err := prDeps.CommitRecord(); err != nil {
			t.Fatalf("CommitRecord() with nothing to commit error = %v; want nil", err)
		}
		if got := gitkit.RevParse(t, taskRecords, "HEAD"); got != headBefore {
			t.Errorf("records HEAD = %s with nothing to commit; want %s", got, headBefore)
		}
	})
}

// readsBeamLandingRegistration is the template of a hub holding a beam b with a member m forked from it.
// It also holds a task pair, a beam named beam with a member forked from it, and a second beam named plainbeam.
// The board's beam.yaml exists before the last four pairs are added.
var readsBeamLandingRegistration = &hubforge.Registration{
	Key:  "loomcli-reads-beam-landing-hub",
	Base: hubforge.Shape{Anchor: "."},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		add := func(slug string, opts fabricengine.AddOptions) {
			hubforge.AddPairWith(tb, h, slug, opts)
		}
		add("b", fabricengine.AddOptions{Beam: true})
		add("m", fabricengine.AddOptions{Parent: "b"})

		boardLayer := configengine.ConfigFile(h.BoardDir(), "beam")
		if err := os.MkdirAll(filepath.Dir(boardLayer), 0o755); err != nil {
			tb.Fatalf("create the board's beam config directory: %v", err)
		}
		if err := os.WriteFile(boardLayer, []byte(dobbyengine.ConfigTemplate()), 0o644); err != nil {
			tb.Fatalf("write the board's beam.yaml: %v", err)
		}
		add("task", fabricengine.AddOptions{})
		add("beam", fabricengine.AddOptions{Beam: true})
		add("member", fabricengine.AddOptions{Parent: "beam"})
		add("plainbeam", fabricengine.AddOptions{Beam: true})
	},
}

// TestReadsFamily_LandingSeamsOverABeamHub asserts the seams of beams and their members.
// It runs over a copy of the beam landing hub.
// The committer commits a run-records file left in the recorded parent beam's records and leaves the prime's untouched.
// CommitsMissing of a pawl run lists the beam commits past a merged head.
// It leaves out a merge that only brought the parent in.
// So Finalize reads a merged pull request as lacking what `lym beam ready` reads it as lacking.
// Mode reads beam.pull_request per task.
// The run's own worktree's value applies first, else the nearest parent's up to the prime.
// The steps share the hub in order, so they are not parallel.
func TestReadsFamily_LandingSeamsOverABeamHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyRegistered(t, readsBeamLandingRegistration)
	locate := func(t *testing.T, codeWorktree string) *lymcwd.Location {
		t.Helper()
		location, err := lymcwd.ResolveWorktree(codeWorktree)
		if err != nil {
			t.Fatalf("lymcwd.ResolveWorktree(%s) error = %v; want nil", codeWorktree, err)
		}
		return location
	}

	// Member m is forked from beam b, whose orch is stopped.
	t.Run("ParentRecordsCommitterCommitsTheRecordedParentsRunRecords", func(t *testing.T) {
		member := locate(t, h.PairCodeWorktree("m"))
		beamRecords, primeRecords := h.PairRecordsSibling("b"), h.PrimeRecords()
		record := filepath.Join(beamRecords, shedrun.RunsRootRel(), "sibling", "status.json")
		if err := os.MkdirAll(filepath.Dir(record), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(record, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		primeHead := gitkit.Git(t, primeRecords, "rev-parse", "HEAD")

		if err := parentRecordsCommitter(member, "m")(); err != nil {
			t.Fatalf("parentRecordsCommitter(m)() error = %v; want nil", err)
		}

		if got := gitkit.Git(t, beamRecords, "status", "--porcelain"); got != "" {
			t.Errorf("beam records status = %q; want the run record committed", got)
		}
		want := "loom: run records checkpoint for landing m"
		if got := gitkit.Git(t, beamRecords, "log", "-1", "--format=%s"); got != want {
			t.Errorf("beam records commit subject = %q; want %q", got, want)
		}
		if got := gitkit.Git(t, primeRecords, "rev-parse", "HEAD"); got != primeHead {
			t.Errorf("prime records HEAD = %s, was %s; want no commit", got, primeHead)
		}
	})

	t.Run("CommitsMissingLeavesOutAMergeOfTheParent", func(t *testing.T) {
		worktree := h.PairCodeWorktree("b")
		deps := seamDeps(locate(t, worktree), shedrun.RecipePawl, "b", "main")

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

	t.Run("ModeReadsThePerTaskLookupOfBeamPullRequest", func(t *testing.T) {
		// setMode writes the beam.yaml under dir, which is a worktree's anchor or the Bolt checkout.
		setMode := func(dir, mode string) {
			t.Helper()
			layer := configengine.ConfigFile(dir, "beam")
			if err := os.MkdirAll(filepath.Dir(layer), 0o755); err != nil {
				t.Fatalf("create %s: %v", filepath.Dir(layer), err)
			}
			if err := os.WriteFile(layer, []byte("pull_request: \""+mode+"\"\n"), 0o644); err != nil {
				t.Fatalf("write %s: %v", layer, err)
			}
		}

		task, beam, member, plainBeam := locate(t, h.PairCodeWorktree("task")), locate(t, h.PairCodeWorktree("beam")), locate(t, h.PairCodeWorktree("member")), locate(t, h.PairCodeWorktree("plainbeam"))
		// The prime's own beam.yaml is the Bolt checkout's file.
		setMode(h.BoardDir(), "off")
		setMode(task.AnchorPath(), "trail")
		setMode(beam.AnchorPath(), "review")

		for _, tt := range []struct {
			name     string
			location *lymcwd.Location
			wantMode string
		}{
			{"TaskReadsItsOwnValueNotThePrimes", task, "trail"},
			{"MemberWithNoValueReadsItsParentBeams", member, "review"},
			{"BeamWithNoValueReadsThePrimes", plainBeam, "off"},
			{"BeamReadsItsOwnValue", beam, "review"},
		} {
			mode, err := seamDeps(tt.location, shedrun.RecipeTapestry, tt.location.WorktreeName, "main").PullRequest.Mode()
			if err != nil || mode != tt.wantMode {
				t.Errorf("%s: Mode() = %q, %v; want %q, nil", tt.name, mode, err, tt.wantMode)
			}
		}
	})
}
