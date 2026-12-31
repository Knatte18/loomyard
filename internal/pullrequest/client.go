// client.go holds Client, the GitHub calls on one repository's pull requests, and the API interface.

package pullrequest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/google/go-github/v75/github"

	"github.com/Knatte18/loomyard/internal/githubclient"
)

// listPageSize is the page size the list calls request, GitHub's maximum.
const listPageSize = 100

// planGatedMessagePrefix opens GitHub's message on a 403 for a feature the repository's plan lacks.
// Repository rules on a private repository under a free plan are one such feature.
const planGatedMessagePrefix = "Upgrade to GitHub"

// rulesFeatureUnavailable reports whether err is GitHub's 403 for a repository whose plan has no repository rules.
// GitHub answers it for every token, so it says nothing about the token;
// a repository without the rules feature has no rules.
func rulesFeatureUnavailable(err error) bool {
	var resp *github.ErrorResponse
	if !errors.As(err, &resp) || resp.Response == nil {
		return false
	}
	return resp.Response.StatusCode == http.StatusForbidden && strings.HasPrefix(resp.Message, planGatedMessagePrefix)
}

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

// Status is a pull request as GitHub reports it: its state, branches and commits, standing review verdicts and text.
type Status struct {
	State State
	// HeadSHA is the pull request's current head commit.
	HeadSHA string
	// Base is the name of the branch the pull request merges into.
	Base string
	// MergeCommit is the commit the merge left on Base, meaningful only for a merged pull request.
	MergeCommit string
	// Approved reports whether the standing review of a reviewer who may push to the repository approves HeadSHA.
	// It is false for a closed or merged pull request.
	Approved bool
	// ChangesRequested reports whether any reviewer's standing review requests changes.
	ChangesRequested bool
	// Draft reports whether the pull request is a draft, which GitHub refuses to merge.
	Draft bool
	// MergeableState is GitHub's mergeable_state of the pull request:
	// clean, dirty, blocked, behind, unstable, has_hooks, unknown or draft.
	MergeableState string
	// Title is the pull request's title as GitHub holds it.
	Title string
	// Body is the pull request's body as GitHub holds it, with the line endings GitHub stored.
	Body string
}

// CheckMissing is the conclusion of a required check that neither a check run nor a commit status carries at the head.
const CheckMissing = "missing"

// Check is one status check a repository's rules require, with its outcome at a head commit.
type Check struct {
	// Name is the check's name, the context a rule requires.
	Name string
	// Conclusion is the check's conclusion at the head:
	// empty while it has not finished, and CheckMissing when no check run or commit status of it exists there.
	Conclusion string
}

// Ref names a pull request.
type Ref struct {
	Number int
	URL    string
}

// RefusalKind classifies why GitHub refused a merge.
type RefusalKind string

const (
	// RefusalMethod means the repository does not allow the merge method asked for.
	RefusalMethod RefusalKind = "method"
	// RefusalPending means the base branch moved or GitHub is still computing mergeability, so a retry may succeed.
	RefusalPending RefusalKind = "pending"
	// RefusalOther covers every other refusal, such as a moved head, a missing approval, a required check or a conflict.
	// It also covers GitHub's "not mergeable" while mergeability is still being computed, which a retry can clear.
	RefusalOther RefusalKind = "other"
)

// MergeRefusal is the error of a merge GitHub refused with HTTP 405 or 409.
type MergeRefusal struct {
	// Kind classifies the refusal from GitHub's message.
	Kind RefusalKind
	// Message is GitHub's own message.
	Message string
}

// Error returns GitHub's message, prefixed with a note that GitHub refused the merge.
func (r *MergeRefusal) Error() string {
	return "pullrequest: github refused the merge: " + r.Message
}

