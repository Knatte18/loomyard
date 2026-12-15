// review_realgithub_test.go drives Review against a real pull request on GitHub,
// so a change in how GitHub answers the read or serves the head branch fails it.
// It needs the network; a GitHub token in GH_TOKEN or GITHUB_TOKEN is used when set.

package prreview_test

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/google/go-github/v75/github"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/prreview"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The pull request the real-GitHub test reviews: an open one of a public repository, from a branch of that repository.
// The branch exists for this test alone and is named so that no run slug can take it.
// Cancelling or landing a run therefore never deletes it or closes the pull request.
// When the branch is gone, push it back from the pull request's head, which GitHub keeps:
//
//	git fetch https://github.com/Knatte18/lym-test.git refs/pull/6/head
//	git push https://github.com/Knatte18/lym-test.git FETCH_HEAD:refs/heads/fixture/prreview
//
// Then reopen the pull request with `gh pr reopen 6 --repo Knatte18/lym-test`.
// When it cannot be reopened, open a new one from the branch into main.
// Then set realNumber to its number, and write that number into the commands above for the next restore.
const (
	realOwner  = "Knatte18"
	realRepo   = "lym-test"
	realNumber = 6
	realBranch = "fixture/prreview"
)

// realOrigin is the clone URL of the repository that holds the reviewed pull request.
const realOrigin = "https://github.com/" + realOwner + "/" + realRepo + ".git"

// realHeads returns the reader of the pull requests behind h's origin.
// With a token in the environment it is the one Review gets in production;
// without one it reads the public repository unauthenticated.
func realHeads(t *testing.T, h *hubforge.Hub) prreview.HeadReader {
	t.Helper()
	if os.Getenv("GH_TOKEN") == "" && os.Getenv("GITHUB_TOKEN") == "" {
		return prreview.GitHubHeads(github.NewClient(nil), realOwner, realRepo)
	}
	heads, err := prreview.OriginHeads(h.Location)
	if err != nil {
		t.Fatalf("OriginHeads() error = %v", err)
	}
	return heads
}

// TestReview_RealGitHub reviews the pull request the constants name, from a hub whose origin is its repository.
// The pair stands on the head branch at the tip GitHub serves.
// The record names the pull request, and the agent opens in the pair.
// Removing the pair then leaves no worktree.
func TestReview_RealGitHub(t *testing.T) {
	tiergate.Require(t, 4)
	t.Parallel()
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	prime := h.PrimeWorktree()
	gitkit.Git(t, prime, "remote", "set-url", "origin", realOrigin)
	// The hermetic git environment refuses every transport but file, so the code repository allows https itself.
	gitkit.Git(t, prime, "config", "protocol.https.allow", "always")
	remoteTip, _, _ := strings.Cut(gitkit.Git(t, prime, "ls-remote", "origin", "refs/heads/"+realBranch), "\t")
	if remoteTip == "" {
		t.Fatalf("%s holds no branch %s; the test needs pull request #%d open from it", realOrigin, realBranch, realNumber)
	}

	var opened []prreview.AgentRequest
	deps := prreview.Deps{Heads: realHeads(t, h), OpenAgent: func(req prreview.AgentRequest) (string, error) {
		opened = append(opened, req)
		return req.Role, nil
	}}
	result, err := prreview.Review(t.Context(), h.Location, prreview.Request{Number: realNumber}, deps)
	if err != nil {
		t.Fatalf("Review(#%d of %s/%s) error = %v; the test needs that pull request open on GitHub", realNumber, realOwner, realRepo, err)
	}
	slug := prreview.Slug(realNumber)
	wantURL := fmt.Sprintf("https://github.com/%s/%s/pull/%d", realOwner, realRepo, realNumber)
	if result.Slug != slug || result.Branch != realBranch || result.URL != wantURL || result.Agent != slug+"-review" || result.AgentError != "" {
		t.Errorf("Review() = %+v; want pair %s on %s at %s with agent %s-review", result, slug, realBranch, wantURL, slug)
	}
	pair := h.PairCodeWorktree(slug)
	if got := strings.TrimSpace(gitkit.Git(t, pair, "rev-parse", "HEAD")); got != remoteTip {
		t.Errorf("the pair's HEAD = %s; want GitHub's tip of %s, %s", got, realBranch, remoteTip)
	}
	if got := strings.TrimSpace(gitkit.Git(t, pair, "rev-parse", "--abbrev-ref", "@{upstream}")); got != "origin/"+realBranch {
		t.Errorf("the pair's upstream = %q; want origin/%s", got, realBranch)
	}
	rec, err := prreview.ReadRecord(h.Path)
	if err != nil {
		t.Fatalf("ReadRecord() error = %v", err)
	}
	if want := (prreview.Pair{Number: realNumber, Branch: realBranch, URL: wantURL}); rec.Pairs[slug] != want {
		t.Errorf("review-pair record = %+v; want %s as %+v", rec.Pairs, slug, want)
	}
	if len(opened) != 1 || opened[0].Dir != pair || opened[0].Role != slug+"-review" {
		t.Errorf("agents opened = %+v; want one %s-review in %s", opened, slug, pair)
	}

	if _, err := pairteardown.RemoveReviewPair(t.Context(), h.Location, slug, false); err != nil {
		t.Fatalf("RemoveReviewPair(%s) error = %v", slug, err)
	}
	if _, err := os.Stat(fabricengine.WorktreePath(h.Location, slug)); !os.IsNotExist(err) {
		t.Errorf("pair %s stands after its removal (stat error %v); want it gone", slug, err)
	}
}
