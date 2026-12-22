// removal.go picks how a pair is removed, with its origin steps or locally.
// It keeps the removal of a pair over another author's branch off origin.

package pairteardown

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// pairRemover removes a pair, with its origin steps or locally.
type pairRemover interface {
	Remove(l *lymcwd.Location, slug string, force, remote bool, rerun string) (fabriclayout.RemoveResult, error)
	RemoveDiscardingTaskBranch(l *lymcwd.Location, slug string, force bool, rerun string) (fabriclayout.RemoveResult, error)
	RemoveLocal(l *lymcwd.Location, slug string, force bool) (fabriclayout.RemoveResult, error)
}

// removeThrough asks remover for the removal req names.
func removeThrough(remover pairRemover, prime *lymcwd.Location, req Request) (fabriclayout.RemoveResult, error) {
	switch {
	case req.Local:
		return remover.RemoveLocal(prime, req.Slug, req.Force)
	case req.Remote && req.DiscardTaskBranch:
		return remover.RemoveDiscardingTaskBranch(prime, req.Slug, req.Force, req.Rerun)
	}
	return remover.Remove(prime, req.Slug, req.Force, req.Remote, req.Rerun)
}

// IsReview reports whether slug's pair in prime's hub stands over another author's branch.
// The pair's own origin record says so, as do a board entry that names an origin branch and the run's review record.
// The last two answer once the pair is gone, when the slug's own name could still match the author's branch.
func IsReview(prime *lymcwd.Location, slug string) (bool, error) {
	review, err := fabricengine.IsReviewPair(prime.HubPath, slug)
	if err != nil || review {
		return review, err
	}
	tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(prime.HubPath))
	if err != nil {
		return false, fmt.Errorf("pairteardown: read whether %q reviews a branch: %w", slug, err)
	}
	for _, task := range tasks {
		if task.Slug == slug && task.OriginBranch != "" {
			return true, nil
		}
	}
	reviewed, err := shedrun.ReadReviewRecord(prime, slug)
	if err != nil {
		return false, fmt.Errorf("pairteardown: read the review record of %q: %w", slug, err)
	}
	return reviewed != "", nil
}

// removalOf returns the removal req asks for, kept off origin for a review pair.
// A review pair marked Landed, which no operator is there to answer for, is removed over its uncommitted paths,
// and those are first kept under a local snapshot tag.
// A forced removal of a review pair keeps them the same way, since no archive on origin holds them.
func (t *Teardown) removalOf(req Request) (Request, error) {
	if t.reviewing == nil {
		return req, nil
	}
	review, err := t.reviewing(req.Slug)
	if err != nil || !review {
		return req, err
	}
	steps := removeSteps(removeFacts{stage: removeStageRequest, review: true, landed: req.Landed, force: req.Force})
	if slices.Contains(steps, removeLocally) {
		req.Local, req.Remote = true, false
	}
	if slices.Contains(steps, removeOverUncommitted) {
		req.Force, req.Snapshot = true, true
	}
	return req, nil
}
