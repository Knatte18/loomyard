// mergedpr.go looks up the merged pull request a task branch's tip was the head of, for `lym fabric cleanup --remote`.
// The lookup lives here, not in `fabricengine`, because the engine imports no GitHub client.

package fabriccli

import (
	"context"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/githubclient"
	"github.com/google/go-github/v75/github"
)

// findMergedPR returns the number of the merged pull request from branch whose head commit is tip.
// It looks on the repository behind remoteURL and returns 0 when there is none.
// It is a package-level variable so tests can substitute the GitHub call.
var findMergedPR = fetchMergedPR

// fetchMergedPR returns the number of the merged pull request from branch whose head commit is tip, 0 for none.
// It looks on the GitHub repository behind remoteURL, at one page of the newest closed pull requests from branch.
// A branch with more closed pull requests than a page holds reads as having no older one, which keeps the branch.
func fetchMergedPR(ctx context.Context, remoteURL, branch, tip string) (int, error) {
	owner, repo, err := githubclient.ParseOwnerRepo(remoteURL)
	if err != nil {
		return 0, err
	}
	client, err := githubclient.New()
	if err != nil {
		return 0, err
	}

	listCtx, cancel := context.WithTimeout(ctx, prListTimeout)
	defer cancel()
	prs, _, err := client.PullRequests.List(listCtx, owner, repo, &github.PullRequestListOptions{
		State:       "closed",
		Head:        owner + ":" + branch,
		ListOptions: github.ListOptions{PerPage: prListPageSize},
	})
	if err != nil {
		return 0, fmt.Errorf("list closed pull requests of %s/%s from %s: %w", owner, repo, branch, err)
	}
	return mergedPRAt(prs, owner, repo, tip), nil
}

// mergedPRAt returns the number of the first pull request in prs that was merged with tip as its head commit, 0 for none.
// The head must live in owner/repo, since a fork's branch of the same name is another branch.
func mergedPRAt(prs []*github.PullRequest, owner, repo, tip string) int {
	for _, pr := range prs {
		head := pr.GetHead()
		// A listed pull request carries no merged flag, only the time of its merge.
		merged := pr.MergedAt != nil
		if merged && head.GetSHA() == tip && strings.EqualFold(head.GetRepo().GetFullName(), owner+"/"+repo) {
			return pr.GetNumber()
		}
	}
	return 0
}
