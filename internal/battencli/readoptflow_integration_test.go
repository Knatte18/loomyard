// readoptflow_integration_test.go drives a batten resume's re-adoption of a gone task worktree.
// One flow walks a single pushed pair through every re-adoption over a real hub.

package battencli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// failedStopRecorder counts the notices and failed-stop commits a receiver's seams were asked for.
type failedStopRecorder struct {
	notices int
	commits int
}

// armFailedStop points c at the batten status of slug under h and writes status there.
// It swaps the notice and failed-stop commit seams for recorders and returns the recorder.
func armFailedStop(t *testing.T, c *battenCLI, h *hubforge.Hub, slug string, status shedengine.Status) *failedStopRecorder {
	t.Helper()

	c.shedPaths = shedbuild.ShedPaths{
		StatusPath:     StatusFile(h.Location, slug),
		LockPath:       RunLock(h.Location, slug),
		StatusLockPath: StatusLock(h.Location, slug),
	}
	for _, path := range []string{c.shedPaths.StatusPath, c.shedPaths.StatusLockPath} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := state.WriteJSON(c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, status); err != nil {
		t.Fatalf("write the batten status: %v", err)
	}
	recorder := &failedStopRecorder{}
	c.readopt.Notice = func(string, string) error { recorder.notices++; return nil }
	c.readopt.CommitFailed = func(string, string) error { recorder.commits++; return nil }
	return recorder
}

// requireStatusState asserts the batten status of c reads want.
func requireStatusState(t *testing.T, c *battenCLI, want shedengine.State) {
	t.Helper()

	status, found, err := state.ReadJSON[shedengine.Status](c.shedPaths.StatusPath, c.shedPaths.StatusLockPath)
	if err != nil || !found || status.State != want {
		t.Errorf("batten status = %+v, found %v, %v; want state %s", status, found, err, want)
	}
}

// readoptReceiver builds a receiver over h whose re-adoption seams are the hub's.
// It returns the receiver with the report its resume reconcile judged last.
func readoptReceiver(h *hubforge.Hub, slug string) (*battenCLI, *fabriclayout.OriginReport) {
	c := &battenCLI{location: h.Location, slug: slug}
	c.readopt = hubReadoptSeams(h.Location, fabricengine.ReconcileOptions{}, context.Background)
	var second fabriclayout.OriginReport
	c.reconcile = func(slug string) (fabriclayout.OriginReport, error) {
		report, err := reconcileRun(h.Location, slug, false, fabricengine.ReconcileOptions{})
		second = report
		return report, err
	}
	return c, &second
}

// removePairDirectories deletes both worktree directories of slug's pair, leaving the registrations and branches behind.
func removePairDirectories(t *testing.T, h *hubforge.Hub, slug string) {
	t.Helper()
	for _, dir := range []string{h.PairCodeWorktree(slug), h.PairRecordsSibling(slug)} {
		if err := os.RemoveAll(dir); err != nil {
			t.Fatalf("delete %s: %v", dir, err)
		}
	}
}

// plantIgnoredOutput makes path a directory of build output alone, as a removal that kept git-ignored files leaves it.
func plantIgnoredOutput(path string) error {
	output := filepath.Join(path, "bin", "app.dll")
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		return err
	}
	return os.WriteFile(output, []byte("build output"), 0o644)
}

