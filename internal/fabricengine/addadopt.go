// addadopt.go holds the pre-flight reads Add makes when it adopts an existing local warp branch.
// It refuses a branch another worktree holds and finds out whether the branch is the warp's default.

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

// findAdoptLocalCheckedOut returns the worktree that holds warpBranch.
// When none holds it, it returns the records worktree that holds weftBranch.
// It returns nil when no worktree holds either, which lets the adoption go on.
// weftExists is whether weftBranch exists locally; a branch that does not has no worktree holding it.
// reusedWeft is the records worktree path the add reuses, or empty;
// that worktree does not count as another records worktree holding the branch.
// It reads and mutates nothing.
func findAdoptLocalCheckedOut(l *lymcwd.Location, warpBranch, weftBranch string, weftExists bool, reusedWeft string) (*fabriccore.AdoptCheckedOut, error) {
	warpEntries, err := List(l.AnchorPath())
	if err != nil {
		return nil, err
	}
	held := fabriccore.FindAdoptCheckedOut(warpEntries, nil, warpBranch, weftBranch)
	// The records worktrees are listed only when the code side holds no answer.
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

// warpDefaultBranch returns the branch origin's HEAD points at.
// It reads the local remote-tracking HEAD ref and falls back to origin when that ref is unset.
// Under SkipGit or SkipPush no origin is consulted, so an unset ref reports no default branch ("").
// repo is the handle on the warp checkout whose origin is read.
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
