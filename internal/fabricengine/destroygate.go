// destroygate.go holds the ownership and branch resolvers the destructive gate reads, none of which changes anything.

package fabricengine

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// resolvePathOwnership reports whether target satisfies own.
// Every predicate answers false when an enumeration fails, the conservative direction.
func resolvePathOwnership(own pathOwnership, target string) (ok bool, reason string) {
	return fabriccore.PathOwnership(readPathOwnershipFacts(own, target))
}

// readPathOwnershipFacts reads what own's kind asks about target, stopping at the first read that settles a refusal.
func readPathOwnershipFacts(own pathOwnership, target string) fabriccore.PathOwnershipFacts {
	facts := fabriccore.PathOwnershipFacts{Target: target, RepoDir: own.repoDir, Root: own.root}
	switch own.kind {
	case pathOwnershipRegisteredLinkedWorktree:
		facts.Proof = fabriccore.PathProofLinkedWorktree
		facts.LinkedWorktree = isRegisteredLinkedWorktreeIn(own.repoDir, target)

	case pathOwnershipWarpCheckout:
		facts.Proof = fabriccore.PathProofCodeWorktree
		facts.Worktree = isAnyWorktreeOf(own.repoDir, target)

	case pathOwnershipPairWarpCheckout:
		facts.Proof = fabriccore.PathProofPairCodeWorktree
		facts.ParentBranch, facts.RecordsDir = own.parentBranch, own.weftDir
		facts.LinkedWorktree = isRegisteredLinkedWorktreeIn(own.repoDir, target)
		if !facts.LinkedWorktree {
			break
		}
		facts.CodeBranch, facts.CodeBranchErr = own.repo.CurrentBranch()
		if facts.CodeBranchErr != nil {
			break
		}
		if ok, _ := resolvePairWarpBranch(facts.CodeBranch, own.parentBranch, facts.CodeBranch); ok {
			facts.RecordsBranch, facts.RecordsBranchErr = own.weftRepo.CurrentBranch()
		}

	case pathOwnershipBoardWorktree:
		facts.Proof = fabriccore.PathProofBoardWorktree
		facts.BoardWorktree = isHubBoardWorktree(target)

	case pathOwnershipMovePathspecs:
		facts.Proof = fabriccore.PathProofMovePathspecs
		facts.Pathspecs = own.pathspecs
		facts.Rel, facts.RelErr = slashRel(own.root, target)

	case pathOwnershipUntrackedTrackedAt:
		facts.Proof = fabriccore.PathProofUntrackedTrackedAt
		facts.Commit = own.sha
		facts.Rel, facts.RelErr = slashRel(own.root, target)
		if facts.RelErr != nil {
			break
		}
		facts.Tracked, facts.TrackedErr = pathTracked(own.repo, own.root, facts.Rel)
		if facts.TrackedErr == nil && !facts.Tracked {
			_, facts.AtCommitErr = own.repo.FileAtRevision(own.sha, facts.Rel)
		}

	case pathOwnershipIgnoredLeftover:
		facts.Proof = fabriccore.PathProofIgnoredLeftover
		facts.ListedIgnored = containsCleanPath(own.ignored, target)
		if !facts.ListedIgnored {
			break
		}
		facts.Rel, facts.RelErr = slashRel(own.root, target)
		if facts.RelErr == nil {
			facts.Tracked, facts.TrackedErr = pathTracked(own.repo, own.root, facts.Rel)
		}

	case pathOwnershipHubScratch:
		facts.Proof = fabriccore.PathProofHubScratch
		// The base name is read off the resolved root, so a link standing where the scratch directory belongs refuses.
		facts.ResolvedRootBase = filepath.Base(resolveAncestorSymlinks(own.root))
		facts.ScratchDirName = lymdirs.DotLymDirName
		if facts.ResolvedRootBase == facts.ScratchDirName {
			facts.AtOrBelowRoot = pathAtOrBelow(own.root, target)
		}

	case pathOwnershipFabricHub:
		facts.Proof = fabriccore.PathProofHub
		facts.LooksLikeHub = looksLikeHub(target)

	case pathOwnershipFreshlyCreatedPath:
		facts.Proof = fabriccore.PathProofCreatedPath
		facts.CreatedPath, facts.CreatedIsWorktree = own.tok.path, own.tok.worktree

	case pathOwnershipFreshlyCreatedWorktree:
		facts.Proof = fabriccore.PathProofCreatedWorktree
		facts.CreatedPath, facts.CreatedIsWorktree = own.tok.path, own.tok.worktree

	case pathOwnershipWiredJunction:
		facts.Proof = fabriccore.PathProofWiredJunction
		facts.ExpectedTarget = own.expectedTarget
		readWiredLinkFacts(&facts, own.wiredLinks)
		if facts.IsLink {
			// RawTarget compares the one hop a wiring call recorded.
			// PointsTo resolves the whole chain, which fails when a later segment is gone and walks past symlinked targets.
			facts.RawTarget, facts.RawTargetErr = fslink.RawTarget(target)
		}

	case pathOwnershipDriftedWiredJunction:
		facts.Proof = fabriccore.PathProofDriftedJunction
		readWiredLinkFacts(&facts, own.wiredLinks)
	}
	return facts
}