// API is the set of GitHub calls on a run's pull request, so a test fakes GitHub behind it.
type API interface {
	// FindOpen returns the first open pull request from head into base, and false when there is none.
	FindOpen(ctx context.Context, head, base string) (Ref, bool, error)
	// Create opens a pull request from head into base.
	Create(ctx context.Context, head, base string, text Text) (Ref, error)
	// Edit sets the title and body of an open pull request.
	Edit(ctx context.Context, number int, text Text) error
	// Status reads a pull request's state, head, base, merge commit, standing reviews, title and body.
	Status(ctx context.Context, number int) (Status, error)
	// Close comments on a pull request, then closes it without merging.
	Close(ctx context.Context, number int, comment string) error
	// Reopen reopens a pull request closed without merging, so it can be merged.
	Reopen(ctx context.Context, number int) error
	// SetDraft turns an open pull request into a draft, or a draft back into one ready for review.
	SetDraft(ctx context.Context, number int, draft bool) error
	// Comment posts one comment on a pull request.
	Comment(ctx context.Context, number int, body string) error
	// Merge merges a pull request whose head is expectedHead, squashing when squash is set.
	// It returns the SHA of the merge commit GitHub made, and "" with every error.
	// A merge GitHub refuses returns a *MergeRefusal.
	Merge(ctx context.Context, number int, expectedHead string, squash bool, text Text) (string, error)
	// RequiresPullRequest reports whether a repository rule active on branch requires a pull request.
	// Such a rule makes GitHub refuse a direct push to branch.
	RequiresPullRequest(ctx context.Context, branch string) (bool, error)
	// RequiredChecks returns the status checks the repository's rules for base require, each with its conclusion at head.
	RequiredChecks(ctx context.Context, base, head string) ([]Check, error)
}

// Client reaches the pull requests of one GitHub repository through an authenticated client.
// It is safe for concurrent use.
type Client struct {
	gh    *github.Client
	owner string
	repo  string
}

var _ API = (*Client)(nil)

// Open returns the authenticated Client of the GitHub repository originURL names.
func Open(originURL string) (*Client, error) {
	owner, repo, err := githubclient.ParseOwnerRepo(originURL)
	if err != nil {
		return nil, fmt.Errorf("the origin %s is not a GitHub repository, so it has no pull requests: %w", originURL, err)
	}
	gh, err := githubclient.New()
	if err != nil {
		return nil, fmt.Errorf("github client unavailable: %w", err)
	}
	return NewWithClient(gh, owner, repo), nil
}

// NewWithClient returns the Client of owner/repo reached through gh.
func NewWithClient(gh *github.Client, owner, repo string) *Client {
	return &Client{gh: gh, owner: owner, repo: repo}
}

// FindOpen returns the first open pull request from head into base, and false when there is none.
func (c *Client) FindOpen(ctx context.Context, head, base string) (Ref, bool, error) {
	opts := &github.PullRequestListOptions{
		State:       "open",
		Head:        c.owner + ":" + head,
		Base:        base,
		ListOptions: github.ListOptions{PerPage: listPageSize},
	}
	found, _, err := c.gh.PullRequests.List(ctx, c.owner, c.repo, opts)
	if err != nil {
		return Ref{}, false, fmt.Errorf("pullrequest: list open pull requests of %s into %s: %w", head, base, err)
	}
	if len(found) == 0 {
		return Ref{}, false, nil
	}
	return Ref{Number: found[0].GetNumber(), URL: found[0].GetHTMLURL()}, true, nil
}

// Create opens a pull request from head into base with the title and body of text.
func (c *Client) Create(ctx context.Context, head, base string, text Text) (Ref, error) {
	created, _, err := c.gh.PullRequests.Create(ctx, c.owner, c.repo, &github.NewPullRequest{
		Title: &text.title,
		Head:  &head,
		Base:  &base,
		Body:  &text.body,
	})
	if err != nil {
		return Ref{}, fmt.Errorf("pullrequest: open a pull request from %s into %s: %w", head, base, err)
	}
	return Ref{Number: created.GetNumber(), URL: created.GetHTMLURL()}, nil
}

// Edit sets the title and body of a pull request to those of text.
func (c *Client) Edit(ctx context.Context, number int, text Text) error {
	_, _, err := c.gh.PullRequests.Edit(ctx, c.owner, c.repo, number, &github.PullRequest{Title: &text.title, Body: &text.body})
	if err != nil {
		return fmt.Errorf("pullrequest: edit pull request #%d: %w", number, err)
	}
	return nil
}

