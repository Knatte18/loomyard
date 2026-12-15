// dobbyintake_realgithub_test.go tests the intake's listing of unrecorded open issues against real GitHub.
// A change in how GitHub answers the issue reads fails it.
// It needs the network and a GitHub token in GH_TOKEN or GITHUB_TOKEN, and is skipped without one.

package beamcli

import (
	"os"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubissues"
	"github.com/Knatte18/loomyard/internal/intakeagent"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// realIssuesOrigin is the clone URL of a public repository that holds open issues and pull requests.
const realIssuesOrigin = "https://github.com/Knatte18/lym-test.git"

// realOpenPull is an open pull request of that repository, which GitHub's issue list includes.
const realOpenPull = 2

// realPinnedIssue is an open issue of that repository with one comment, kept open for this test.
const realPinnedIssue = 5

// realPinnedAuthor is the login that opened the pinned issue and wrote its one comment.
const realPinnedAuthor = "Knatte18"

// TestUnrecordedOpenIssuesOf_RealGitHub lists the open issues that a hub's board does not record.
// The listing reads the repository the constants name.
// It leaves the open pull request out and holds the pinned issue.
// The pinned issue is judged untrusted exactly when the token's login is not the author of the issue and its comment.
// Once the board records the pinned issue, the listing is the same less that issue.
func TestUnrecordedOpenIssuesOf_RealGitHub(t *testing.T) {
	tiergate.Require(t, 4)
	t.Parallel()
	if os.Getenv("GH_TOKEN") == "" && os.Getenv("GITHUB_TOKEN") == "" {
		t.Skip("no GitHub token in GH_TOKEN or GITHUB_TOKEN; the listing reads the token's login to judge each issue's authors")
	}
	boardkit.InstallReplay(t)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	repo, err := hubissues.Open(realIssuesOrigin)
	if err != nil {
		t.Fatalf("Open(%s) error = %v", realIssuesOrigin, err)
	}
	login, err := repo.TokenLogin()
	if err != nil || login == "" {
		t.Fatalf("TokenLogin() = %q, %v; want a login", login, err)
	}
	pinned, err := repo.ReadIssue(realPinnedIssue)
	if err != nil {
		t.Fatalf("ReadIssue(%d) error = %v", realPinnedIssue, err)
	}
	if pinned.Issue.State != "open" || pinned.Issue.PullRequest || len(pinned.Comments) != 1 ||
		pinned.Issue.Author != realPinnedAuthor || pinned.Comments[0].Author != realPinnedAuthor {
		t.Fatalf("ReadIssue(%d) = %+v; the test needs #%d an open issue with one comment, both by %s",
			realPinnedIssue, pinned, realPinnedIssue, realPinnedAuthor)
	}
	wantPinned := intakeagent.ListedIssue{Number: realPinnedIssue, Untrusted: login != realPinnedAuthor}

	before, err := unrecordedOpenIssuesOf(repo, h.BoardDir())
	if err != nil {
		t.Fatalf("unrecordedOpenIssuesOf(%s) error = %v", repo.FullName(), err)
	}
	if !slices.Contains(before, wantPinned) {
		t.Errorf("unrecordedOpenIssuesOf(%s) = %+v; want it to hold %+v for token login %q", repo.FullName(), before, wantPinned, login)
	}
	if slices.ContainsFunc(before, func(issue intakeagent.ListedIssue) bool { return issue.Number == realOpenPull }) {
		t.Errorf("unrecordedOpenIssuesOf(%s) = %+v; want pull request #%d left out", repo.FullName(), before, realOpenPull)
	}

	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
	if err != nil {
		t.Fatalf("load board config: %v", err)
	}
	cfg.Path = h.BoardDir()
	record := boardengine.ImportRequest{
		Issue: boardengine.InboxIssue{
			Number: realPinnedIssue, Title: pinned.Issue.Title, URL: pinned.Issue.URL, Open: true, CommentCount: len(pinned.Comments),
		},
		Slug:           "pinned-issue",
		Labels:         []string{"enhancement"},
		Untrusted:      wantPinned.Untrusted,
		VettedComments: new(1),
	}
	if _, err := boardengine.New(cfg).ImportIssue(record); err != nil {
		t.Fatalf("ImportIssue(#%d) = %v; want nil", realPinnedIssue, err)
	}

	after, err := unrecordedOpenIssuesOf(repo, h.BoardDir())
	if err != nil {
		t.Fatalf("unrecordedOpenIssuesOf(%s) after the board records #%d, error = %v", repo.FullName(), realPinnedIssue, err)
	}
	want := slices.DeleteFunc(slices.Clone(before), func(issue intakeagent.ListedIssue) bool { return issue.Number == realPinnedIssue })
	if !slices.Equal(after, want) {
		t.Errorf("unrecordedOpenIssuesOf(%s) after the board records #%d = %+v; want %+v", repo.FullName(), realPinnedIssue, after, want)
	}
}
