// removal.go picks how a pair is removed, with its origin steps or locally.
// It keeps the removal of a pair over another author's branch off origin.

package pairteardown

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// removeThrough removes the pair req names from prime's hub through topology,
// locally or with its origin steps, as req says.
func removeThrough(topology *fabricengine.Topology, prime *lymcwd.Location, req Request) (fabriclayout.RemoveResult, error) {
	switch {
	case req.Local:
		return topology.RemoveLocal(prime, req.Slug, req.Force)
	case req.Remote && req.DiscardTaskBranch:
		return topology.RemoveDiscardingTaskBranch(prime, req.Slug, req.Force, req.Rerun)
	}
	return topology.Remove(prime, req.Slug, req.Force, req.Remote, req.Rerun)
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
// A forced removal of a review pair keeps its uncommitted paths the same way, since no archive on origin holds them.
func (t *Teardown) removalOf(req Request) (Request, error) {
	if t.reviewing == nil {
		return req, nil
	}
	review, err := t.reviewing(req.Slug)
	if err != nil || !review {
		return req, err
	}
	req.Local, req.Remote = true, false
	if req.Landed || req.Force {
		req.Force, req.Snapshot = true, true
	}
	return req, nil
}

// refuseLosingSubmoduleWork returns an error wrapping ErrSubmoduleWork when a submodule holds work found nowhere else.
// It judges only a removal with force that does not ask to discard such work, and returns nil for any other.
func (t *Teardown) refuseLosingSubmoduleWork(removal Request) error {
	if !removal.Force || removal.DiscardSubmoduleWork {
		return nil
	}
	return t.submoduleRefusal(removal.Slug)
}
