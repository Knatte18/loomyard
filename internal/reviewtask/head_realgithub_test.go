// head_realgithub_test.go reads a real pull request on GitHub,
// so a change in how GitHub answers the read fails it.
// It needs the network; a GitHub token in GH_TOKEN or GITHUB_TOKEN is used when set.

package reviewtask_test

import (
	"fmt"
	"os"
	"testing"

	"github.com/google/go-github/v75/github"

	"github.com/Knatte18/loomyard/internal/reviewtask"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The pull request the real-GitHub test reads: an open one of a public repository, from a branch of that repository.
// The branch exists for this test alone and is named so that no run slug can take it.
// Cancelling or landing a run therefore never deletes it or closes the pull request.
// When the branch is gone, push it back from the pull request's head, which GitHub keeps:
//
//	git fetch https://github.com/Knatte18/lym-sandbox.git refs/pull/2/head
//	git push https://github.com/Knatte18/lym-sandbox.git FETCH_HEAD:refs/heads/fixture/prreview
//
// Then reopen the pull request with `gh pr reopen 2 --repo Knatte18/lym-sandbox`.
// When it cannot be reopened, open a new one from the branch into main.
// Then set realNumber to its number, and write that number into the commands above for the next restore.
const (
	realOwner  = "Knatte18"
	realRepo   = "lym-sandbox"
	realNumber = 2
	realBranch = "fixture/prreview"
)

func TestHead_RealGitHub(t *testing.T) {
	tiergate.Require(t, 4)
	t.Parallel()
	client := github.NewClient(nil)
	for _, name := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if token := os.Getenv(name); token != "" {
			client = client.WithAuthToken(token)
			break
		}
	}

	head, err := reviewtask.GitHubHeads(client, realOwner, realRepo).Head(t.Context(), realNumber)
	if err != nil {
		t.Fatalf("Head(#%d of %s/%s) error = %v; the test needs that pull request open on GitHub", realNumber, realOwner, realRepo, err)
	}
	wantURL := fmt.Sprintf("https://github.com/%s/%s/pull/%d", realOwner, realRepo, realNumber)
	if head.State != reviewtask.StateOpen || head.Branch != realBranch || head.FromFork || head.URL != wantURL || head.Title == "" {
		t.Errorf("Head() = %+v; want the open pull request from %s at %s with its title", head, realBranch, wantURL)
	}
}
