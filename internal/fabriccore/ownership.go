// ownership.go holds the rules of whether a destructive action's target path or branch is its verb's to destroy.
// Each rule is answered from facts the caller read.

package fabriccore

import (
	"fmt"
	pathpkg "path"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// PathProof is the way a destructive path target is proven to be the verb's.
// The zero value is no proof, which refuses.
type PathProof int

const (
	// PathProofNone declares no proof.
	PathProofNone PathProof = iota
	// PathProofLinkedWorktree is a registered linked worktree of the repository at RepoDir.
	PathProofLinkedWorktree
	// PathProofCodeWorktree is any worktree of the code repository at RepoDir, the main entry included.
	PathProofCodeWorktree
	// PathProofPairCodeWorktree is the pair's own code checkout.
	PathProofPairCodeWorktree
	// PathProofBoardWorktree is the board worktree of a records repository in its hub.
	PathProofBoardWorktree
	// PathProofMovePathspecs is a path at or under one an anchor move rewrites.
	PathProofMovePathspecs
	// PathProofUntrackedTrackedAt is a path untracked in its worktree and tracked at a commit.
	PathProofUntrackedTrackedAt
	// PathProofIgnoredLeftover is a path git reported ignored and does not track.
	PathProofIgnoredLeftover
	// PathProofHubScratch is a path at or below a hub's scratch directory.
	PathProofHubScratch
	// PathProofHub is a path that looks like a fabric hub.
	PathProofHub
	// PathProofCreatedPath is a path this call created.
	PathProofCreatedPath
	// PathProofCreatedWorktree is a worktree this call created.
	PathProofCreatedWorktree
	// PathProofWiredJunction is a wired junction that still points where it was wired.
	PathProofWiredJunction
	// PathProofDriftedJunction is a wired junction wherever it points.
	PathProofDriftedJunction
)

// PathOwnershipFacts is what was read about one destructive path target.
// Proof decides which fields are read; a fact the caller did not read stays zero.
// A zero positive fact proves nothing.
// Tracked and the read errors raise no objection when zero, so those reads are made before the question is asked.
type PathOwnershipFacts struct {
	Proof  PathProof
	Target string

	// RepoDir is the repository whose worktree list was asked.
	RepoDir          string
	LinkedWorktree   bool
	Worktree         bool
	BoardWorktree    bool
	LooksLikeHub     bool
	ParentBranch     string
	CodeBranch       string
	CodeBranchErr    error
	RecordsDir       string
	RecordsBranch    string
	RecordsBranchErr error

	// Root is the worktree or directory Target is measured against, and Rel is Target relative to it, slash-separated.
	Root          string
	Rel           string
	RelErr        error
	Pathspecs     []string
	Tracked       bool
	TrackedErr    error
	Commit        string
	AtCommitErr   error
	ListedIgnored bool

	// ResolvedRootBase is the base name of Root with its links resolved, and ScratchDirName the name it must have.
	ResolvedRootBase string
	ScratchDirName   string
	AtOrBelowRoot    bool

	CreatedPath       string
	CreatedIsWorktree bool

	Wired          bool
	IsLink         bool
	RawTarget      string
	RawTargetErr   error
	ExpectedTarget string
}

// PathOwnership reports whether the target is proven to be the verb's to destroy, with the reason when it is not.
func PathOwnership(f PathOwnershipFacts) (bool, string) {
	switch f.Proof {
	case PathProofLinkedWorktree:
		if !f.LinkedWorktree {
			return false, notLinkedWorktree(f)
		}
		return true, ""

	case PathProofCodeWorktree:
		if !f.Worktree {
			return false, fmt.Sprintf("%s is not a worktree of the warp repo at %s", f.Target, f.RepoDir)
		}
		return true, ""

	case PathProofPairCodeWorktree:
		return pairCodeWorktreeOwnership(f)

	case PathProofBoardWorktree:
		if !f.BoardWorktree {
			return false, fmt.Sprintf("%s is not the %s worktree of a weft repo in its hub", f.Target, fabriclayout.BoltDirName)
		}
		return true, ""

	case PathProofMovePathspecs:
		if f.RelErr != nil {
			return false, fmt.Sprintf("relate %s to the weft worktree %s: %v", f.Target, f.Root, f.RelErr)
		}
		for _, spec := range f.Pathspecs {
			// A pathspec is slash-separated on every system.
			spec = pathpkg.Clean(spec)
			if f.Rel == spec || strings.HasPrefix(f.Rel, spec+"/") {
				return true, ""
			}
		}
		return false, fmt.Sprintf("%s lies under none of the paths the anchor move rewrites", f.Target)

	case PathProofUntrackedTrackedAt:
		if reason := untrackedRefusal(f); reason != "" {
			return false, reason
		}
		if f.AtCommitErr != nil {
			return false, fmt.Sprintf("%s is not tracked at %s: %v", f.Rel, f.Commit, f.AtCommitErr)
		}
		return true, ""

	case PathProofIgnoredLeftover:
		if !f.ListedIgnored {
			return false, fmt.Sprintf("%s is not a path git reported ignored", f.Target)
		}
		if reason := untrackedRefusal(f); reason != "" {
			return false, reason
		}
		return true, ""

	case PathProofHubScratch:
		if f.ResolvedRootBase != f.ScratchDirName {
			return false, fmt.Sprintf("%s is not a hub scratch directory", f.Root)
		}
		if !f.AtOrBelowRoot {
			return false, fmt.Sprintf("%s does not resolve at or below the hub scratch directory %s", f.Target, f.Root)
		}
		return true, ""

	case PathProofHub:
		if !f.LooksLikeHub {
			return false, fmt.Sprintf("%s does not look like a fabric hub (no %s entry and no weft sibling)", f.Target, fabriclayout.BoltDirName)
		}
		return true, ""

	case PathProofCreatedPath:
		if f.CreatedIsWorktree || filepath.Clean(f.Target) != f.CreatedPath {
			return false, "target does not match a token createExclusiveDir minted for it"
		}
		return true, ""

	case PathProofCreatedWorktree:
		if !f.CreatedIsWorktree || filepath.Clean(f.Target) != f.CreatedPath {
			return false, "target does not match a token createGitWorktree minted for it"
		}
		return true, ""

	case PathProofWiredJunction:
		if reason := wiredLinkRefusal(f); reason != "" {
			return false, reason
		}
		if f.RawTargetErr != nil {
			return false, fmt.Sprintf("read link target of %s: %v", f.Target, f.RawTargetErr)
		}
		if filepath.Clean(f.RawTarget) != filepath.Clean(f.ExpectedTarget) {
			return false, fmt.Sprintf("%s points to %s, not the expected %s", f.Target, f.RawTarget, f.ExpectedTarget)
		}
		return true, ""

	case PathProofDriftedJunction:
		if reason := wiredLinkRefusal(f); reason != "" {
			return false, reason
		}
		return true, ""

	default:
		return false, "no ownership kind declared"
	}
}

func notLinkedWorktree(f PathOwnershipFacts) string {
	return fmt.Sprintf("%s is not a registered linked worktree of %s", f.Target, f.RepoDir)
}

// pairCodeWorktreeOwnership refuses a failed branch read, a detached HEAD included.
func pairCodeWorktreeOwnership(f PathOwnershipFacts) (bool, string) {
	if !f.LinkedWorktree {
		return false, notLinkedWorktree(f)
	}
	if f.CodeBranchErr != nil {
		return false, fmt.Sprintf("cannot read the branch checked out at %s: %v", f.Target, f.CodeBranchErr)
	}
	if ok, reason := pairCodeBranchOwnership(f.CodeBranch, f.ParentBranch, f.CodeBranch); !ok {
		return false, reason
	}
	if f.RecordsBranchErr != nil {
		return false, fmt.Sprintf("cannot read the branch checked out at the pair's weft %s: %v", f.RecordsDir, f.RecordsBranchErr)
	}
	want := fabriclayout.RecordsBranchName(f.CodeBranch)
	if f.RecordsBranch != want {
		return false, fmt.Sprintf("the pair's weft %s has %q checked out, not %q, so %s is not the pair's own warp branch", f.RecordsDir, f.RecordsBranch, want, f.CodeBranch)
	}
	return true, ""
}

func untrackedRefusal(f PathOwnershipFacts) string {
	switch {
	case f.RelErr != nil:
		return fmt.Sprintf("relate %s to the worktree %s: %v", f.Target, f.Root, f.RelErr)
	case f.TrackedErr != nil:
		return f.TrackedErr.Error()
	case f.Tracked:
		return fmt.Sprintf("%s is tracked in %s", f.Target, f.Root)
	}
	return ""
}

func wiredLinkRefusal(f PathOwnershipFacts) string {
	if !f.Wired {
		return fmt.Sprintf("%s is not one of fabric's wired junction paths", f.Target)
	}
	if !f.IsLink {
		return fmt.Sprintf("%s is not a link", f.Target)
	}
	return ""
}

// BranchProof is the way a branch to delete is proven to be the verb's.
// The zero value is no proof, which refuses.
type BranchProof int

const (
	// BranchProofNone declares no proof.
	BranchProofNone BranchProof = iota
	// BranchProofManaged is a records branch that is not the primary one and is checked out nowhere.
	BranchProofManaged
	// BranchProofPairCode is exactly the pair's code branch, which is never the branch the pair lands on.
	BranchProofPairCode
	// BranchProofPairRecords is exactly the records branch of the pair's code branch, never the primary one.
	BranchProofPairRecords
	// BranchProofCreated is the branch this call created.
	BranchProofCreated
)

// BranchOwnershipFacts is what was read about one branch to delete.
// A read not yet made leaves its fields zero, and a zero field of a read refuses nothing,
// so a caller can ask after each read whether the next one is due.
type BranchOwnershipFacts struct {
	Proof  BranchProof
	Branch string

	// CodeBranch is the pair's code branch, and ParentBranch the branch the pair lands on.
	CodeBranch    string
	ParentBranch  string
	CreatedBranch string

	PrimaryBranch string
	PrimaryErr    error
	Branches      []CleanupBranchFacts
	BranchesErr   error
}

// BranchOwnership reports whether the branch is proven to be the verb's to delete, with the reason when it is not.
// A failed read refuses, since a branch deletion is irreversible.
func BranchOwnership(f BranchOwnershipFacts) (bool, string) {
	switch f.Proof {
	case BranchProofManaged:
		return managedBranchOwnership(f)
	case BranchProofPairCode:
		return pairCodeBranchOwnership(f.CodeBranch, f.ParentBranch, f.Branch)
	case BranchProofPairRecords:
		if f.CodeBranch == "" || f.Branch != fabriclayout.RecordsBranchName(f.CodeBranch) {
			return false, fmt.Sprintf("%s is not the pair's own weft branch for %q", f.Branch, f.CodeBranch)
		}
		return recordsBranchOwnership(f)
	case BranchProofCreated:
		if f.CreatedBranch == "" || f.Branch != f.CreatedBranch {
			return false, fmt.Sprintf("%s is not the branch this call created (%q)", f.Branch, f.CreatedBranch)
		}
		return true, ""
	default:
		return false, "no ownership kind declared"
	}
}

func pairCodeBranchOwnership(codeBranch, parentBranch, branch string) (bool, string) {
	if codeBranch == "" || branch != codeBranch {
		return false, fmt.Sprintf("%s is not the pair's own warp branch %q", branch, codeBranch)
	}
	if parentBranch != "" && codeBranch == parentBranch {
		return false, fmt.Sprintf("%s is the branch the pair lands on", branch)
	}
	return true, ""
}

// recordsBranchOwnership refuses a name the records scheme does not construct, and the primary records branch.
func recordsBranchOwnership(f BranchOwnershipFacts) (bool, string) {
	if _, ok := fabriclayout.WeftWarpSlug(f.Branch); !ok {
		return false, fmt.Sprintf("%s is not a name fabric's own scheme constructs", f.Branch)
	}
	if f.PrimaryErr != nil {
		return false, fmt.Sprintf("cannot determine the repo's primary weft branch: %v", f.PrimaryErr)
	}
	if f.Branch == f.PrimaryBranch {
		return false, fmt.Sprintf("%s is the repo's primary weft branch", f.Branch)
	}
	return true, ""
}

func managedBranchOwnership(f BranchOwnershipFacts) (bool, string) {
	if ok, reason := recordsBranchOwnership(f); !ok {
		return false, reason
	}
	if f.BranchesErr != nil {
		return false, fmt.Sprintf("cannot enumerate weft branches: %v", f.BranchesErr)
	}
	for _, b := range f.Branches {
		if b.Name == f.Branch && b.WorktreePath != "" {
			return false, fmt.Sprintf("%s is checked out at %s", f.Branch, b.WorktreePath)
		}
	}
	return true, ""
}