// readWiredLinkFacts reads whether the facts' target is a wired junction path and a link.
func readWiredLinkFacts(facts *fabriccore.PathOwnershipFacts, wiredLinks []string) {
	facts.Wired = containsCleanPath(wiredLinks, facts.Target)
	if !facts.Wired {
		return
	}
	isLink, err := fslink.IsLink(facts.Target)
	facts.IsLink = err == nil && isLink
}

// slashRel returns target relative to root, slash-separated.
func slashRel(root, target string) (string, error) {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(target))
	return filepath.ToSlash(rel), err
}

// isHubBoardWorktree reports whether target is the board worktree of a weft repo in its hub.
// An unreadable hub directory answers false.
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
// An unenumerable repo answers false.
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
// Both paths are resolved first, because this ownership kind has no record to cross-check against:
// a symlink planted in an intermediate component must not let a target outside root compare as inside it.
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

func containsCleanPath(paths []string, target string) bool {
	cleanTarget := filepath.Clean(target)
	for _, p := range paths {
		if filepath.Clean(p) == cleanTarget {
			return true
		}
	}
	return false
}

func resolveBranchOwnership(own branchOwnership, branch string) (ok bool, reason string) {
	switch own.kind {
	case branchOwnershipManaged:
		return resolveManagedBranch(own.reads, own.location, branch)
	case branchOwnershipPairWarp:
		return resolvePairWarpBranch(own.warpBranch, own.parentBranch, branch)
	case branchOwnershipPairWeft:
		return resolvePairWeftBranch(own.reads, own.location, own.warpBranch, branch)
	case branchOwnershipCreatedBranch:
		return fabriccore.BranchOwnership(fabriccore.BranchOwnershipFacts{Proof: fabriccore.BranchProofCreated, Branch: branch, CreatedBranch: own.createdBranch})
	default:
		return fabriccore.BranchOwnership(fabriccore.BranchOwnershipFacts{Branch: branch})
	}
}

func resolvePairWarpBranch(warpBranch, parentBranch, branch string) (bool, string) {
	return fabriccore.BranchOwnership(fabriccore.BranchOwnershipFacts{
		Proof: fabriccore.BranchProofPairCode, Branch: branch, CodeBranch: warpBranch, ParentBranch: parentBranch,
	})
}

// resolvePairWeftBranch asks the name checks first, so a mismatched name refuses without spawning git.
func resolvePairWeftBranch(reader *snapshotReader, l *lymcwd.Location, warpBranch, branch string) (bool, string) {
	facts := fabriccore.BranchOwnershipFacts{Proof: fabriccore.BranchProofPairRecords, Branch: branch, CodeBranch: warpBranch}
	if ok, reason := fabriccore.BranchOwnership(facts); !ok {
		return false, reason
	}
	facts.PrimaryBranch, facts.PrimaryErr = primaryWeftBranch(reader, l)
	return fabriccore.BranchOwnership(facts)
}

// resolveManagedBranch reports whether branch may be deleted as a fabric-managed weft branch.
func resolveManagedBranch(reader *snapshotReader, l *lymcwd.Location, branch string) (bool, string) {
	facts := fabriccore.BranchOwnershipFacts{Proof: fabriccore.BranchProofManaged, Branch: branch}
	if ok, reason := fabriccore.BranchOwnership(facts); !ok {
		return false, reason
	}
	facts.PrimaryBranch, facts.PrimaryErr = primaryWeftBranch(reader, l)
	if ok, reason := fabriccore.BranchOwnership(facts); !ok {
		return false, reason
	}
	facts.Branches, facts.BranchesErr = listWeftBranches(reader, l)
	return fabriccore.BranchOwnership(facts)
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