// Status reads a pull request's state, with merged winning over closed, its branches and commits, title and body.
// It reads the standing verdict across all its reviews.
// An approval counts only from an account that may push to the repository, and a request for changes from any account.
// Only an open pull request reads as approved.
func (c *Client) Status(ctx context.Context, number int) (Status, error) {
	pull, _, err := c.gh.PullRequests.Get(ctx, c.owner, c.repo, number)
	if err != nil {
		return Status{}, fmt.Errorf("pullrequest: read pull request #%d: %w", number, err)
	}
	status := Status{
		State:          StateOpen,
		HeadSHA:        pull.GetHead().GetSHA(),
		Base:           pull.GetBase().GetRef(),
		MergeCommit:    pull.GetMergeCommitSHA(),
		Draft:          pull.GetDraft(),
		MergeableState: pull.GetMergeableState(),
		Title:          pull.GetTitle(),
		Body:           pull.GetBody(),
	}
	switch {
	case pull.GetMerged():
		status.State = StateMerged
	case pull.GetState() == "closed":
		status.State = StateClosed
	}

	var reviews []*github.PullRequestReview
	opts := &github.ListOptions{PerPage: listPageSize}
	for {
		page, resp, err := c.gh.PullRequests.ListReviews(ctx, c.owner, c.repo, number, opts)
		if err != nil {
			return Status{}, fmt.Errorf("pullrequest: list reviews of pull request #%d: %w", number, err)
		}
		reviews = append(reviews, page...)
		if resp.NextPage == 0 {
			break
		}
		opts.Page = resp.NextPage
	}
	approvers, changesRequested := standingReviews(reviews, status.HeadSHA)
	status.ChangesRequested = changesRequested
	if status.State != StateOpen {
		return status, nil
	}
	if status.Approved, err = c.anyMayPush(ctx, approvers); err != nil {
		return Status{}, fmt.Errorf("pullrequest: read who approved pull request #%d: %w", number, err)
	}
	return status, nil
}

// anyMayPush reports whether one of the accounts logins may push to the repository.
// An account GitHub does not know may not.
func (c *Client) anyMayPush(ctx context.Context, logins []string) (bool, error) {
	for _, login := range logins {
		level, resp, err := c.gh.Repositories.GetPermissionLevel(ctx, c.owner, c.repo, login)
		if resp != nil && resp.StatusCode == http.StatusNotFound {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("read the permission of %s: %w", login, err)
		}
		// GitHub reports the maintain role as write.
		if permission := level.GetPermission(); permission == "admin" || permission == "write" {
			return true, nil
		}
	}
	return false, nil
}

// Close posts one comment on a pull request, then closes it without merging.
// A rerun after a failed close posts a second comment.
func (c *Client) Close(ctx context.Context, number int, comment string) error {
	if _, _, err := c.gh.Issues.CreateComment(ctx, c.owner, c.repo, number, &github.IssueComment{Body: &comment}); err != nil {
		return fmt.Errorf("pullrequest: comment on pull request #%d: %w", number, err)
	}
	closed := "closed"
	if _, _, err := c.gh.PullRequests.Edit(ctx, c.owner, c.repo, number, &github.PullRequest{State: &closed}); err != nil {
		return fmt.Errorf("pullrequest: comment posted on pull request #%d but closing it failed, so rerunning posts a second comment: %w", number, err)
	}
	return nil
}

// Reopen sets a closed pull request's state back to open.
func (c *Client) Reopen(ctx context.Context, number int) error {
	open := "open"
	if _, _, err := c.gh.PullRequests.Edit(ctx, c.owner, c.repo, number, &github.PullRequest{State: &open}); err != nil {
		return fmt.Errorf("pullrequest: reopen pull request #%d: %w", number, err)
	}
	return nil
}

// Comment posts body as one comment on a pull request.
func (c *Client) Comment(ctx context.Context, number int, body string) error {
	if _, _, err := c.gh.Issues.CreateComment(ctx, c.owner, c.repo, number, &github.IssueComment{Body: &body}); err != nil {
		return fmt.Errorf("pullrequest: comment on pull request #%d: %w", number, err)
	}
	return nil
}