// TestBattenReadoptFlowWalksOnePairThroughEveryReadoption walks one pushed pair through each re-adoption.
// taskWorktreePresent reads stray paths as absent and the live pair as present.
// A resume reconcile retries a transport failure and resumes once origin answers.
// A pair that lost both worktree directories is re-made whether origin holds all its branches or lacks one,
// and the resume reconcile reads none of its branches stopped.
// A landed pair is restored from its archive tag and re-adopted.
// A branch prefix set over a live bare-slug pair keeps its branch.
// A pair removed before Land fails the run naming the cancel.
// A resume at Worktree-Teardown over a stray directory judges the owner on the local board and does not fail on the path.
func TestBattenReadoptFlowWalksOnePairThroughEveryReadoption(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = taskHubSlug
	runShed := shedengine.Status{CurrentProducer: battenrecipe.NameRunShed, State: shedengine.StateRunning}
	h := copyRegistered(t, &taskHub)

	t.Run("TaskWorktreePresentReadsStrayPathsAsAbsent", func(t *testing.T) {
		for name, setup := range map[string]func(path string) error{
			"plain-file":      func(path string) error { return os.WriteFile(path, []byte("stray"), 0o644) },
			"empty-directory": func(path string) error { return os.MkdirAll(path, 0o755) },
			"ignored-output":  plantIgnoredOutput,
		} {
			path := fabricengine.WorktreePath(h.Location, name)
			if err := setup(path); err != nil {
				t.Fatalf("plant %s: %v", name, err)
			}
			present, err := taskWorktreePresent(h.Location, name)
			if err != nil || present {
				t.Errorf("taskWorktreePresent(%q) = %v, %v; want false, nil", name, present, err)
			}
			// The stray paths are removed so that the hub-wide steps after this one do not meet them.
			if err := os.RemoveAll(path); err != nil {
				t.Fatalf("remove the stray path %s: %v", name, err)
			}
		}
		present, err := taskWorktreePresent(h.Location, slug)
		if err != nil || !present {
			t.Errorf("taskWorktreePresent(%q) = %v, %v; want true, nil", slug, present, err)
		}
	})

	t.Run("AResumeReconcileRetriesATransportFailureAndResumesOnceOriginAnswers", func(t *testing.T) {
		repos := []string{h.PrimeWorktree(), h.PrimeRecords()}
		originURLs := make([]string, len(repos))
		for i, repo := range repos {
			url := gitkit.Git(t, repo, "remote", "get-url", "origin")
			originURLs[i] = url
			// A reconcile that fails without sleeping must not leave the later rows on the dead port.
			t.Cleanup(func() { gitkit.Git(t, repo, "remote", "set-url", "origin", url) })
			gitkit.AllowHTTPTransport(t, repo)
			gitkit.Git(t, repo, "remote", "set-url", "origin", "http://127.0.0.1:1/x")
		}
		var sleeps int
		opts := fabricengine.ReconcileOptions{
			RetryBound:    time.Minute,
			RetryInterval: time.Second,
			Sleep: func(time.Duration) {
				sleeps++
				for i, repo := range repos {
					gitkit.Git(t, repo, "remote", "set-url", "origin", originURLs[i])
				}
			},
		}
		c := &battenCLI{location: h.Location, slug: slug}
		var report fabriclayout.OriginReport
		c.reconcile = func(slug string) (fabriclayout.OriginReport, error) {
			var err error
			report, err = reconcileRun(h.Location, slug, false, opts)
			return report, err
		}

		if err := c.reconcileResume(); err != nil {
			t.Fatalf("reconcileResume() = %v; want nil, the run resumed", err)
		}

		if report.Unreachable {
			t.Error("the reconcile reported origin unreachable; want it retried until origin answered")
		}
		if sleeps != 1 {
			t.Errorf("retry sleeps = %d; want 1, the one wait before origin answered", sleeps)
		}
	})

	// Each row removes the directories of the pair the row before it re-made.
	rows := []struct {
		name string
		// lackRecords and lackTask delete that side's branch from origin before the pair's directories go.
		lackRecords, lackTask bool
	}{
		{name: "BranchesLiveOnOrigin"},
		{name: "RecordsBranchOriginLacks", lackRecords: true},
		{name: "TaskBranchOriginLacks", lackTask: true},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			taskBranch := pairBranch(t, h, slug)
			recordsBranch := fabriclayout.RecordsBranchName(taskBranch)
			recordsRoot, err := fabricengine.RecordsRepoRoot(h.Location)
			if err != nil {
				t.Fatalf("RecordsRepoRoot: %v", err)
			}
			if row.lackRecords {
				gitkit.Git(t, h.RecordsBare, "branch", "-D", recordsBranch)
			}
			if row.lackTask {
				gitkit.Git(t, h.CodeBare, "branch", "-D", taskBranch)
			}
			removePairDirectories(t, h, slug)
			c, second := readoptReceiver(h, slug)

			if err := c.ownerPreflight(true, runShed); err != nil {
				t.Fatalf("ownerPreflight() = %v; want nil", err)
			}

			present, err := taskWorktreePresent(h.Location, slug)
			if err != nil || !present {
				t.Errorf("taskWorktreePresent() = %v, %v after the re-adoption; want true, nil", present, err)
			}
			for _, entry := range second.Entries {
				if entry.Slug == slug && entry.State == fabriclayout.EntryStopped {
					t.Errorf("resume reconcile entry = %+v; want the re-made pair not stopped", entry)
				}
			}
			for _, branch := range second.Branches {
				if branch.Slug == slug && branch.State == fabriclayout.BranchGone {
					t.Errorf("resume reconcile branch = %+v; want no branch of the re-made pair gone", branch)
				}
			}
			if !gitkit.BranchExists(t, h.RecordsBare, recordsBranch) || !gitkit.BranchExists(t, h.CodeBare, taskBranch) {
				t.Errorf("origin holds the records branch %v and the task branch %v after the pair's push; want both", gitkit.BranchExists(t, h.RecordsBare, recordsBranch), gitkit.BranchExists(t, h.CodeBare, taskBranch))
			}
			if row.lackRecords {
				if _, err := gitexec.Run([]string{"config", "--get", "branch." + recordsBranch + ".remote"}, recordsRoot); err != nil {
					t.Errorf("the records branch has no upstream after the push: %v; want the push to set it again", err)
				}
			}
		})
	}

	// The removal ends this step with the pair re-adopted from its archive tag, so the steps after it start from a live pair.
	t.Run("ALandedPairIsRestoredFromItsArchiveTagAndReadopted", func(t *testing.T) {
		boardkit.InstallReplay(t)

		taskBranch := pairBranch(t, h, slug)
		recordsBranch := fabriclayout.RecordsBranchName(taskBranch)
		recordsRoot, err := fabricengine.RecordsRepoRoot(h.Location)
		if err != nil {
			t.Fatalf("RecordsRepoRoot: %v", err)
		}
		prime := h.PrimeWorktree()

		task, err := taskWorktreeLocation(h.Location, slug)
		if err != nil {
			t.Fatalf("taskWorktreeLocation: %v", err)
		}
		childStatus, childLock := shedrun.StatusFile(task, shedrun.SelfRunID), shedrun.StatusLock(task, shedrun.SelfRunID)
		for _, path := range []string{childStatus, childLock} {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := state.WriteJSON(childStatus, childLock, shedengine.Status{State: shedengine.StateDone}); err != nil {
			t.Fatalf("write the child status: %v", err)
		}
		if _, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), task, []string{shedrun.StatusRel(task, shedrun.SelfRunID)}, "test: child run done", fabricengine.EnvSyncOptions()); err != nil {
			t.Fatalf("commit the child status: %v", err)
		}
		gitkit.CommitFile(t, h.PairCodeWorktree(slug), "work.txt", "work\n", "task work")
		gitkit.Git(t, h.PairCodeWorktree(slug), "push", "--quiet", "origin", taskBranch)
		parentBranch := gitkit.CurrentBranch(t, prime)
		gitkit.Git(t, prime, "merge", "--squash", taskBranch)
		gitkit.Git(t, prime, "commit", "-m", "land "+slug)
		gitkit.Git(t, prime, "push", "--quiet", "origin", "HEAD")
		if _, err := h.Topology.Remove(h.Location, slug, false, true, ""); err != nil {
			t.Fatalf("Remove: %v", err)
		}

		atLand := shedengine.Status{CurrentProducer: battenrecipe.NameLand, State: shedengine.StateRunning}
		c, _ := readoptReceiver(h, slug)
		recorder := armFailedStop(t, c, h, slug, atLand)

		err = c.ownerPreflight(true, atLand)

		if err == nil {
			t.Fatal("ownerPreflight() = nil; want the failed stop of a pair that is not live")
		}
		requireStatusState(t, c, shedengine.StateFailed)
		if recorder.notices != 1 || recorder.commits != 1 {
			t.Errorf("notices = %d and failed-stop commits = %d; want 1 and 1", recorder.notices, recorder.commits)
		}
		tags := strings.Fields(gitkit.Git(t, recordsRoot, "tag", "--list", fabriclayout.ArchiveTagPrefix+slug+"/*"))
		if len(tags) != 1 {
			t.Fatalf("archive tags = %q; want the one tag the removal pushed", tags)
		}
		for _, want := range []string{"branch " + recordsBranch + " " + tags[0], "branch " + taskBranch + " " + parentBranch, "lym batten run " + slug} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("ownerPreflight() = %q; want it to carry %q", err.Error(), want)
			}
		}
		if strings.Contains(err.Error(), "fetch origin tag") {
			gitkit.Git(t, recordsRoot, "fetch", "origin", "tag", tags[0])
		}
		gitkit.Git(t, recordsRoot, "branch", recordsBranch, tags[0])
		gitkit.Git(t, prime, "branch", taskBranch, parentBranch)

		failed := shedengine.Status{CurrentProducer: battenrecipe.NameLand, State: shedengine.StateFailed}
		if err := c.ownerPreflight(true, failed); err != nil {
			t.Fatalf("ownerPreflight() after the restore = %v; want the pair re-adopted", err)
		}

		requireStatusState(t, c, shedengine.StateFailed)
		readopted, err := taskWorktreeLocation(h.Location, slug)
		if err != nil {
			t.Fatalf("the re-adopted task worktree does not resolve: %v", err)
		}
		if _, err := os.Stat(shedrun.StatusFile(readopted, shedrun.SelfRunID)); err != nil {
			t.Errorf("the child's status is missing from the re-adopted pair: %v", err)
		}
	})

	// The fabric config is seeded back to an empty prefix so that the removal after this step names the bare branch.
	t.Run("APrefixSetOverALiveBareSlugPairKeepsItsBranch", func(t *testing.T) {
		hubforge.SeedFabricConfig(t, h, "branch_prefix: hanf/\npathspec: \"\"\n")
		seams := hubReadoptSeams(h.Location, fabricengine.ReconcileOptions{}, context.Background)

		if got, err := seams.TaskBranch(slug); err != nil || got != slug {
			t.Errorf("TaskBranch(%q) = %q, %v; want the bare slug %q", slug, got, err, slug)
		}
		if gone, err := seams.TaskBranchGone(slug); err != nil || gone {
			t.Errorf("TaskBranchGone(%q) = %v, %v; want false for a live bare-slug pair", slug, gone, err)
		}

		hubforge.SeedFabricConfig(t, h, "branch_prefix: \"\"\npathspec: \"\"\n")
	})

	// The removal leaves the pair gone, which the step after it relies on.
	t.Run("ARemovedPairBeforeLandFailsTheRunNamingTheCancel", func(t *testing.T) {
		boardkit.InstallReplay(t)

		if _, err := h.Topology.Remove(h.Location, slug, false, true, ""); err != nil {
			t.Fatalf("Remove: %v", err)
		}
		c, _ := readoptReceiver(h, slug)
		recorder := armFailedStop(t, c, h, slug, runShed)

		err := c.ownerPreflight(true, runShed)

		if err == nil || !strings.Contains(err.Error(), "lym batten cancel "+slug+" --remove") {
			t.Fatalf("ownerPreflight() = %v; want a refusal naming the cancel", err)
		}
		requireStatusState(t, c, shedengine.StateFailed)
		if recorder.notices != 1 || recorder.commits != 1 {
			t.Errorf("notices = %d and failed-stop commits = %d; want 1 and 1", recorder.notices, recorder.commits)
		}
	})

	t.Run("TeardownResumeOverAStrayDirectoryJudgesTheLocalBoard", func(t *testing.T) {
		if err := plantIgnoredOutput(fabricengine.WorktreePath(h.Location, slug)); err != nil {
			t.Fatalf("plant the stray directory: %v", err)
		}
		c, _ := readoptReceiver(h, slug)

		teardown := shedengine.Status{CurrentProducer: battenrecipe.NameWorktreeTeardown, State: shedengine.StateFailed}
		if err := c.ownerPreflight(true, teardown); err != nil {
			t.Errorf("ownerPreflight() at Worktree-Teardown over a stray directory = %v; want nil", err)
		}
	})
}
