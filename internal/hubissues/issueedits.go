// issueedits.go reads when the texts of an issue were last edited, which only GitHub's GraphQL API tells.

package hubissues

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// Edit is the last change made to one text of an issue after it was written.
type Edit struct {
	// Text names what changed, a comment by its URL, and quotes nothing of it.
	Text string
	// At is when it changed, by GitHub's clock and in whole seconds.
	At time.Time
}

// issueEditsQuery asks for the last edit of an issue's title, body and comments, and for its last deleted comment.
const issueEditsQuery = `query($owner: String!, $name: String!, $number: Int!, $after: String) {
  repository(owner: $owner, name: $name) {
    issue(number: $number) {
      lastEditedAt
      renames: timelineItems(last: 1, itemTypes: [RENAMED_TITLE_EVENT]) { nodes { ... on RenamedTitleEvent { createdAt } } }
      deletions: timelineItems(last: 1, itemTypes: [COMMENT_DELETED_EVENT]) { nodes { ... on CommentDeletedEvent { createdAt } } }
      comments(first: 100, after: $after) { pageInfo { hasNextPage endCursor } nodes { url lastEditedAt } }
    }
  }
}`

// timelineEvents is one kind of event on an issue's timeline.
type timelineEvents struct {
	Nodes []struct {
		CreatedAt time.Time `json:"createdAt"`
	} `json:"nodes"`
}

// issueEditsPage is an issue as issueEditsQuery answers it, with one page of its comments.
// A nil time means the text was never edited.
type issueEditsPage struct {
	LastEditedAt *time.Time     `json:"lastEditedAt"`
	Renames      timelineEvents `json:"renames"`
	Deletions    timelineEvents `json:"deletions"`
	Comments     struct {
		PageInfo struct {
			HasNextPage bool   `json:"hasNextPage"`
			EndCursor   string `json:"endCursor"`
		} `json:"pageInfo"`
		Nodes []struct {
			URL          string     `json:"url"`
			LastEditedAt *time.Time `json:"lastEditedAt"`
		} `json:"nodes"`
	} `json:"comments"`
}

// IssueEdits returns the last edit of each text of the issue numbered number:
// its title, its body and its comments, oldest first, then the last deletion of a comment.
// A text never edited is left out.
func (r *Repo) IssueEdits(number int) ([]Edit, error) {
	var edits []Edit
	var after *string
	for {
		page, err := r.issueEditsPage(number, after)
		if err != nil {
			return nil, err
		}
		if after == nil {
			for _, rename := range page.Renames.Nodes {
				edits = append(edits, Edit{Text: "the title", At: rename.CreatedAt})
			}
			if page.LastEditedAt != nil {
				edits = append(edits, Edit{Text: "the issue's own text", At: *page.LastEditedAt})
			}
		}
		for _, comment := range page.Comments.Nodes {
			if comment.LastEditedAt != nil {
				edits = append(edits, Edit{Text: "the comment " + comment.URL, At: *comment.LastEditedAt})
			}
		}
		if !page.Comments.PageInfo.HasNextPage {
			for _, deletion := range page.Deletions.Nodes {
				edits = append(edits, Edit{Text: "a comment now deleted", At: deletion.CreatedAt})
			}
			return edits, nil
		}
		after = &page.Comments.PageInfo.EndCursor
	}
}

// issueEditsPage reads the edits of the issue numbered number with one page of its comments.
// The page is the one after the cursor after, or the first when after is nil.
func (r *Repo) issueEditsPage(number int, after *string) (issueEditsPage, error) {
	ctx, cancel := context.WithTimeout(context.Background(), r.perRequest)
	defer cancel()

	variables := map[string]any{"owner": r.owner, "name": r.name, "number": number, "after": after}
	req, err := r.client.NewRequest(http.MethodPost, "graphql", map[string]any{"query": issueEditsQuery, "variables": variables})
	if err != nil {
		return issueEditsPage{}, fmt.Errorf("build the read of issue #%d's edits: %w", number, err)
	}
	var answer struct {
		Data struct {
			Repository struct {
				Issue *issueEditsPage `json:"issue"`
			} `json:"repository"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if _, err := r.client.Do(ctx, req, &answer); err != nil {
		return issueEditsPage{}, r.classifyCallError("read issue edits", "github issue edit read failed", err)
	}
	var refusals []error
	for _, refusal := range answer.Errors {
		refusals = append(refusals, errors.New(refusal.Message))
	}
	if err := errors.Join(refusals...); err != nil {
		return issueEditsPage{}, fmt.Errorf("github issue edit read failed on %s: %w", r.FullName(), err)
	}
	if answer.Data.Repository.Issue == nil {
		return issueEditsPage{}, fmt.Errorf("github issue edit read failed on %s: the answer holds no issue #%d", r.FullName(), number)
	}
	return *answer.Data.Repository.Issue, nil
}
