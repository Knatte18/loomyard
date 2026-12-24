// destroygate.go holds the ownership and branch resolvers for destructive actions, none of which changes anything.

package fabricengine

import (
	"fmt"
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// resolvePathOwnership reports whether target satisfies own, with a reason when it does not.
func resolvePathOwnership(own pathOwnership, target string) (ok bool, reason string) {
	switch own.kind {
	case pathOwnershipRegisteredLinkedWorktree:
		if !isRegisteredLinkedWorktreeIn(own.repoDir, target) {
			return false, fmt.Sprintf("%s is not a registered linked worktree of %s", target, own.repoDir)
		}
		return true, ""

	case pathOwnershipWarpCheckout:
		if !isAnyWorktreeOf(own.repoDir, target) {
			return false, fmt.Sprintf("%s is not a worktree of the warp repo at %s", target, own.repoDir)
		}
		return true, ""

	case pathOwnershipPairWarpCheckout:
		return resolvePairWarpCheckout(own, target)

	case pathOwnershipBoardWorktree:
		if !isHubBoardWorktree(target) {
			return false, fmt.Sprintf("%s is not the %s worktree of a weft repo in its hub", target, fabriclayout.BoltDirName)
		}
		return true, ""

	case pathOwnershipMovePathspecs:
		rel, err := filepath.Rel(filepath.Clean(own.root), filepath.Clean(target))
		if err != nil {
			return false, fmt.Sprintf("relate %s to the weft worktree %s: %v", target, own.root, err)
		}
		rel = filepath.ToSlash(rel)
		for _, spec := range own.pathspecs {
			spec = pathpkg.Clean(spec)
			if rel == spec || strings.HasPrefix(rel, spec+"/") {
				return true, ""
			}
		}
		return false, fmt.Sprintf("%s lies under none of the paths the anchor move rewrites", target)

	case pathOwnershipUntrackedTrackedAt:
		rel, err := filepath.Rel(filepath.Clean(own.root), filepath.Clean(target))
		if err != nil {
			return false, fmt.Sprintf("relate %s to the worktree %s: %v", target, own.root, err)
		}
		rel = filepath.ToSlash(rel)
		tracked, err := pathTracked(own.repo, own.root, rel)
		if err != nil {
			return false, err.Error()
		}
		if tracked {
			return false, fmt.Sprintf("%s is tracked in %s", target, own.root)
		}
		if _, err := own.repo.FileAtRevision(own.sha, rel); err != nil {
			return false, fmt.Sprintf("%s is not tracked at %s: %v", rel, own.sha, err)
		}
		return true, ""

	case pathOwnershipIgnoredLeftover:
		if !containsCleanPath(own.ignored, target) {
			return false, fmt.Sprintf("%s is not a path git reported ignored", target)
		}
		rel, err := filepath.Rel(filepath.Clean(own.root), filepath.Clean(target))
		if err != nil {
			return false, fmt.Sprintf("relate %s to the worktree %s: %v", target, own.root, err)
		}
		tracked, err := pathTracked(own.repo, own.root, filepath.ToSlash(rel))
		if err != nil {
			return false, err.Error()
		}
		if tracked {
			return false, fmt.Sprintf("%s is tracked in %s", target, own.root)
		}
		return true, ""

	case pathOwnershipHubScratch:
		// The base-name test runs against the resolved root, so a link standing where the scratch directory belongs refuses.
		resolvedRoot := resolveAncestorSymlinks(own.root)
		if base := filepath.Base(resolvedRoot); base != lymdirs.DotLymDirName {
			return false, fmt.Sprintf("%s is not a hub scratch directory", own.root)
		}
		if !pathAtOrBelow(own.root, target) {
			return false, fmt.Sprintf("%s does not resolve at or below the hub scratch directory %s", target, own.root)
		}
		return true, ""

	case pathOwnershipFabricHub:
		if !looksLikeHub(target) {
			return false, fmt.Sprintf("%s does not look like a fabric hub (no %s entry and no weft sibling)", target, fabriclayout.BoltDirName)
		}
		return true, ""

	case pathOwnershipFreshlyCreatedPath:
		if own.tok.worktree || filepath.Clean(target) != own.tok.path {
			return false, "target does not match a token createExclusiveDir minted for it"
		}
		return true, ""

	case pathOwnershipFreshlyCreatedWorktree:
		if !own.tok.worktree || filepath.Clean(target) != own.tok.path {
			return false, "target does not match a token createGitWorktree minted for it"
		}
		return true, ""

	case pathOwnershipWiredJunction:
		if !containsCleanPath(own.wiredLinks, target) {
			return false, fmt.Sprintf("%s is not one of fabric's wired junction paths", target)
		}
		isLink, err := fslink.IsLink(target)
		if err != nil || !isLink {
			return false, fmt.Sprintf("%s is not a link", target)
		}
		// Compare only the one hop a wiring call recorded.
		// Resolving the whole chain fails when a later segment is gone, and walks past symlinked targets.
		rawTarget, err := fslink.RawTarget(target)
		if err != nil {
			return false, fmt.Sprintf("read link target of %s: %v", target, err)
		}
		if filepath.Clean(rawTarget) != filepath.Clean(own.expectedTarget) {
			return false, fmt.Sprintf("%s points to %s, not the expected %s", target, rawTarget, own.expectedTarget)
		}
		return true, ""

	case pathOwnershipDriftedWiredJunction:
		if !containsCleanPath(own.wiredLinks, target) {
			return false, fmt.Sprintf("%s is not one of fabric's wired junction paths", target)
		}
		isLink, err := fslink.IsLink(target)
		if err != nil || !isLink {
			return false, fmt.Sprintf("%s is not a link", target)
		}
		return true, ""

	default:
		return false, "no ownership kind declared"
	}
}

// resolvePairWarpCheckout reports whether target is the pair's own warp checkout, with a reason when it is not.
func resolvePairWarpCheckout(own pathOwnership, target string) (bool, string) {
	if !isRegisteredLinkedWorktreeIn(own.repoDir, target) {
		return false, fmt.Sprintf("%s is not a registered linked worktree of %s", target, own.repoDir)
	}
	branch, err := own.repo.CurrentBranch()
	if err != nil {
		return false, fmt.Sprintf("cannot read the branch checked out at %s: %v", target, err)
	}
	if ok, reason := resolvePairWarpBranch(branch, own.parentBranch, branch); !ok {
		return false, reason
	}
	weftBranch, err := own.weftRepo.CurrentBranch()
	if err != nil {
		return false, fmt.Sprintf("cannot read the branch checked out at the pair's weft %s: %v", own.weftDir, err)
	}
	if weftBranch != fabriclayout.RecordsBranchName(branch) {
		return false, fmt.Sprintf("the pair's weft %s has %q checked out, not %q, so %s is not the pair's own warp branch", own.weftDir, weftBranch, fabriclayout.RecordsBranchName(branch), branch)
	}
	return true, ""
}

// isHubBoardWorktree reports whether target is the board worktree of a weft repo in its hub.
func isHubBoardWorktree(target string) bool {
	if filepath.Base(target) != fabriclayout.BoltDirName {
		return false
	}
	hub := filepath.Dir(target)
	entries, err := os.ReadDir(hub)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if _, ok := fabriclayout.WeftWarpSlug(entry.Name()); !ok {
			continue
		}
		if isRegisteredLinkedWorktreeIn(filepath.Join(hub, entry.Name()), target) {
			return true
		}
	}
	return false
}

