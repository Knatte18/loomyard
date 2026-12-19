// teardownflow_integration_test.go drives the wired Worktree-Teardown row over real pairs:
// the halted removals it resumes, the bench pairs it removes first, the push and level seams it wakes a pusher through,
// and the review pair it leaves standing.

package battencli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// refuseRemoteBranchDeletions installs a pre-receive hook on the bare repo at bareDir.
// The hook rejects every branch deletion and accepts every other update.
// A teardown's archive-tag push then lands while its remote branch deletion fails.
// The returned func removes the hook.
func refuseRemoteBranchDeletions(t *testing.T, bareDir string) func() {
	t.Helper()
	hook := filepath.Join(bareDir, "hooks", "pre-receive")
	script := "#!/bin/sh\nwhile read old new ref; do\n  case \"$new\" in\n    *[!0]*) ;;\n    *) echo \"deletion of $ref refused\" >&2; exit 1 ;;\n  esac\ndone\nexit 0\n"
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatalf("create hooks dir: %v", err)
	}
	if err := os.WriteFile(hook, []byte(script), 0o755); err != nil {
		t.Fatalf("write pre-receive hook: %v", err)
	}
	return func() {
		if err := os.Remove(hook); err != nil {
			t.Fatalf("remove pre-receive hook: %v", err)
		}
	}
}

// remoteArchiveTagExists reports whether any archive/<slug>/ tag is present on the bare repo at bareDir.
func remoteArchiveTagExists(bareDir, slug string) bool {
	out, err := exec.Command("git", "-C", bareDir, "for-each-ref", "--format=%(refname)", "refs/tags/archive/"+slug+"/").Output()
	return err == nil && strings.TrimSpace(string(out)) != ""
}

// TestTeardownFlow_ResumesEveryHaltedRemovalOfOnePair walks one pair's removal through each halt and resume.
// An unreachable records origin halts the removal on the failed archive, after the task worktree is already gone.
// The error wraps ErrArchiveFailed and names the resume.
// A records origin that refuses branch deletions halts it after the archive tag landed, naming the retry of the deletion.
// Once the origin accepts deletions, the resumed removal finishes.
// The records branch is then gone locally and on the remote.
func TestTeardownFlow_ResumesEveryHaltedRemovalOfOnePair(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = taskHubSlug
	h := copyRegistered(t, &taskHub)
	recordsBranch := fabriclayout.RecordsBranchName(slug)
	recordsRepoRoot, err := fabricengine.RecordsRepoRoot(h.Location)
	if err != nil {
		t.Fatalf("resolve records repo root: %v", err)
	}
	if !remoteBranchExists(h.RecordsBare, recordsBranch) {
		t.Fatalf("precondition: %q not on the remote after the create", recordsBranch)
	}
	c := wireForHub(t, h, slug, childDone)

	gitkit.MustRun(t, recordsRepoRoot, "git", "remote", "set-url", "origin", filepath.Join(t.TempDir(), "missing.git"))
	err = c.env.Teardown.Remove(context.Background())
	if err == nil {
		t.Fatal("Teardown.Remove() = nil with an unreachable remote; want the failed archive reported")
	}
	if !errors.Is(err, fabricengine.ErrArchiveFailed) {
		t.Errorf("Teardown.Remove() error = %v; want it to wrap fabricengine.ErrArchiveFailed", err)
	}
	if !strings.Contains(err.Error(), "lym batten run "+slug) {
		t.Errorf("Teardown.Remove() error = %q; want it to name the resume", err.Error())
	}
	if pathExists(h.PairCodeWorktree(slug)) {
		t.Errorf("task worktree present; want the local teardown done before the remote archive failed")
	}

	gitkit.MustRun(t, recordsRepoRoot, "git", "remote", "set-url", "origin", h.RecordsBare)
	restore := refuseRemoteBranchDeletions(t, h.RecordsBare)
	err = c.env.Teardown.Remove(context.Background())
	if err == nil {
		t.Fatal("Teardown.Remove() = nil with a remote refusing the deletion; want the failed remote deletion reported")
	}
	if !strings.Contains(err.Error(), "re-run lym batten run "+slug+" to retry the deletion") {
		t.Errorf("Teardown.Remove() error = %q; want it to name the resume", err.Error())
	}
	if pathExists(h.PairCodeWorktree(slug)) {
		t.Errorf("task worktree still present; want the pair removed before the remote deletion failed")
	}
	if !remoteArchiveTagExists(h.RecordsBare, slug) {
		t.Errorf("no archive/%s/ tag on the remote; want the records archived before the pair was removed", slug)
	}
	if !remoteBranchExists(h.RecordsBare, recordsBranch) {
		t.Errorf("%q gone from the remote although it refuses deletions; want it left for the resume", recordsBranch)
	}
	restore()

	// The refused deletion leaves the state of a removal killed between its local and remote deletions:
	// "remote only left" when the local records branch is already gone, otherwise "local and remote left".
	// The resume must finish either way.
	// A missing local branch is recreated from origin, so the removal has both halves of the deletion to finish.
	localBranch := "refs/heads/" + recordsBranch
	if exec.Command("git", "-C", recordsRepoRoot, "rev-parse", "--verify", localBranch).Run() != nil {
		gitkit.MustRun(t, recordsRepoRoot, "git", "fetch", "origin", recordsBranch)
		gitkit.MustRun(t, recordsRepoRoot, "git", "branch", recordsBranch, "FETCH_HEAD")
	}
	if err := c.env.Teardown.Remove(context.Background()); err != nil {
		t.Fatalf("Teardown.Remove() on resume = %v; want nil", err)
	}
	if remoteBranchExists(h.RecordsBare, recordsBranch) {
		t.Errorf("%q still on the remote after the resumed teardown; want it deleted", recordsBranch)
	}
	if exec.Command("git", "-C", recordsRepoRoot, "rev-parse", "--verify", localBranch).Run() == nil {
		t.Errorf("%q still present locally after the resumed teardown; want it deleted", recordsBranch)
	}
	if pathExists(h.PairCodeWorktree(slug)) {
		t.Errorf("task worktree still present after the resumed teardown; want it removed")
	}
}

