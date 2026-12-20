// landedpair.go judges whether a landed run's pair, or a halted review run's, may be torn down yet.

package beamcli

import (
	"context"
	"errors"
	"io/fs"
	"os"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/reviewtask"
)

// Reasons a landed run's pair, or a halted review run's, stays, as the dobby logs them.
const (
	landedPairTipMissing   = "origin lacks a tip of the landed pair, so it stays until a push brings it there"
	landedPairLandingOwed  = "the landed pair carries or holds a landing still owed, so it stays until that landing settles"
	reviewPairStands       = "origin still holds the branch the pair reviews, or its pull request is open, so the pair stays until neither holds"
	haltedReviewPairStands = "origin still holds the branch the halted review reviews, or its pull request is open, " +
		"so the pair stays until neither holds, or until the run is resumed or cancelled"
)

// leftoverPairStays returns why the leftover pair must not be removed yet, and "" when it may go.
// Only a landed run's pair and a halted review run's are ever kept.
func leftoverPairStays(prime *lymcwd.Location, pair dobbyengine.LeftoverPair) (string, error) {
	switch pair.Kind {
	case dobbyengine.LeftoverLanded:
		return landedPairStays(prime, pair.Slug)
	case dobbyengine.LeftoverHaltedReview:
		return haltedReviewPairStays(prime, pair.Slug)
	}
	return "", nil
}

// haltedReviewPairStays returns why the halted review run's pair of slug must not be removed yet, and "" when it may go:
// the branch or pull request it reviews still stands.
func haltedReviewPairStays(prime *lymcwd.Location, slug string) (string, error) {
	stands, err := reviewtask.TaskStands(context.Background(), prime, slug)
	if err != nil || !stands {
		return "", err
	}
	return haltedReviewPairStands, nil
}

// landedPairStays returns why the landed run's pair of slug must not be removed yet, and "" when it may go:
// the branch or pull request it reviews still stands, origin lacks one of its tips,
// or a landing it carries or holds is still owed.
// With git or pushes off no tip is read, and a pair whose task worktree is gone has none to read.
func landedPairStays(prime *lymcwd.Location, slug string) (string, error) {
	var facts landedPairFacts
	var err error
	facts.reviewStands, err = reviewtask.TaskStands(context.Background(), prime, slug)
	if err != nil {
		return "", err
	}
	if reason := landedPairReason(facts); reason != "" {
		return reason, nil
	}
	pair, err := lymcwd.NamedWorktree(prime.HubPath, slug)
	if err != nil {
		return "", err
	}
	options := fabricengine.EnvSyncOptions()
	_, err = os.Stat(pair.WorktreePath())
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return "", err
	case !options.SkipGit && !options.SkipPush:
		facts.onOrigin, err = fabricengine.TipsOnOrigin(pair)
		if err != nil {
			return "", err
		}
		facts.tipsRead = true
		if reason := landedPairReason(facts); reason != "" {
			return reason, nil
		}
	}
	facts.landingOwed, err = pairteardown.LandingStands(prime.HubPath, slug, pair)
	if err != nil {
		return "", err
	}
	return landedPairReason(facts), nil
}
