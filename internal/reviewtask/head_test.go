// head_test.go covers the mapping of a pull request GitHub returns, the default slug of a branch,
// and the scripted reader of pull requests the other tests use.

package reviewtask_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-github/v75/github"

	"github.com/Knatte18/loomyard/internal/reviewtask"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestHeadOf maps each recorded answer of GitHub under testdata, read as a pull request of owner/repo.
func TestHeadOf(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		recording   string
		owner, repo string
		want        reviewtask.Head
	}{
		{
			// The owner and name differ in case from the recording's, as an origin URL's may.
			recording: "pull-open.json", owner: "knatte18", repo: "Lym-Test",
			want: reviewtask.Head{State: reviewtask.StateOpen, Branch: "fixture/prreview", Repository: "Knatte18/lym-test", URL: "https://github.com/Knatte18/lym-test/pull/6",
				Title:       "Fixture for internal/prreview's real-GitHub test; keep open",
				Description: "Fixture PR for lym's TestReview_RealGitHub in internal/prreview. Keep it open and never delete its branch."},
		},
		{
			recording: "pull-fork.json", owner: "octocat", repo: "Hello-World",
			want: reviewtask.Head{State: reviewtask.StateOpen, Branch: "master", FromFork: true, Repository: "harshithak2802-creat/Hello-World",
				URL: "https://github.com/octocat/Hello-World/pull/11923", Title: "Update README"},
		},
		{
			recording: "pull-merged-repository-gone.json", owner: "cli", repo: "cli",
			want: reviewtask.Head{State: reviewtask.StateMerged, Branch: "dnf5", FromFork: true, URL: "https://github.com/cli/cli/pull/9844",
				Title: "Set `dnf5` commands as default",
				Description: "Fedora 41 is now stable! :tada:\r\n\r\nCloses #9840\r\n\r\n<!--\r\n  Thank you for contributing to GitHub CLI!\r\n" +
					"  To reference an open issue, please write this in your description: `Fixes #NUMBER`\r\n-->"},
		},
		{
			recording: "pull-closed.json", owner: "Knatte18", repo: "lym-test",
			want: reviewtask.Head{State: reviewtask.StateClosed, Branch: "ghrec-recording-throwaway", Repository: "Knatte18/lym-test",
				URL: "https://github.com/Knatte18/lym-test/pull/4", Title: "Throwaway pull request for a ghrec recording",
				Description: "Opened for one ghrec recording run, and closed when the run ends."},
		},
	}
	for _, tt := range tests {
		t.Run(tt.recording, func(t *testing.T) {
			t.Parallel()
			recorded, err := os.ReadFile(filepath.Join("testdata", tt.recording))
			if err != nil {
				t.Fatalf("read the recording: %v", err)
			}
			var pull github.PullRequest
			if err := json.Unmarshal(recorded, &pull); err != nil {
				t.Fatalf("decode the recording: %v", err)
			}
			if got := reviewtask.HeadOf(&pull, tt.owner, tt.repo); got != tt.want {
				t.Errorf("HeadOf() = %+v; want %+v", got, tt.want)
			}
		})
	}
}

func TestDefaultSlug(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for branch, want := range map[string]string{
		"login":                  "login",
		"hanf/login-form":        "login-form",
		"team/hanf/fix.v2+retry": "fix-v2-retry",
		"hanf/a-branch-name-that-runs-past-the-limit": "a-branch-name-that-runs-past-the",
		"hanf/...": "",
	} {
		if got := reviewtask.DefaultSlug(branch); got != want {
			t.Errorf("DefaultSlug(%q) = %q; want %q", branch, got, want)
		}
	}
}

// scriptedHeads answers each pull request's read with the head it holds for that number, and fails for one it lacks.
type scriptedHeads map[int]reviewtask.Head

func (s scriptedHeads) Head(_ context.Context, number int) (reviewtask.Head, error) {
	head, ok := s[number]
	if !ok {
		return reviewtask.Head{}, errors.New("not found")
	}
	return head, nil
}