// SetDraft converts a pull request to a draft when draft is true, and marks it ready for review when draft is false.
func (c *Client) SetDraft(ctx context.Context, number int, draft bool) error {
	pull, _, err := c.gh.PullRequests.Get(ctx, c.owner, c.repo, number)
	if err != nil {
		return fmt.Errorf("pullrequest: read pull request #%d: %w", number, err)
	}
	mutation := "markPullRequestReadyForReview"
	if draft {
		mutation = "convertPullRequestToDraft"
	}
	query := fmt.Sprintf("mutation($id: ID!) { %s(input: {pullRequestId: $id}) { clientMutationId } }", mutation)
	if err := c.graphQL(ctx, query, map[string]any{"id": pull.GetNodeID()}); err != nil {
		return fmt.Errorf("pullrequest: %s on pull request #%d: %w", mutation, number, err)
	}
	return nil
}

// graphQL runs query with variables against GitHub's GraphQL endpoint.
func (c *Client) graphQL(ctx context.Context, query string, variables map[string]any) error {
	req, err := c.gh.NewRequest(http.MethodPost, "graphql", map[string]any{"query": query, "variables": variables})
	if err != nil {
		return err
	}
	var response struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if _, err := c.gh.Do(ctx, req, &response); err != nil {
		return err
	}
	if len(response.Errors) > 0 {
		messages := make([]string, len(response.Errors))
		for i, e := range response.Errors {
			messages[i] = e.Message
		}
		return fmt.Errorf("github refused the request: %s", strings.Join(messages, "; "))
	}
	return nil
}

// RequiresPullRequest reports whether the repository rules active on branch include a pull_request rule.
// A repository whose plan has no repository rules has none, so GitHub's 403 for it reads as false.
func (c *Client) RequiresPullRequest(ctx context.Context, branch string) (bool, error) {
	opts := &github.ListOptions{PerPage: listPageSize}
	for {
		rules, resp, err := c.gh.Repositories.GetRulesForBranch(ctx, c.owner, c.repo, branch, opts)
		if rulesFeatureUnavailable(err) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("pullrequest: read the rules active on branch %s: %w", branch, err)
		}
		if rules != nil && len(rules.PullRequest) > 0 {
			return true, nil
		}
		if resp.NextPage == 0 {
			return false, nil
		}
		opts.Page = resp.NextPage
	}
}

// RequiredChecks returns a Check for each status-check context the rules active on base require, as it stands at head.
// A context's conclusion comes from the check run of that name, else from the commit status of that context.
// A pending commit status reads as unfinished, with an empty conclusion.
// A context with neither is reported as missing.
// When base requires no status checks, it returns no checks.
// A repository whose plan has no repository rules requires none, so GitHub's 403 for it reads as no checks.
func (c *Client) RequiredChecks(ctx context.Context, base, head string) ([]Check, error) {
	var contexts []string
	ruleOpts := &github.ListOptions{PerPage: listPageSize}
	for {
		rules, resp, err := c.gh.Repositories.GetRulesForBranch(ctx, c.owner, c.repo, base, ruleOpts)
		if rulesFeatureUnavailable(err) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("pullrequest: read the rules active on branch %s: %w", base, err)
		}
		if rules != nil {
			for _, rule := range rules.RequiredStatusChecks {
				for _, required := range rule.Parameters.RequiredStatusChecks {
					if !slices.Contains(contexts, required.Context) {
						contexts = append(contexts, required.Context)
					}
				}
			}
		}
		if resp.NextPage == 0 {
			break
		}
		ruleOpts.Page = resp.NextPage
	}
	if len(contexts) == 0 {
		return nil, nil
	}

	runConclusions := map[string]string{}
	runOpts := &github.ListCheckRunsOptions{ListOptions: github.ListOptions{PerPage: listPageSize}}
	for {
		runs, resp, err := c.gh.Checks.ListCheckRunsForRef(ctx, c.owner, c.repo, head, runOpts)
		if err != nil {
			return nil, fmt.Errorf("pullrequest: list the check runs at %s: %w", head, err)
		}
		for _, run := range runs.CheckRuns {
			if _, seen := runConclusions[run.GetName()]; !seen {
				runConclusions[run.GetName()] = run.GetConclusion()
			}
		}
		if resp.NextPage == 0 {
			break
		}
		runOpts.Page = resp.NextPage
	}

	statusConclusions := map[string]string{}
	statusOpts := &github.ListOptions{PerPage: listPageSize}
	for {
		combined, resp, err := c.gh.Repositories.GetCombinedStatus(ctx, c.owner, c.repo, head, statusOpts)
		if err != nil {
			return nil, fmt.Errorf("pullrequest: read the commit statuses at %s: %w", head, err)
		}
		for _, commitStatus := range combined.Statuses {
			conclusion := commitStatus.GetState()
			if conclusion == "pending" {
				conclusion = ""
			}
			if _, seen := statusConclusions[commitStatus.GetContext()]; !seen {
				statusConclusions[commitStatus.GetContext()] = conclusion
			}
		}
		if resp.NextPage == 0 {
			break
		}
		statusOpts.Page = resp.NextPage
	}

	checks := make([]Check, len(contexts))
	for i, name := range contexts {
		checks[i] = Check{Name: name, Conclusion: CheckMissing}
		if conclusion, ok := runConclusions[name]; ok {
			checks[i].Conclusion = conclusion
		} else if conclusion, ok := statusConclusions[name]; ok {
			checks[i].Conclusion = conclusion
		}
	}
	return checks, nil
}

