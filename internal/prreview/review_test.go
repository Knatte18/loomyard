// review_test.go drives Review on a real hub whose origin holds a colleague's branch.
// GitHub and the agent open are faked.

package prreview_test

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/prreview"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// scriptedHeads answers each pull request's read with the head it holds for that number.
type scriptedHeads map[int]prreview.Head

func (s scriptedHeads) Head(_ context.Context, number int) (prreview.Head, error) {
	return s[number], nil
}

// TestReview_MakesAPairOverTheHeadBranchAndOpensItsAgent reviews an open pull request from origin's own repository.
// The pair stands on the head branch at origin's tip with nothing pushed, the record names it, and the agent opens in it.
// A second review of the same number, a fork's pull request and a closed one are refused with no pair made.
// A review of a second pull request then leaves the record holding both pairs.
// Removing the first pair pushes nothing to origin's records store.
func TestReview_MakesAPairOverTheHeadBranchAndOpensItsAgent(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	const branch = "feature/colleague"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	clone := t.TempDir()
	gitkit.MustRun(t, clone, "git", "clone", "--quiet", h.CodeBare, ".")
	gitkit.MustRun(t, clone, "git", "checkout", "--quiet", "-b", branch)
	originTip := gitkit.CommitFile(t, clone, "change.txt", "the colleague's change\n", "a colleague's change")
	gitkit.MustRun(t, clone, "git", "push", "--quiet", "origin", branch)
	const secondBranch = "feature/second"
	gitkit.MustRun(t, clone, "git", "checkout", "--quiet", "-b", secondBranch)
	gitkit.CommitFile(t, clone, "second.txt", "another change\n", "another colleague's change")
	gitkit.MustRun(t, clone, "git", "push", "--quiet", "origin", secondBranch)

	heads := scriptedHeads{
		10: {State: prreview.StateOpen, Branch: secondBranch, Repository: "owner/repo", URL: "https://github.com/owner/repo/pull/10"},
		7:  {State: prreview.StateOpen, Branch: branch, Repository: "owner/repo", URL: "https://github.com/owner/repo/pull/7"},
		8:  {State: prreview.StateOpen, Branch: "main", FromFork: true, Repository: "someone/repo"},
		9:  {State: prreview.StateClosed, Branch: branch},
	}
	var opened []prreview.AgentRequest
	deps := prreview.Deps{Heads: heads, OpenAgent: func(req prreview.AgentRequest) (string, error) {
		opened = append(opened, req)
		return req.Role, nil
	}}

	result, err := prreview.Review(t.Context(), h.Location, prreview.Request{Number: 7}, deps)
	if err != nil {
		t.Fatalf("Review(#7) error = %v", err)
	}
	if result.Slug != "pr-7" || result.Branch != branch || result.Agent != "pr-7-review" || result.AgentError != "" {
		t.Errorf("Review(#7) = %+v; want pair pr-7 on %s with agent pr-7-review", result, branch)
	}
	if got := strings.TrimSpace(gitkit.Git(t, h.PairCodeWorktree("pr-7"), "rev-parse", "HEAD")); got != originTip {
		t.Errorf("the pair's HEAD = %s; want origin's tip %s", got, originTip)
	}
	if got := strings.TrimSpace(gitkit.Git(t, h.PairCodeWorktree("pr-7"), "rev-parse", "--abbrev-ref", "@{upstream}")); got != "origin/"+branch {
		t.Errorf("the pair's upstream = %q; want origin/%s", got, branch)
	}
	if got := strings.TrimSpace(gitkit.Git(t, h.RecordsBare, "branch", "--list", fabriclayout.RecordsBranchName(branch))); got != "" {
		t.Errorf("origin's records branches hold %q; want the add to push no records branch", got)
	}
	rec, err := prreview.ReadRecord(h.Path)
	if err != nil {
		t.Fatalf("ReadRecord() error = %v", err)
	}
	wantFirst := prreview.Pair{Number: 7, Branch: branch, URL: "https://github.com/owner/repo/pull/7"}
	if rec.Pairs["pr-7"] != wantFirst {
		t.Errorf("review-pair record = %+v; want pr-7 as %+v", rec.Pairs, wantFirst)
	}
	reviewerSkills := []string{"scribe:prose", "scribe:conversation", "scribe:code-quality", "scribe:testing"}
	if len(opened) != 1 || opened[0].Dir != h.PairCodeWorktree("pr-7") || opened[0].Role != "pr-7-review" || !slices.Equal(opened[0].Skills[:len(reviewerSkills)], reviewerSkills) {
		t.Errorf("agents opened = %+v; want one pr-7-review in %s loading %v first", opened, h.PairCodeWorktree("pr-7"), reviewerSkills)
	}

	for _, tt := range []struct {
		name   string
		number int
		want   string
	}{
		{"PairStands", 7, "already stands"},
		{"Fork", 8, "comes from the fork someone/repo"},
		{"Closed", 9, "is closed"},
	} {
		if _, err := prreview.Review(t.Context(), h.Location, prreview.Request{Number: tt.number}, deps); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: Review(#%d) error = %v; want one saying %q", tt.name, tt.number, err, tt.want)
		}
	}
	if len(opened) != 1 {
		t.Errorf("agents opened after the refusals = %d; want only the first", len(opened))
	}
	for _, slug := range []string{"pr-8", "pr-9"} {
		if _, err := os.Stat(fabricengine.WorktreePath(h.Location, slug)); !os.IsNotExist(err) {
			t.Errorf("pair %s stands after its refusal (stat error %v); want none made", slug, err)
		}
	}

	if _, err := prreview.Review(t.Context(), h.Location, prreview.Request{Number: 10}, deps); err != nil {
		t.Fatalf("Review(#10) error = %v", err)
	}
	rec, err = prreview.ReadRecord(h.Path)
	if err != nil {
		t.Fatalf("ReadRecord() after #10 error = %v", err)
	}
	wantSecond := prreview.Pair{Number: 10, Branch: secondBranch, URL: "https://github.com/owner/repo/pull/10"}
	if len(rec.Pairs) != 2 || rec.Pairs["pr-7"] != wantFirst || rec.Pairs["pr-10"] != wantSecond {
		t.Errorf("review-pair record after #10 = %+v; want pr-7 as %+v and pr-10 as %+v", rec.Pairs, wantFirst, wantSecond)
	}

	recordsBefore := gitkit.Git(t, h.RecordsBare, "for-each-ref")
	if _, err := pairteardown.RemoveReviewPair(t.Context(), h.Location, "pr-7", false); err != nil {
		t.Fatalf("RemoveReviewPair(pr-7) error = %v", err)
	}
	if _, err := os.Stat(fabricengine.WorktreePath(h.Location, "pr-7")); !os.IsNotExist(err) {
		t.Errorf("pair pr-7 stands after its removal (stat error %v); want it gone", err)
	}
	if got := gitkit.Git(t, h.RecordsBare, "for-each-ref"); got != recordsBefore {
		t.Errorf("origin's records refs after the removal = %q; want them as before, %q", got, recordsBefore)
	}
	if got := strings.TrimSpace(gitkit.Git(t, h.RecordsBare, "branch", "--list", fabriclayout.RecordsBranchName(branch))); got != "" {
		t.Errorf("origin's records branches hold %q after the removal; want the removal to push none", got)
	}
	if again, err := prreview.Review(t.Context(), h.Location, prreview.Request{Number: 7}, deps); err != nil || again.Slug != "pr-7" {
		t.Errorf("Review(#7) after its removal = %+v, %v; want the pair made again", again, err)
	}
}
