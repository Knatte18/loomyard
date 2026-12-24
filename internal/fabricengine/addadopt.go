// addadopt.go holds the pre-flight reads for adopting an existing local warp branch.

package fabricengine

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// findAdoptLocalCheckedOut returns the worktree that holds warpBranch, else the records worktree that holds weftBranch.
// It returns nil when no worktree holds either.
// reusedWeft is the records worktree path the add reuses, or empty;
// it does not count as holding the branch.
func findAdoptLocalCheckedOut(l *lymcwd.Location, warpBranch, weftBranch string, weftExists bool, reusedWeft string) (*fabriccore.AdoptCheckedOut, error) {
	warpEntries, err := List(l.AnchorPath())
	if err != nil {
		return nil, err
	}
	held := fabriccore.FindAdoptCheckedOut(warpEntries, nil, warpBranch, weftBranch)
	if held == nil && weftExists {
		weftRepoRoot, err := RecordsRepoRoot(l)
		if err != nil {
			return nil, fmt.Errorf("resolve weft repo root: %w", err)
		}
		weftEntries, err := List(weftRepoRoot)
		if err != nil {
			return nil, err
		}
		if reusedWeft != "" {
			weftEntries = slices.DeleteFunc(weftEntries, func(entry fabriclayout.WorktreeEntry) bool {
				return fabriccore.SamePath(entry.Path, reusedWeft)
			})
		}
		held = fabriccore.FindAdoptCheckedOut(nil, weftEntries, warpBranch, weftBranch)
	}
	return held, nil
}

// warpDefaultBranch returns the branch origin's HEAD points at, as the local remote-tracking HEAD ref records it.
// Origin is asked only when that ref is unset,
// and under SkipGit or SkipPush an unset ref reports no default branch ("") instead.
func warpDefaultBranch(repo *gitrepo.Repo, opts AddOptions) (string, error) {
	trackingPrefix := "refs/remotes/" + originRemoteName + "/"
	target, err := repo.SymbolicRef(trackingPrefix + "HEAD")
	if err == nil {
		return strings.TrimPrefix(target, trackingPrefix), nil
	}
	if opts.SkipGit || opts.SkipPush {
		return "", nil
	}
	return remoteDefaultBranch(repo)
}
