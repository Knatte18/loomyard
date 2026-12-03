// orphan.go names the machine-local first-sight record of orphan pairs and reads when a pair last committed.
// The dobby tears an orphan pair down once it has gone idle for its grace.

package fabricengine

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// PairLastCommit returns the newer commit time of the tips checked out in the pair's code and records worktrees.
// A worktree that is not there counts no commit, so a pair with neither reads the zero time.
func PairLastCommit(pair *lymcwd.Location) (time.Time, error) {
	var commitTimes []time.Time
	reader := newSnapshotReader(pair.HubPath, nil)
	for _, dir := range []string{pair.WorktreePath(), RecordsWorktree(pair)} {
		if !pathPresent(dir) {
			continue
		}
		repo := reader.repo(dir)
		tip, err := repo.CurrentSHA()
		if err != nil {
			return time.Time{}, fmt.Errorf("fabricengine: read the tip checked out at %s: %w", dir, err)
		}
		commits, err := repo.Log(tip, gitrepo.LogQuery{Limit: 1})
		if err != nil {
			return time.Time{}, fmt.Errorf("fabricengine: read the tip commit at %s: %w", dir, err)
		}
		if len(commits) > 0 {
			commitTimes = append(commitTimes, commits[0].Committed)
		}
	}
	return fabriccore.NewestCommitTime(commitTimes), nil
}