// Merge merges a pull request whose head must equal expectedHead, squashing when squash is set.
// It uses the title of text as the commit title and its body as the commit message.
// It returns the SHA of the merge commit GitHub reports, and "" with every error.
// Only HTTP 405 and 409 are read as a refusal.
// Any other failure is returned wrapped, so it can still be judged transient or not.
func (c *Client) Merge(ctx context.Context, number int, expectedHead string, squash bool, text Text) (string, error) {
	method := "merge"
	if squash {
		method = "squash"
	}
	result, _, err := c.gh.PullRequests.Merge(ctx, c.owner, c.repo, number, text.body, &github.PullRequestOptions{
		CommitTitle: text.title,
		SHA:         expectedHead,
		MergeMethod: method,
	})
	if err == nil {
		return result.GetSHA(), nil
	}
	var ghErr *github.ErrorResponse
	if errors.As(err, &ghErr) && ghErr.Response != nil &&
		(ghErr.Response.StatusCode == http.StatusMethodNotAllowed || ghErr.Response.StatusCode == http.StatusConflict) {
		return "", &MergeRefusal{Kind: classifyRefusal(ghErr.Message), Message: strings.TrimSpace(ghErr.Message)}
	}
	return "", fmt.Errorf("pullrequest: merge pull request #%d: %w", number, err)
}

// classifyRefusal reads GitHub's refusal message as one RefusalKind.
func classifyRefusal(message string) RefusalKind {
	lower := strings.ToLower(message)
	switch {
	case strings.Contains(lower, "not allowed"):
		return RefusalMethod
	case strings.Contains(lower, "base branch was modified"), strings.Contains(lower, "mergeability"), strings.Contains(lower, "still being computed"):
		return RefusalPending
	default:
		return RefusalOther
	}
}

// standingReviews reads each reviewer's latest APPROVED, CHANGES_REQUESTED or DISMISSED review.
// It ignores COMMENTED and PENDING reviews.
// It returns the sorted logins of the reviewers whose standing review approves the commit at head.
// A review whose account is gone names no login and approves nothing.
// It reports whether any standing review requests changes.
// The reviews must be in the order GitHub lists them, oldest first, so the last one from a reviewer is its latest.
func standingReviews(reviews []*github.PullRequestReview, head string) (approvers []string, changesRequested bool) {
	standing := map[string]*github.PullRequestReview{}
	for _, review := range reviews {
		switch review.GetState() {
		case "APPROVED", "CHANGES_REQUESTED", "DISMISSED":
			standing[review.GetUser().GetLogin()] = review
		}
	}
	for login, review := range standing {
		switch review.GetState() {
		case "APPROVED":
			if login != "" && review.GetCommitID() == head {
				approvers = append(approvers, login)
			}
		case "CHANGES_REQUESTED":
			changesRequested = true
		}
	}
	slices.Sort(approvers)
	return approvers, changesRequested
}
