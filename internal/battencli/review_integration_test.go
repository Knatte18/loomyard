// review_integration_test.go drives the wired create and teardown rows of a task that reviews a branch origin holds.

package battencli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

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
