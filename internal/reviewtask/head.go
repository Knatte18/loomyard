// head.go reads where one pull request stands on GitHub, the branch it comes from and what its author wrote of it.

package reviewtask

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/go-github/v75/github"

	"github.com/Knatte18/loomyard/internal/githubclient"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// originRemote is the remote whose GitHub repository holds the pull requests a hub reviews.
const originRemote = "origin"

// headReadTimeout bounds the request for one pull request.
const headReadTimeout = 30 * time.Second

// State is where a pull request stands on GitHub.
type State string

const (
	// StateOpen is a pull request that is neither closed nor merged.
	StateOpen State = "open"
	// StateClosed is a pull request closed without merging.
	StateClosed State = "closed"
	// StateMerged is a merged pull request, which GitHub also lists as closed.
	StateMerged State = "merged"
)

// Head is where a pull request stands, the branch it comes from and its author's title and description.
type Head struct {
	State State
	// Branch is the name of the head branch in the repository it lives in.
	Branch string
	// FromFork reports whether the head branch lives in another repository than origin's, as a fork's does.
	// A head whose repository GitHub no longer has counts as a fork's.
	FromFork bool
	// Repository is the full name of the repository the head branch lives in, empty when GitHub no longer has it.
	Repository string
	URL        string
	Title      string
	// Description is the pull request's body, empty when its author wrote none.
	Description string
}

// HeadReader reads where one pull request stands.
type HeadReader interface {
	Head(ctx context.Context, number int) (Head, error)
}

// githubHeads reads the pull requests of one GitHub repository.
type githubHeads struct {
	gh    *github.Client
	owner string
	repo  string
}

// OriginHeads returns the reader of the pull requests of the GitHub repository behind location's origin.
// It refuses an origin that is not on GitHub and a missing GitHub token.
func OriginHeads(location *lymcwd.Location) (HeadReader, error) {
	url, err := gitrepo.New(location.WorktreePath()).RemoteURL(originRemote)
	if err != nil {
		return nil, fmt.Errorf("reviewtask: read the %s remote of %s: %w", originRemote, location.WorktreePath(), err)
	}
	owner, repo, err := githubclient.ParseOwnerRepo(url)
	if err != nil {
		return nil, fmt.Errorf("reviewtask: the origin %s is not a GitHub repository, so it has no pull requests; name the branch instead: %w", url, err)
	}
	gh, err := githubclient.New()
	if err != nil {
		return nil, fmt.Errorf("reviewtask: github client unavailable: %w", err)
	}
	return githubHeads{gh: gh, owner: owner, repo: repo}, nil
}

// Head reads the pull request number in one request.
func (g githubHeads) Head(ctx context.Context, number int) (Head, error) {
	ctx, cancel := context.WithTimeout(ctx, headReadTimeout)
	defer cancel()
	pull, _, err := g.gh.PullRequests.Get(ctx, g.owner, g.repo, number)
	if err != nil {
		return Head{}, fmt.Errorf("reviewtask: read pull request #%d of %s/%s: %w", number, g.owner, g.repo, err)
	}
	return headOf(pull, g.owner, g.repo), nil
}

// headOf returns where pull, a pull request of owner/repo, stands, with merged winning over closed.
func headOf(pull *github.PullRequest, owner, repo string) Head {
	head := pull.GetHead()
	repository := head.GetRepo().GetFullName()
	read := Head{
		State:       StateOpen,
		Branch:      head.GetRef(),
		FromFork:    !strings.EqualFold(repository, owner+"/"+repo),
		Repository:  repository,
		URL:         pull.GetHTMLURL(),
		Title:       pull.GetTitle(),
		Description: strings.TrimSpace(pull.GetBody()),
	}
	switch {
	case pull.GetMerged():
		read.State = StateMerged
	case pull.GetState() == "closed":
		read.State = StateClosed
	}
	return read
}