// TestWiredTeardown_RemovesTheBenchPairsBeforeTheTaskPair drives the wired teardown row over a task and its bench pair.
// A bench pair whose archive push origin refuses halts the row Stuck, naming the bench pairs, with both pairs standing.
// Once origin accepts the push, the same row finishes Done and both pairs are gone.
func TestWiredTeardown_RemovesTheBenchPairsBeforeTheTaskPair(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const (
		task  = "task1"
		bench = "task1-b1"
	)
	h := copyRegistered(t, &taskBenchHub)
	gitkit.CommitFile(t, h.PairCodeWorktree(bench), "local.txt", "local\n", "a commit origin lacks")
	hook := filepath.Join(h.CodeBare, "hooks", "pre-receive")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatalf("create the hooks directory: %v", err)
	}
	script := "#!/bin/sh\nwhile read old new ref; do\n  case \"$ref\" in *" + bench + "*) exit 1 ;; esac\ndone\n"
	if err := os.WriteFile(hook, []byte(script), 0o755); err != nil {
		t.Fatalf("write the pre-receive hook: %v", err)
	}
	c := wireForHub(t, h, task, childDone)
	producer := battenshed.NewWorktreeTeardown("Worktree-Teardown", task, c.env.Teardown, c.env.PrimeLock, c.env.ScratchDir)

	outcome, pointer, err := producer.Call(context.Background())
	if err != nil || outcome != shedengine.Stuck {
		t.Fatalf("Worktree-Teardown over a refused bench archive = %q, reason %q, error %v; want %q", outcome, pointer.Reason, err, shedengine.Stuck)
	}
	if !strings.Contains(pointer.Reason, "the bench pairs of") {
		t.Errorf("Stuck reason = %q; want it to name the bench pairs", pointer.Reason)
	}
	for _, slug := range []string{task, bench} {
		if !pathExists(h.PairCodeWorktree(slug)) {
			t.Errorf("pair %s standing = false; want true after the refused bench archive", slug)
		}
	}

	if err := os.Remove(hook); err != nil {
		t.Fatalf("remove the pre-receive hook: %v", err)
	}
	outcome, pointer, err = producer.Call(context.Background())
	if err != nil || outcome != shedengine.Done {
		t.Fatalf("Worktree-Teardown once origin accepts the bench = %q, reason %q, error %v; want %q", outcome, pointer.Reason, err, shedengine.Done)
	}
	for _, slug := range []string{task, bench} {
		if pathExists(h.PairCodeWorktree(slug)) {
			t.Errorf("pair %s standing = true; want false after the resumed teardown", slug)
		}
	}
}

