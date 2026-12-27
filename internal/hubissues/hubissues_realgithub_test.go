// hubissues_realgithub_test.go reads pull requests of a public repository on real GitHub through Repo's issue calls.
// It also reads the edits of one issue of the public repository cli/cli and compares them with the recording.
// A change in how GitHub answers those reads fails it.
// It needs the network.
// A GitHub token in GH_TOKEN or GITHUB_TOKEN is used when set.
// Without one, the reads that judge authors against the token's login are skipped.

package hubissues_test

import (
	"fmt"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/google/go-github/v75/github"

	"github.com/Knatte18/loomyard/internal/hubissues"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The public repository on real GitHub, which holds pull requests and open issues.
const (
	realOwner    = "Knatte18"
	realRepoName = "lym-sandbox"
	// realOpenPull is an open pull request.
	realOpenPull = 2
	// realClosedPull is a closed pull request with comments.
	realClosedPull = 1
)

// openRealRepo returns the repository the constants name, and whether it reads with a token.
// With a token in the environment it is opened as in production;
// without one it reads the public repository unauthenticated.
func openRealRepo(t *testing.T) (*hubissues.Repo, bool) {
	t.Helper()
	if os.Getenv("GH_TOKEN") == "" && os.Getenv("GITHUB_TOKEN") == "" {
		return hubissues.New(github.NewClient(nil), realOwner, realRepoName), false
	}
	repo, err := hubissues.Open(fmt.Sprintf("https://github.com/%s/%s.git", realOwner, realRepoName))
	if err != nil {
		t.Fatalf("Open(%s/%s) error = %v", realOwner, realRepoName, err)
	}
	return repo, true
}

// untrustedFor reports whether read's issue or one of its comments has an author other than login.
func untrustedFor(login string, read hubissues.IssueRead) bool {
	authors := []string{read.Issue.Author}
	for _, comment := range read.Comments {
		authors = append(authors, comment.Author)
	}
	return slices.ContainsFunc(authors, func(author string) bool { return author != login })
}

func TestRepo_ReadsRealGitHub(t *testing.T) {
	tiergate.Require(t, 4)
	t.Parallel()
	repo, authenticated := openRealRepo(t)

	open, err := repo.ListOpenIssues()
	if err != nil {
		t.Fatalf("ListOpenIssues() error = %v", err)
	}
	for _, issue := range open {
		if issue.PullRequest || issue.Number == realOpenPull || issue.State != "open" {
			t.Errorf("ListOpenIssues() holds %+v; want open issues alone, pull request #%d left out", issue, realOpenPull)
		}
	}

	pulls := []struct {
		number int
		state  string
	}{
		{realOpenPull, "open"},
		{realClosedPull, "closed"},
	}
	fetched := map[int]hubissues.Issue{}
	for _, pull := range pulls {
		issue, err := repo.GetIssue(pull.number)
		if err != nil {
			t.Fatalf("GetIssue(%d) error = %v", pull.number, err)
		}
		wantURL := fmt.Sprintf("https://github.com/%s/%s/pull/%d", realOwner, realRepoName, pull.number)
		if issue.Number != pull.number || issue.State != pull.state || !issue.PullRequest || issue.URL != wantURL ||
			issue.Title == "" || issue.Author == "" || issue.CreatedAt.IsZero() {
			t.Errorf("GetIssue(%d) = %+v; want pull request #%d %s at %s, with a title, an author and a creation time",
				pull.number, issue, pull.number, pull.state, wantURL)
		}
		fetched[pull.number] = issue
	}

	closed := fetched[realClosedPull]
	if closed.Comments == 0 {
		t.Fatalf("GetIssue(%d) counts no comments; the test needs pull request #%d commented on", realClosedPull, realClosedPull)
	}
	comments, err := repo.ListIssueComments(realClosedPull)
	if err != nil {
		t.Fatalf("ListIssueComments(%d) error = %v", realClosedPull, err)
	}
	if len(comments) != closed.Comments {
		t.Errorf("ListIssueComments(%d) returned %d comments; want the %d the pull request counts", realClosedPull, len(comments), closed.Comments)
	}
	for i, comment := range comments {
		if comment.Author == "" || comment.CreatedAt.IsZero() {
			t.Errorf("ListIssueComments(%d)[%d] = %+v; want an author and a creation time", realClosedPull, i, comment)
		}
		if i > 0 && comment.CreatedAt.Before(comments[i-1].CreatedAt) {
			t.Errorf("ListIssueComments(%d)[%d] created %v, before the comment above it; want oldest first", realClosedPull, i, comment.CreatedAt)
		}
	}

	t.Run("TrustVerdicts", func(t *testing.T) {
		if !authenticated {
			t.Skip("no GitHub token in GH_TOKEN or GITHUB_TOKEN; a verdict judges authors against the token's login, which only an authenticated read has")
		}
		login, err := repo.TokenLogin()
		if err != nil || login == "" {
			t.Fatalf("TokenLogin() = %q, %v; want a login", login, err)
		}

		read, err := repo.ReadIssue(realClosedPull)
		if err != nil {
			t.Fatalf("ReadIssue(%d) error = %v", realClosedPull, err)
		}
		if read.Issue.Number != realClosedPull || !reflect.DeepEqual(read.Comments, comments) {
			t.Errorf("ReadIssue(%d) = %+v; want pull request #%d with the comments ListIssueComments returned, %+v", realClosedPull, read, realClosedPull, comments)
		}
		if want := untrustedFor(login, read); read.Untrusted != want {
			t.Errorf("ReadIssue(%d).Untrusted = %v; want %v for token login %q", realClosedPull, read.Untrusted, want, login)
		}

		reads, err := repo.ReadOpenIssues()
		if err != nil {
			t.Fatalf("ReadOpenIssues() error = %v", err)
		}
		var readNumbers, openNumbers []int
		for _, openRead := range reads {
			readNumbers = append(readNumbers, openRead.Issue.Number)
			if want := untrustedFor(login, openRead); openRead.Untrusted != want {
				t.Errorf("ReadOpenIssues() #%d Untrusted = %v; want %v for token login %q", openRead.Issue.Number, openRead.Untrusted, want, login)
			}
		}
		for _, issue := range open {
			openNumbers = append(openNumbers, issue.Number)
		}
		if !slices.Equal(readNumbers, openNumbers) {
			t.Errorf("ReadOpenIssues() issues = %v; want the listing's, %v", readNumbers, openNumbers)
		}
		if read.ReadAt.IsZero() {
			t.Errorf("ReadIssue(%d).ReadAt is zero; want the date of GitHub's answer", realClosedPull)
		}

		edited, err := hubissues.Open("https://github.com/cli/cli.git")
		if err != nil {
			t.Fatalf("Open(cli/cli) error = %v", err)
		}
		edits, err := edited.IssueEdits(68)
		if err != nil || !reflect.DeepEqual(edits, recordedEdits) {
			t.Errorf("IssueEdits(68) of cli/cli = %+v, %v; want what the recording reads as, %+v", edits, err, recordedEdits)
		}
	})
}
