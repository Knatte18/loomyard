// landingqueuerun.go names a run in its landing queue entry.

package loomcli

import (
	"cmp"

	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// queueRunID returns the seam that names the run of the worktree l in its landing queue entry.
// The name is the time the run was seeded, which a later run in a worktree of the same name does not share.
// A run whose seed holds no time is named by its worktree.
func queueRunID(l *lymcwd.Location) func() (string, error) {
	return func() (string, error) {
		seed, _, err := shedrun.ReadSeed(l, shedrun.SelfRunID)
		if err != nil {
			return "", err
		}
		return cmp.Or(seed.StartedAt, shedrun.ResolveRunID(l, shedrun.SelfRunID)), nil
	}
}