// TestTeardownPushSeams_PushesOffSkipThePairAndAPushWakesThePairsPusher drives the push and level seams over a pair.
// With git or pushes off the row reaches Done and removes the pair;
// neither half reads the task worktree, no push is marked and no pusher is started.
// With pushes on, Push marks the pair's push as wanted now and asks the real pusher start for the pair.
// Level reads true while both tips are on origin and false while the run's landing stands.
func TestTeardownPushSeams_PushesOffSkipThePairAndAPushWakesThePairsPusher(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := copyRegistered(t, &taskHub)
	// The rows run before the push below marks the pair's ledger entry, so each reads an unmarked pair.
	tests := []struct {
		name    string
		options fabricengine.SyncOptions
	}{
		{"GitOff", fabricengine.SyncOptions{SkipGit: true}},
		{"PushesOff", fabricengine.SyncOptions{SkipPush: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			locations := 0
			locateTask := func() (*lymcwd.Location, error) {
				locations++
				return nil, errors.New("the task worktree was read with pushes off")
			}
			starts := 0
			start := func(runpusher.Target) (bool, error) { starts++; return false, nil }
			push, level := teardownPushSeams(h.Location, "task1", locateTask, func() fabricengine.SyncOptions { return tt.options }, start)
			removes := 0
			deps := battenshed.TeardownDeps{
				Shutdown: func(context.Context) (string, error) { return "", nil },
				Push:     push,
				Level:    level,
				Remove:   func(context.Context) error { removes++; return nil },
			}
			lock := battenshed.PrimeLock{
				Path:    filepath.Join(t.TempDir(), "prime.lock"),
				Acquire: func() (func() error, bool, error) { return func() error { return nil }, true, nil },
			}
			producer := battenshed.NewWorktreeTeardown("Worktree-Teardown", "task1", deps, lock, t.TempDir())

			shedfake.RequireOutcome(t, producer, shedengine.Done)

			if locations != 0 {
				t.Errorf("task worktree reads = %d; want none", locations)
			}
			if removes != 1 {
				t.Errorf("removals = %d; want 1", removes)
			}
			if starts != 0 {
				t.Errorf("pusher starts = %d; want none", starts)
			}
			if entry, _, err := pushledger.Read(h.Path, pushledger.RecordsKey(h.PairRecordsSibling("task1"))); err != nil || entry.PushNow {
				t.Errorf("pair ledger entry = %+v, %v; want no push-now mark", entry, err)
			}
		})
	}

	var asked []runpusher.Target
	start := func(target runpusher.Target) (bool, error) {
		asked = append(asked, target)
		return runpusher.Start(target)
	}
	push, level := teardownPushSeams(h.Location, "task1", taskWorktreeLocator(h.Location, "task1"), func() fabricengine.SyncOptions { return fabricengine.SyncOptions{} }, start)

	if err := push(context.Background()); err != nil {
		t.Fatalf("push() = %v; want nil", err)
	}

	entry, found, err := pushledger.Read(h.Path, pushledger.RecordsKey(h.PairRecordsSibling("task1")))
	if err != nil || !found || !entry.PushNow || entry.Slug != "task1" || entry.Worktree != h.PairCodeWorktree("task1") {
		t.Errorf("pair ledger entry = %+v, %v, %v; want the push-now mark with the pair's worktree and slug", entry, found, err)
	}
	if len(asked) != 1 || asked[0].Location.WorktreeName != "task1" || asked[0].Slug != "task1" || !asked[0].Pair {
		t.Errorf("pusher targets = %+v; want the pair's target alone", asked)
	}
	if got, err := level(); err != nil || !got {
		t.Fatalf("level() with both tips on origin = %v, %v; want true, nil", got, err)
	}

	err = pushledger.Update(h.Path, pushledger.LandingKey, func(cur pushledger.Entry, _ bool) (pushledger.Entry, bool, error) {
		cur.Landings = []pushledger.Landing{{Run: "task1", Tip: "tip", ParentBranch: "main", At: time.Unix(1, 0)}}
		return cur, true, nil
	})
	if err != nil {
		t.Fatalf("record the landing: %v", err)
	}
	if got, err := level(); err != nil || got {
		t.Errorf("level() with the landing standing = %v, %v; want false, nil", got, err)
	}
}

