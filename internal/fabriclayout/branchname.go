// branchname.go derives the names of a pair's two branches from each other, and names what a detached HEAD reads as.
// The derivation enforces the uniform <warp>/<warp>-weft scheme.

package fabriclayout

import "github.com/Knatte18/loomyard/internal/weftname"

// RecordsBranchName returns the weft branch name paired with warpBranch: `<branch>-weft`.
// Fabric composes weft branch names only here.
// Code outside internal/weftname must not spell the "-weft" token.
func RecordsBranchName(warpBranch string) string {
	return warpBranch + weftname.Suffix
}

// CodeBranchName returns the warp branch name paired with weftBranch.
// The bool is false unless weftBranch is the weft branch name of a non-empty warp branch.
func CodeBranchName(weftBranch string) (warpBranch string, ok bool) {
	return WeftWarpSlug(weftBranch)
}

// DetachedBranch is what a branch reading reports for a worktree on a detached HEAD.
const DetachedBranch = "HEAD"
