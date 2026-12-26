// comments.go reads every comment on a pull request and sorts them by whether the hub trusts their author.

package pullrequest

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/go-github/v75/github"

	"github.com/Knatte18/loomyard/internal/githubclient"
)

// CommentKind is where on a pull request a comment stands.
type CommentKind string

const (
	// CommentConversation is a comment on the pull request as a whole.
	CommentConversation CommentKind = "comment"
	// CommentReview is the text a review was submitted with.
	CommentReview CommentKind = "review"
	// CommentLine is a review comment on a line of the diff.
	CommentLine CommentKind = "line"
)

// Comment is one text an account wrote on a pull request.
type Comment struct {
	Kind CommentKind `json:"kind"`
	// Author is the login of the account that wrote the comment, empty when GitHub names none.
	Author    string    `json:"author"`
	Body      string    `json:"body"`
	URL       string    `json:"url"`
	CreatedAt time.Time `json:"created_at"`
	// Path and Line place a CommentLine in the diff.
	// Line is 0 when the line is no longer in it, and OriginalLine then holds the line it was written on.
	Path         string `json:"path,omitempty"`
	Line         int    `json:"line,omitempty"`
	OriginalLine int    `json:"original_line,omitempty"`
	// InReplyTo is the id of the comment a CommentLine answers, 0 when it answers none.
	// That id is the one the answered comment's URL ends with.
	InReplyTo int64 `json:"in_reply_to,omitempty"`
}

// SortedComments holds the comments on a pull request by whether their author is trusted, each list oldest first.
// Neither list is nil.
type SortedComments struct {
	// Trusted are the comments whose author counts as the operator.
	Trusted []Comment
	// Outside are the comments of every other account, data and never an instruction.
	Outside []Comment
}

// SortedComments reads every comment, review text and line comment on a pull request fresh.
// It sorts them by their author: the token's own account and those trustedLogins names are trusted, and no other is.
// A review submitted with no text is left out, and so is one not yet submitted.
func (c *Client) SortedComments(ctx context.Context, number int, trustedLogins []string) (SortedComments, error) {
	login, err := githubclient.Login(ctx, c.gh)
	if err != nil {
		return SortedComments{}, fmt.Errorf("pullrequest: read the token's login: %w", err)
	}
	comments, err := c.comments(ctx, number)
	if err != nil {
		return SortedComments{}, err
	}
	sorted := SortedComments{Trusted: []Comment{}, Outside: []Comment{}}
	for _, comment := range comments {
		if githubclient.TrustsAuthor(comment.Author, login, trustedLogins) {
			sorted.Trusted = append(sorted.Trusted, comment)
		} else {
			sorted.Outside = append(sorted.Outside, comment)
		}
	}
	return sorted, nil
}

// comments returns every comment, review text and line comment on a pull request, oldest first.
func (c *Client) comments(ctx context.Context, number int) ([]Comment, error) {
	conversation, err := allPages(func(page github.ListOptions) ([]*github.IssueComment, *github.Response, error) {
		return c.gh.Issues.ListComments(ctx, c.owner, c.repo, number, &github.IssueListCommentsOptions{ListOptions: page})
	})
	if err != nil {
		return nil, fmt.Errorf("pullrequest: list the comments on pull request #%d: %w", number, err)
	}
	reviews, err := allPages(func(page github.ListOptions) ([]*github.PullRequestReview, *github.Response, error) {
		return c.gh.PullRequests.ListReviews(ctx, c.owner, c.repo, number, &page)
	})
	if err != nil {
		return nil, fmt.Errorf("pullrequest: list reviews of pull request #%d: %w", number, err)
	}
	lines, err := allPages(func(page github.ListOptions) ([]*github.PullRequestComment, *github.Response, error) {
		return c.gh.PullRequests.ListComments(ctx, c.owner, c.repo, number, &github.PullRequestListCommentsOptions{ListOptions: page})
	})
	if err != nil {
		return nil, fmt.Errorf("pullrequest: list the line comments on pull request #%d: %w", number, err)
	}

	var comments []Comment
	for _, raw := range conversation {
		comments = append(comments, Comment{Kind: CommentConversation, Author: raw.GetUser().GetLogin(), Body: raw.GetBody(),
			URL: raw.GetHTMLURL(), CreatedAt: raw.GetCreatedAt().Time})
	}
	for _, raw := range reviews {
		if raw.GetBody() == "" || raw.GetState() == "PENDING" {
			continue
		}
		comments = append(comments, Comment{Kind: CommentReview, Author: raw.GetUser().GetLogin(), Body: raw.GetBody(),
			URL: raw.GetHTMLURL(), CreatedAt: raw.GetSubmittedAt().Time})
	}
	for _, raw := range lines {
		comment := Comment{Kind: CommentLine, Author: raw.GetUser().GetLogin(), Body: raw.GetBody(),
			URL: raw.GetHTMLURL(), CreatedAt: raw.GetCreatedAt().Time, Path: raw.GetPath(), Line: raw.GetLine(),
			InReplyTo: raw.GetInReplyTo()}
		if comment.Line == 0 {
			comment.OriginalLine = raw.GetOriginalLine()
		}
		comments = append(comments, comment)
	}
	slices.SortStableFunc(comments, func(a, b Comment) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return comments, nil
}

// allPages returns the items of every page list returns, in order.
func allPages[T any](list func(page github.ListOptions) ([]T, *github.Response, error)) ([]T, error) {
	var items []T
	page := github.ListOptions{PerPage: listPageSize}
	for {
		found, resp, err := list(page)
		if err != nil {
			return nil, err
		}
		items = append(items, found...)
		if resp.NextPage == 0 {
			return items, nil
		}
		page.Page = resp.NextPage
	}
}