// TestReviewTask_PairStandsWhileOriginHoldsTheBranch follows a review pair through its teardown row and its run's clear.
// The row ends Done with the pair standing, whether or not origin still holds the branch.
// Clearing the done run once the pair and the board entry are both gone leaves the author's branch on origin.
// The slug is the branch's own name, and no step touches a ref of either origin.
func TestReviewTask_PairStandsWhileOriginHoldsTheBranch(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "login"
	h := copyHub(t, hubforge.Shape{Anchor: "."})
	gitkit.Git(t, h.CodeBare, "update-ref", "refs/heads/"+slug, "HEAD")
	board, err := boardengine.OpenHub(h.Path)
	if err != nil {
		t.Fatalf("OpenHub() error = %v", err)
	}
	if _, err := board.UpsertTask(map[string]any{
		"slug": slug, "title": "Review login", "kind": boardengine.KindTask, "labels": []string{boardengine.LabelResearch},
		"recipe": shedrun.RecipeSampler, boardengine.OriginBranchKey: slug,
	}); err != nil {
		t.Fatalf("UpsertTask() error = %v", err)
	}
	running := boardengine.RunStatus("running", "Run-Shed")
	if err := board.SetStatus(slug, &running); err != nil {
		t.Fatalf("SetStatus() error = %v", err)
	}
	branch, err := recordReviewedBranch(h.Location, slug)
	if err != nil || branch != slug {
		t.Fatalf("recordReviewedBranch(%s) = %q, %v; want %s", slug, branch, err, slug)
	}
	hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{OriginBranch: branch})
	gitkit.CommitFile(t, h.PairCodeWorktree(slug), "note.txt", "a note\n", "a reviewer's commit origin never gets")

	c := wireForHub(t, h, slug, func(string, string) (shedengine.Status, bool, error) {
		return shedengine.Status{State: shedengine.StateDone}, true, nil
	})
	deps := c.env.Teardown
	locate := func() (*lymcwd.Location, error) { return lymcwd.ResolveWorktree(h.PairCodeWorktree(slug)) }
	deps.Push, deps.Level = teardownPushSeams(h.Location, slug, locate, func() fabricengine.SyncOptions { return fabricengine.SyncOptions{} },
		func(target runpusher.Target) (bool, error) { return false, nil })
	teardown := func() {
		t.Helper()
		producer := battenshed.NewWorktreeTeardown("Worktree-Teardown", slug, deps, c.env.PrimeLock, c.env.ScratchDir)
		outcome, pointer, err := producer.Call(context.Background())
		if err != nil || outcome != shedengine.Done {
			t.Fatalf("Worktree-Teardown = %q, reason %q, error %v; want Done", outcome, pointer.Reason, err)
		}
	}

	teardown()
	if !pathExists(h.PairCodeWorktree(slug)) {
		t.Fatal("the pair is gone while origin holds its branch; want it standing")
	}
	if got := gitkit.Git(t, h.CodeBare, "log", "-1", "--format=%s", slug); strings.Contains(got, "reviewer") {
		t.Errorf("origin's %s is at %q; want the author's tip untouched", slug, got)
	}

	// The row reads nothing from origin, so a gone branch leaves the pair to the dobby too.
	gitkit.Git(t, h.CodeBare, "update-ref", "-d", "refs/heads/"+slug)
	teardown()
	if !pathExists(h.PairCodeWorktree(slug)) {
		t.Fatal("the row removed a review pair; want it left standing for the dobby")
	}

	gitkit.Git(t, h.CodeBare, "update-ref", "refs/heads/"+slug, "HEAD")
	codeBefore, recordsBefore := gitkit.Git(t, h.CodeBare, "for-each-ref"), gitkit.Git(t, h.RecordsBare, "for-each-ref")
	remover, err := pairteardown.New(h.Location)
	if err != nil {
		t.Fatalf("pairteardown.New() error = %v", err)
	}
	if _, err := remover.RemovePair(pairteardown.Request{Slug: slug, Local: true, Force: true}); err != nil {
		t.Fatalf("RemovePair(%s) error = %v", slug, err)
	}
	// The run no longer holds the entry, so the board lets it go.
	if err := board.SetStatus(slug, nil); err != nil {
		t.Fatalf("SetStatus(nil) error = %v", err)
	}
	if err := board.RemoveTask(slug); err != nil {
		t.Fatalf("RemoveTask(%s) error = %v", slug, err)
	}
	statusPath, statusLock := shedrun.StatusFile(h.Location, slug), shedrun.StatusLock(h.Location, slug)
	if err := os.MkdirAll(filepath.Dir(statusLock), 0o755); err != nil {
		t.Fatalf("mkdir the status lock directory: %v", err)
	}
	if err := state.WriteJSON(statusPath, statusLock, shedengine.Status{State: shedengine.StateDone}); err != nil {
		t.Fatalf("write the done status: %v", err)
	}
	if cleared, err := ClearDoneRun(h.Location, slug); err != nil || !cleared {
		t.Fatalf("ClearDoneRun(%s) = %v, %v; want true, nil", slug, cleared, err)
	}
	if got := gitkit.Git(t, h.CodeBare, "for-each-ref"); got != codeBefore {
		t.Errorf("the code origin's refs after the clear = %q; want them as before, %q", got, codeBefore)
	}
	if got := gitkit.Git(t, h.RecordsBare, "for-each-ref"); got != recordsBefore {
		t.Errorf("the records origin's refs after the clear = %q; want them as before, %q", got, recordsBefore)
	}
}
