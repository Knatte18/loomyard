// selfreport.go holds the go-github client seam, CreateIssue, and the client setup and error handling every call shares.

// Package selfreportengine files LoomYard bugs and enhancements as GitHub issues on LoomYard's own repository.
// It files to that repository whatever hub lym runs in, and only there.
// An issue about another repository goes to that repository's own issues, never through selfreport.
// It offers CreateIssue, the name of the repository, and NewGitHubClient as a swappable factory seam for testing.
// Whether a caller may file at all is not judged here.
package selfreportengine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/go-github/v75/github"

	"github.com/Knatte18/loomyard/internal/githubclient"
	"github.com/Knatte18/loomyard/internal/logger"
)

// TargetRepo is the "owner/repo" name of LoomYard's own public GitHub repository, which every issue is filed against.
const TargetRepo = "Knatte18/loomyard"

// defaultLabel is the label applied when a caller supplies no explicit labels.
// It is unexported so that DefaultLabels is the only way to observe it.
const defaultLabel = "bug"

// callTimeout bounds each request this package makes to GitHub,
// a credential re-resolution and replay after a 401 included,
// so that a stalled connection cannot hang an autonomous lym run.
const callTimeout = 30 * time.Second

// NewGitHubClient builds an authenticated *github.Client.
// It is a package variable so that tests can swap it.
var NewGitHubClient = githubclient.New

// DefaultLabels returns the default label set, []string{"bug"}.
// Each call returns a fresh slice,
// so a caller may append to it or mutate it without changing the default the next caller sees.
func DefaultLabels() []string {
	return []string{defaultLabel}
}

// CreateIssue files a GitHub issue with the given title, optional body, and labels.
// It returns the issue's HTML URL and issue number on success.
// A failure to resolve a token matches errors.Is(err, githubclient.ErrTokenUnresolvable).
// A network failure carries no *github.ErrorResponse; an API rejection carries one.
func CreateIssue(title string, body *string, labels []string) (url string, number int, err error) {
	client, owner, repo, err := repoClient()
	if err != nil {
		return "", 0, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()

	req := &github.IssueRequest{Title: &title}
	if body != nil {
		req.Body = body
	}
	if len(labels) > 0 {
		req.Labels = &labels
	}

	issue, _, createErr := client.Issues.Create(ctx, owner, repo, req)
	if createErr != nil {
		return "", 0, classifyCallError("create issue", "github issue create failed", owner, repo, createErr)
	}

	return issue.GetHTMLURL(), issue.GetNumber(), nil
}

// repoClient returns an authenticated client and the owner and repo halves of TargetRepo.
func repoClient() (client *github.Client, owner, repo string, err error) {
	client, err = NewGitHubClient()
	if err != nil {
		// A factory failure is the same operator-facing case as an unresolvable token.
		// There is no authenticated client to attempt the request with,
		// and going on without one would risk a nil-client panic.
		logger.Warn("selfreportengine: github call failed", "action", "new github client", "cause", err)
		return nil, "", "", fmt.Errorf("github client unavailable: %w", err)
	}

	owner, repo, ok := strings.Cut(TargetRepo, "/")
	if !ok {
		// Unreachable given TargetRepo's fixed "owner/repo" literal.
		// The guard stays so that a future edit to the constant fails loudly rather than silently calling a malformed repo path.
		return nil, "", "", fmt.Errorf("selfreportengine: TargetRepo %q is not \"owner/repo\" shaped", TargetRepo)
	}
	return client, owner, repo, nil
}

// classifyCallError logs a failed GitHub call and returns its operator-facing error.
// action is the log's action field and apiFailure the prefix of an API rejection's message.
func classifyCallError(action, apiFailure, owner, repo string, callErr error) error {
	// One Warn covers all three returns below.
	// They share the action, owner and repo context, and only the cause differs.
	logger.Warn("selfreportengine: github call failed", "action", action, "owner", owner, "repo", repo, "cause", callErr)

	// An unresolvable token surfaces distinctly from a network problem.
	// The operator then knows to fix credentials rather than investigate connectivity.
	if errors.Is(callErr, githubclient.ErrTokenUnresolvable) {
		return fmt.Errorf("github token not resolvable: %w", callErr)
	}

	// A non-2xx GitHub response decodes into *github.ErrorResponse.
	var ghErr *github.ErrorResponse
	if errors.As(callErr, &ghErr) {
		return fmt.Errorf("%s: %s", apiFailure, strings.TrimSpace(ghErr.Message))
	}

	return fmt.Errorf("failed to reach GitHub: %w", callErr)
}
