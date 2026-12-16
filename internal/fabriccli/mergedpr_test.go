// mergedpr_test.go covers which listed pull request proves that a branch's tip was merged.

package fabriccli

import (
	"testing"
	"time"

	"github.com/google/go-github/v75/github"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMergedPRAt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	pr := func(number int, fullName, sha string, merged bool) *github.PullRequest {
		listed := testPR(fullName, "task")
		listed.Number, listed.Head.SHA = github.Ptr(number), github.Ptr(sha)
		if merged {
			listed.MergedAt = &github.Timestamp{Time: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
		}
		return listed
	}
	unmerged, fork, earlier := pr(1, "owner/repo", "tip", false), pr(2, "someone/repo", "tip", true), pr(3, "owner/repo", "older", true)
	tests := []struct {
		name string
		prs  []*github.PullRequest
		want int
	}{
		{"TakesTheMergedOneWithThatHead", []*github.PullRequest{unmerged, fork, earlier, pr(4, "Owner/Repo", "tip", true)}, 4},
		{"ClosedUnmergedForkAndOlderHeadsProveNothing", []*github.PullRequest{unmerged, fork, earlier, {}}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := mergedPRAt(tt.prs, "owner", "repo", "tip"); got != tt.want {
				t.Errorf("mergedPRAt() = %d; want %d", got, tt.want)
			}
		})
	}
}
