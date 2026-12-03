// dobbyintake_realgithub_test.go tests the intake's listing of unrecorded open issues against real GitHub.
// A change in how GitHub answers the issue reads fails it.
// It needs the network and a GitHub token in GH_TOKEN or GITHUB_TOKEN, and is skipped without one.

package beamcli

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubissues"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// realIssuesOrigin is the clone URL of a public repository that holds no open issue and one open pull request.
const realIssuesOrigin = "https://github.com/Knatte18/lym-test.git"

// realOpenPull is the open pull request of that repository, which GitHub's issue list includes.
const realOpenPull = 2

// TestUnrecordedOpenIssuesOf_RealGitHub lists the open issues that a hub's board does not record.
// The listing reads the repository the constants name.
// The repository holds no open issue, so the listing is empty and its open pull request stays out of it.
func TestUnrecordedOpenIssuesOf_RealGitHub(t *testing.T) {
	tiergate.Require(t, 4)
	t.Parallel()
	if os.Getenv("GH_TOKEN") == "" && os.Getenv("GITHUB_TOKEN") == "" {
		t.Skip("no GitHub token in GH_TOKEN or GITHUB_TOKEN; the listing reads the token's login to judge each issue's authors")
	}
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	repo, err := hubissues.Open(realIssuesOrigin)
	if err != nil {
		t.Fatalf("Open(%s) error = %v", realIssuesOrigin, err)
	}

	issues, err := unrecordedOpenIssuesOf(repo, h.BoardDir())
	if err != nil {
		t.Fatalf("unrecordedOpenIssuesOf(%s) error = %v", repo.FullName(), err)
	}
	if len(issues) != 0 {
		t.Errorf("unrecordedOpenIssuesOf(%s) = %+v; want none, since the repository holds no open issue and pull request #%d stays out",
			repo.FullName(), issues, realOpenPull)
	}
}