// isAnyWorktreeOf reports whether target is any worktree of the repo at repoDir, the main entry included.
func isAnyWorktreeOf(repoDir, target string) bool {
	entries, err := List(repoDir)
	if err != nil {
		return false
	}
	cleanTarget := filepath.Clean(target)
	for _, entry := range entries {
		if filepath.Clean(filepath.FromSlash(entry.Path)) == cleanTarget {
			return true
		}
	}
	return false
}

// pathAtOrBelow reports whether target resolves at or below root.
// A symlink planted in an intermediate component must not let a target outside root compare as inside it,
// since there is no record to cross-check the target against.
func pathAtOrBelow(root, target string) bool {
	rel, err := filepath.Rel(resolveAncestorSymlinks(root), containmentPath(target))
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// containsCleanPath reports whether paths holds target, comparing both in their cleaned form.
func containsCleanPath(paths []string, target string) bool {
	cleanTarget := filepath.Clean(target)
	for _, p := range paths {
		if filepath.Clean(p) == cleanTarget {
			return true
		}
	}
	return false
}

// resolveBranchOwnership reports whether branch may be deleted under own, with a reason when it may not.
func resolveBranchOwnership(own branchOwnership, branch string) (ok bool, reason string) {
	switch own.kind {
	case branchOwnershipManaged:
		return resolveManagedBranch(own.reads, own.location, branch)
	case branchOwnershipPairWarp:
		return resolvePairWarpBranch(own.warpBranch, own.parentBranch, branch)
	case branchOwnershipPairWeft:
		return resolvePairWeftBranch(own.reads, own.location, own.warpBranch, branch)
	case branchOwnershipCreatedBranch:
		if own.createdBranch == "" || branch != own.createdBranch {
			return false, fmt.Sprintf("%s is not the branch this call created (%q)", branch, own.createdBranch)
		}
		return true, ""
	default:
		return false, "no ownership kind declared"
	}
}

// resolvePairWarpBranch reports whether branch may be deleted as the pair's own warp branch warpBranch,
// with a reason when it may not.
// It may not when it is parentBranch, the branch the pair lands on; an empty parentBranch names none.
func resolvePairWarpBranch(warpBranch, parentBranch, branch string) (bool, string) {
	if warpBranch == "" || branch != warpBranch {
		return false, fmt.Sprintf("%s is not the pair's own warp branch %q", branch, warpBranch)
	}
	if parentBranch != "" && warpBranch == parentBranch {
		return false, fmt.Sprintf("%s is the branch the pair lands on", branch)
	}
	return true, ""
}

// resolvePairWeftBranch reports whether branch may be deleted as the pair's own weft branch for warpBranch,
// with a reason when it may not.
func resolvePairWeftBranch(reader *snapshotReader, l *lymcwd.Location, warpBranch, branch string) (bool, string) {
	if warpBranch == "" || branch != fabriclayout.RecordsBranchName(warpBranch) {
		return false, fmt.Sprintf("%s is not the pair's own weft branch for %q", branch, warpBranch)
	}
	if _, ok := fabriclayout.WeftWarpSlug(branch); !ok {
		return false, fmt.Sprintf("%s is not a name fabric's own scheme constructs", branch)
	}
	primary, err := primaryWeftBranch(reader, l)
	if err != nil {
		return false, fmt.Sprintf("cannot determine the repo's primary weft branch: %v", err)
	}
	if branch == primary {
		return false, fmt.Sprintf("%s is the repo's primary weft branch", branch)
	}
	return true, ""
}

// resolveManagedBranch reports whether branch may be deleted as a fabric-managed weft branch,
// with a reason when it may not.
func resolveManagedBranch(reader *snapshotReader, l *lymcwd.Location, branch string) (bool, string) {
	if _, weftManaged := fabriclayout.WeftWarpSlug(branch); !weftManaged {
		return false, fmt.Sprintf("%s is not a name fabric's own scheme constructs", branch)
	}

	primary, err := primaryWeftBranch(reader, l)
	if err != nil {
		return false, fmt.Sprintf("cannot determine the repo's primary weft branch: %v", err)
	}
	if branch == primary {
		return false, fmt.Sprintf("%s is the repo's primary weft branch", branch)
	}

	branches, err := listWeftBranches(reader, l)
	if err != nil {
		return false, fmt.Sprintf("cannot enumerate weft branches: %v", err)
	}
	for _, b := range branches {
		if b.Name == branch && b.WorktreePath != "" {
			return false, fmt.Sprintf("%s is checked out at %s", branch, b.WorktreePath)
		}
	}
	return true, ""
}

// describeCommits renders each commit as an indented `<short sha> <subject>` line.
// It renders the bare SHA when the log cannot be read.
func (f *Fabric) describeCommits(shas []string) string {
	lines := shas
	if subjects, err := f.code.CommitSubjects(shas); err == nil && len(subjects) == len(shas) {
		lines = make([]string, len(subjects))
		for i, commit := range subjects {
			lines[i] = commit.ShortSHA + " " + commit.Subject
		}
	}
	return "  " + strings.Join(lines, "\n  ")
}
