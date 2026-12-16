// stands.go reads whether a review task's branch or pull request still stands.

package reviewtask

import (
	"context"
	"fmt"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// Standing reads whether what a review task reviews still stands.
type Standing struct {
	// OnOrigin reports whether origin holds the code branch.
	OnOrigin func(branch string) (bool, error)
	// Heads opens the reader of pull requests; it is called only for a branch origin no longer holds.
	Heads func() (HeadReader, error)
}

// HubStanding returns the Standing over the origin of the worktree l.
func HubStanding(l *lymcwd.Location) Standing {
	return Standing{
		OnOrigin: func(branch string) (bool, error) { return fabricengine.CodeBranchOnOrigin(l, branch) },
		Heads:    func() (HeadReader, error) { return OriginHeads(l) },
	}
}

// Stands reports whether origin holds branch or the pull request number is open; number zero names no pull request.
// A failed read is returned, so a caller keeps the review's pair on it.
func (s Standing) Stands(ctx context.Context, branch string, number int) (bool, error) {
	held, err := s.OnOrigin(branch)
	if err != nil {
		return false, fmt.Errorf("reviewtask: read whether origin holds %s: %w", branch, err)
	}
	if held || number == 0 {
		return held, nil
	}
	heads, err := s.Heads()
	if err != nil {
		return false, err
	}
	head, err := heads.Head(ctx, number)
	return head.State == StateOpen, err
}

// TaskStands reports whether what the board task slug reviews still stands, asked of the origin of l.
// A task the board no longer holds, and one that reviews no branch, stands for nothing.
func TaskStands(ctx context.Context, l *lymcwd.Location, slug string) (bool, error) {
	task, found, err := boardengine.New(boardengine.Config{Path: fabriclayout.BoardDir(l.HubPath)}).GetTask(slug)
	if err != nil {
		return false, fmt.Errorf("reviewtask: read the board entry of %s: %w", slug, err)
	}
	if !found || task.OriginBranch == "" {
		return false, nil
	}
	return HubStanding(l).Stands(ctx, task.OriginBranch, task.ReviewPullRequest)
}
