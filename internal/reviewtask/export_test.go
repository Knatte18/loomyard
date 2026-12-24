// export_test.go exposes the pull request read and its mapping to the external test package.

package reviewtask

import "github.com/google/go-github/v75/github"

// HeadOf returns where a pull request of owner/repo stands, with merged winning over closed.
var HeadOf = headOf

// GitHubHeads returns the reader of the pull requests of owner/repo through gh.
func GitHubHeads(gh *github.Client, owner, repo string) HeadReader {
	return githubHeads{gh: gh, owner: owner, repo: repo}
}
