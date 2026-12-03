// destroy.go holds every destructive primitive of package fabricengine and the gate each executor runs first.
// Each executor appends its entry to rec *Mutations only after its primitive took effect.

package fabricengine

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	pathpkg "path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// originRemoteName is the remote name every remote operation of the package targets.
const originRemoteName = "origin"

// Check names the gate check a refusal is attributed to.
// There is deliberately no CheckForce member: force only makes the dirtiness check pass, so no refusal is its own.
type Check string

const (
	// CheckContainment names the containment check.
	CheckContainment Check = "containment"
	// CheckOwnership names the ownership check.
	CheckOwnership Check = "ownership"
	// CheckDirtiness names the dirtiness check.
	CheckDirtiness Check = "dirtiness"
)

// destructiveRefusal is the gate's one error type; every refusal is returned as one, so errors.As finds it.
type destructiveRefusal struct {
	Check  Check
	What   string
	Target string
	Reason string
}

// Error implements the error interface.
func (e *destructiveRefusal) Error() string {
	return fmt.Sprintf("refusing to %s: %s check failed for %s: %s", e.What, e.Check, e.Target, e.Reason)
}

// surfaceRefusal returns err when it carries a *destructiveRefusal, and nil otherwise,
// so a best-effort call site discards operational failures but never a gate refusal.
func surfaceRefusal(err error) error {
	if errors.As(err, new(*destructiveRefusal)) {
		return err
	}
	return nil
}

// Refusal is the value form of a destructive-gate refusal, produced only by RefusalOf.
type Refusal struct {
	Check  Check
	What   string
	Target string
	Reason string
}

// RefusalOf reports whether err carries a destructive-gate refusal anywhere in its chain.
func RefusalOf(err error) (Refusal, bool) {
	if err == nil {
		return Refusal{}, false
	}
	var refusal *destructiveRefusal
	if !errors.As(err, &refusal) {
		return Refusal{}, false
	}
	return Refusal{Check: refusal.Check, What: refusal.What, Target: refusal.Target, Reason: refusal.Reason}, true
}

// slugSpec holds the slug check's inputs; a nil slugSpec on a pathRequest skips the check.
type slugSpec struct {
	name          string
	junctionNames []string
}

// createdToken is the unforgeable proof that the gate itself created a path or a git worktree.
// The bypass guard in cmd/lym/destructiveguard_test.go bans the literal `createdToken{` outside this file.
type createdToken struct {
	path     string
	worktree bool
}

// createdBranchToken is the unforgeable proof that a `git worktree add -b <branch>` created the branch locally.
// The bypass guard in cmd/lym/destructiveguard_test.go bans the literal `createdBranchToken{` outside this file.
type createdBranchToken struct {
	branch string
}

// pathRequest is the gate's request for every destructive primitive whose target is a filesystem path.
// Every field is required: a zero-value ownership or dirtiness is refused, not passed.
type pathRequest struct {
	// what names the act, for the refusal message.
	what string
	// container is the path that target must resolve strictly below.
	container string
	// target is the path the executor acts on.
	target string
	// slug is non-nil when target is derived from a caller-supplied slug.
	slug *slugSpec
	// ownership is the closed-set kind target must satisfy.
	ownership pathOwnership
	// dirtiness is the probe, or N/A, run against target.
	dirtiness pathDirtiness
	// force satisfies the dirtiness check only, never containment or ownership.
	force bool
}

// branchRequest is the gate's request for git branch -D.
// It has no container or target field, because containment does not apply to a ref.
type branchRequest struct {
	// what names the act, for the refusal message.
	what string
	// repoDir is the repository holding the branch, never a path being destroyed.
	repoDir string
	// branch is the branch the executor deletes.
	branch string
	// ownership is the closed-set kind branch must satisfy.
	ownership branchOwnership
	// dirtiness is the probe run against branch.
	dirtiness branchDirtiness
	// force is reserved: every construction hardcodes it false, and no gate consults it.
	// Even a gate that consulted it could not waive the checked-out-branch check.
	force bool
}

// remoteBranchRequest is the gate's request for git push <remote> --delete.
// It has no container or target field, because containment does not apply to a ref.
type remoteBranchRequest struct {
	// what names the act, for the refusal message.
	what string
	// repoDir is the weft repo the branch lives in, not a path being destroyed.
	repoDir string
	// remote is the remote name the branch is deleted from.
	remote string
	// branch is the branch the executor deletes on remote.
	branch string
	// ownership is the closed-set kind branch must satisfy.
	ownership branchOwnership
	// dirtiness is the probe run against branch.
	dirtiness branchDirtiness
	// leaseSHA is the remote tip the caller observed;
	// when non-empty the deletion succeeds only while the remote branch still sits there.
	leaseSHA string
	// localBranchesDoNotHold makes the unlanded-tip check pass over local branches:
	// only remote-tracking refs and tags then count as holding the tip's commits.
	localBranchesDoNotHold bool
	// force is reserved: every construction hardcodes it false, and no gate consults it.
	force bool
}

// remoteBranchUpdateRequest is the gate's request for the leased push that moves a task pair's own branch on a remote.
// Its pathReq runs the path checks over the pair's warp checkout before the push.
type remoteBranchUpdateRequest struct {
	pathReq pathRequest
	// repo is the pair's warp checkout, the repository the push runs from.
	repo *gitrepo.Repo
	// remote is the remote name whose branch is moved.
	remote string
	// branch is the pair's own task branch; it must still be the checkout's current branch at push time.
	branch string
	// parentBranch is the branch the pair is cut from, which is never moved.
	parentBranch string
	// sha is the commit the remote branch is moved to.
	sha string
	// leaseSHA is the remote tip the caller read; the push succeeds only while the remote branch still sits there.
	leaseSHA string
}

// pathOwnershipKind enumerates the closed set of ownership predicates a pathRequest may declare.
type pathOwnershipKind int

const (
	// pathOwnershipUnset is the zero value: an omitted declaration, always refused.
	pathOwnershipUnset pathOwnershipKind = iota
	pathOwnershipRegisteredLinkedWorktree
	pathOwnershipWarpCheckout
	pathOwnershipFabricHub
	pathOwnershipFreshlyCreatedPath
	pathOwnershipFreshlyCreatedWorktree
	pathOwnershipWiredJunction
	pathOwnershipDriftedWiredJunction
	pathOwnershipPairWarpCheckout
	pathOwnershipBoardWorktree
	pathOwnershipMovePathspecs
	pathOwnershipUntrackedTrackedAt
	pathOwnershipHubScratch
	pathOwnershipIgnoredLeftover
)

// pathOwnership declares which ownership kind a pathRequest's target must satisfy.
// The zero value is refused before any check runs; construct one only through an ownedXxx constructor.
type pathOwnership struct {
	kind           pathOwnershipKind
	repoDir        string
	root           string
	tok            createdToken
	wiredLinks     []string
	expectedTarget string
	// repo is the handle on the checkout the pair warp checkout, untracked and leftover predicates read.
	repo *gitrepo.Repo
	// weftDir, weftRepo and parentBranch are used only by the pair warp checkout predicate.
	weftDir      string
	weftRepo     *gitrepo.Repo
	parentBranch string
	// pathspecs are used only by the move predicate, relative to root as the weft worktree.
	pathspecs []string
	// sha is used only by the untracked predicate: the commit that must track the target.
	sha string
	// ignored is used only by the leftover predicate: the paths git reported ignored.
	ignored []string
}

// ownedRegisteredLinkedWorktree declares target as owned when repoDir registers it as a linked worktree.
// The main worktree does not count.
func ownedRegisteredLinkedWorktree(repoDir string) pathOwnership {
	return pathOwnership{kind: pathOwnershipRegisteredLinkedWorktree, repoDir: repoDir}
}

// ownedWarpCheckout declares target as owned when it is any worktree of the warp repo at repoDir, prime included.
func ownedWarpCheckout(repoDir string) pathOwnership {
	return pathOwnership{kind: pathOwnershipWarpCheckout, repoDir: repoDir}
}

// ownedPairWarpCheckout declares target as owned when it is a registered linked worktree of the warp repo at repoDir.
// Its branch must differ from parentBranch, and the weft checkout at weftDir must have that branch's records branch.
// checkout is the handle on the target checkout, and weft the handle on weftDir.
func ownedPairWarpCheckout(checkout, weft *gitrepo.Repo, repoDir, weftDir, parentBranch string) pathOwnership {
	return pathOwnership{kind: pathOwnershipPairWarpCheckout, repo: checkout, repoDir: repoDir, weftRepo: weft, weftDir: weftDir, parentBranch: parentBranch}
}

// ownedBoardWorktree declares target as owned when it is the board worktree that a weft repo of the same hub registers.
func ownedBoardWorktree() pathOwnership {
	return pathOwnership{kind: pathOwnershipBoardWorktree}
}

// ownedMovePathspecs declares target as owned when it lies at or under one of pathspecs.
// The pathspecs are slash paths relative to the weft worktree at weftPath.
func ownedMovePathspecs(weftPath string, pathspecs []string) pathOwnership {
	return pathOwnership{kind: pathOwnershipMovePathspecs, root: weftPath, pathspecs: pathspecs}
}

// ownedUntrackedTrackedAt declares target as owned when three things hold:
// it lies in the worktree at worktree, it is untracked there, and the commit sha tracks it.
// repo is the handle on worktree.
func ownedUntrackedTrackedAt(repo *gitrepo.Repo, worktree, sha string) pathOwnership {
	return pathOwnership{kind: pathOwnershipUntrackedTrackedAt, repo: repo, root: worktree, sha: sha}
}

// ownedIgnoredLeftover declares target as owned when it is one of ignored and the worktree at worktree does not track it.
// repo is the handle on worktree.
func ownedIgnoredLeftover(repo *gitrepo.Repo, worktree string, ignored []string) pathOwnership {
	return pathOwnership{kind: pathOwnershipIgnoredLeftover, repo: repo, root: worktree, ignored: ignored}
}

// ownedHubScratch declares target as owned when it lies at or below root, the hub's machine-local scratch directory.
func ownedHubScratch(root string) pathOwnership {
	return pathOwnership{kind: pathOwnershipHubScratch, root: root}
}

// ownedFabricHub declares target as owned when it structurally looks like a fabric hub.
func ownedFabricHub() pathOwnership {
	return pathOwnership{kind: pathOwnershipFabricHub}
}

// ownedFreshlyCreatedPath declares target as owned when tok, minted by createExclusiveDir, covers exactly this path.
func ownedFreshlyCreatedPath(tok createdToken) pathOwnership {
	return pathOwnership{kind: pathOwnershipFreshlyCreatedPath, tok: tok}
}

// ownedFreshlyCreatedWorktree declares target as owned when tok is the token createGitWorktree minted for this path.
func ownedFreshlyCreatedWorktree(tok createdToken) pathOwnership {
	return pathOwnership{kind: pathOwnershipFreshlyCreatedWorktree, tok: tok}
}

// ownedWiredJunction declares target as owned when it is a member of wiredLinks, is itself a link,
// and resolves to expectedTarget, which tells it from a user's own symlink at the same path.
func ownedWiredJunction(wiredLinks []string, expectedTarget string) pathOwnership {
	return pathOwnership{kind: pathOwnershipWiredJunction, wiredLinks: wiredLinks, expectedTarget: expectedTarget}
}

// ownedDriftedWiredJunction declares target as owned when it is a member of wiredLinks and is itself a link.
// The resolved target is not compared, since drift or a dangling target is what a repair starts from.
func ownedDriftedWiredJunction(wiredLinks []string) pathOwnership {
	return pathOwnership{kind: pathOwnershipDriftedWiredJunction, wiredLinks: wiredLinks}
}

// branchOwnershipKind enumerates the closed set of ownership predicates a branchRequest may declare.
type branchOwnershipKind int

const (
	// branchOwnershipUnset is the zero value: an omitted declaration, always refused.
	branchOwnershipUnset branchOwnershipKind = iota
	branchOwnershipManaged
	branchOwnershipPairWarp
	branchOwnershipPairWeft
	branchOwnershipCreatedBranch
)

// branchOwnership declares which ownership kind a branchRequest's branch must satisfy.
// The zero value is refused before any check runs.
type branchOwnership struct {
	kind     branchOwnershipKind
	location *lymcwd.Location
	// reads is the reader the kinds that read location's records repository read it through.
	reads *snapshotReader
	// warpBranch serves ownedPairWarpBranch and ownedPairWeftBranch;
	// parentBranch serves ownedPairWarpBranch only.
	warpBranch   string
	parentBranch string
	// createdBranch serves ownedCreatedBranch only: the one branch name its proof covers.
	createdBranch string
}

// ownedCreatedBranch declares branch as owned when it is exactly the branch tok proves this call created.
// It consults no naming scheme, so a bare-slug warp branch is as deletable as a prefixed one.
// An empty proof matches nothing.
func ownedCreatedBranch(reader *snapshotReader, l *lymcwd.Location, tok createdBranchToken) branchOwnership {
	return branchOwnership{kind: branchOwnershipCreatedBranch, location: l, reads: reader, createdBranch: tok.branch}
}

// ownedPairWarpBranch declares branch as owned when it is exactly warpBranch, which must not be parentBranch.
// It consults no weft-side predicate, because the warp branch can be the bare slug those predicates reject.
// An empty warpBranch matches nothing.
func ownedPairWarpBranch(warpBranch, parentBranch string) branchOwnership {
	return branchOwnership{kind: branchOwnershipPairWarp, warpBranch: warpBranch, parentBranch: parentBranch}
}

// ownedPairWeftBranch declares branch as owned when it is exactly RecordsBranchName(warpBranch).
// WeftWarpSlug must also accept it, and it must not be l's primary weft branch.
// It has no checked-out test: while Add builds the pair, the replacement branch is checked out at the new weft worktree.
// An empty warpBranch matches nothing.
func ownedPairWeftBranch(reader *snapshotReader, l *lymcwd.Location, warpBranch string) branchOwnership {
	return branchOwnership{kind: branchOwnershipPairWeft, location: l, reads: reader, warpBranch: warpBranch}
}

// ownedManagedBranch declares a records branch as owned when WeftWarpSlug accepts it,
// it is not l's primary weft branch, and no worktree has it checked out.
// It consults no branch prefix, so a pair made under an earlier prefix stays owned.
func ownedManagedBranch(reader *snapshotReader, l *lymcwd.Location) branchOwnership {
	return branchOwnership{kind: branchOwnershipManaged, location: l, reads: reader}
}

// pathDirtinessKind enumerates the closed set of dirtiness declarations a pathRequest may carry.
type pathDirtinessKind int

const (
	// pathDirtinessUnset is the zero value: an omitted declaration, always refused.
	pathDirtinessUnset pathDirtinessKind = iota
	pathDirtinessScope
	pathDirtinessNA
	pathDirtinessTrackedExcept
	pathDirtinessTrackedOn
)

// pathDirtiness declares which dirtiness probe, or N/A, the gate runs against a pathRequest's target.
// The zero value and dirtinessNA("") are refused.
type pathDirtiness struct {
	kind   pathDirtinessKind
	scope  dirtyScope
	reason string
	// ownPaths serves dirtyTrackedExcept only: worktree-relative, slash-separated.
	ownPaths []string
	// onPaths serves dirtyTrackedOn only: worktree-relative, slash-separated.
	onPaths []string
	// repo is the handle on the target worktree whose status is read; a dirtinessNA declaration leaves it nil.
	repo *gitrepo.Repo
}

// dirtyTrackedOn declares a probe of tracked files that refuses only on a dirty path in paths.
// The paths are worktree-relative and slash-separated.
// repo is the handle on the target worktree.
func dirtyTrackedOn(repo *gitrepo.Repo, paths []string) pathDirtiness {
	return pathDirtiness{kind: pathDirtinessTrackedOn, scope: scopeTracked, onPaths: paths, repo: repo}
}

// dirtyTrackedExcept declares a probe of tracked files that refuses only on a dirty path outside ownPaths.
// The paths are worktree-relative and slash-separated.
// repo is the handle on the target worktree.
func dirtyTrackedExcept(repo *gitrepo.Repo, ownPaths []string) pathDirtiness {
	return pathDirtiness{kind: pathDirtinessTrackedExcept, scope: scopeTracked, ownPaths: ownPaths, repo: repo}
}

// dirtyScopeTracked declares a probe of tracked files only, for acts that leave untracked files alone.
// repo is the handle on the target worktree.
func dirtyScopeTracked(repo *gitrepo.Repo) pathDirtiness {
	return pathDirtiness{kind: pathDirtinessScope, scope: scopeTracked, repo: repo}
}

// dirtyScopeAll declares a probe of tracked and untracked files, for acts that take untracked files down with them.
// repo is the handle on the target worktree.
func dirtyScopeAll(repo *gitrepo.Repo) pathDirtiness {
	return pathDirtiness{kind: pathDirtinessScope, scope: scopeAll, repo: repo}
}

// dirtinessNA declares that the dirtiness check does not apply to this pathRequest, for the stated reason.
// An empty reason is refused as an unstated N/A.
func dirtinessNA(reason string) pathDirtiness {
	return pathDirtiness{kind: pathDirtinessNA, reason: reason}
}

// branchDirtinessKind enumerates the closed set of dirtiness declarations a branchRequest may carry.
type branchDirtinessKind int

const (
	// branchDirtinessUnset is the zero value: an omitted declaration, always refused.
	branchDirtinessUnset branchDirtinessKind = iota
	branchDirtinessCheckedOutBranch
	branchDirtinessUnlandedWork
	branchDirtinessArchivedOnRemote
	branchDirtinessUnlandedRemoteTip
	branchDirtinessArchivedTip
)

// branchDirtiness declares which dirtiness probe the gate runs against a branch.
// The zero value is refused before any check runs.
type branchDirtiness struct {
	kind branchDirtinessKind
	// parentBranch is the branch unlanded work must have landed on; empty when the pair has no origin record.
	parentBranch string
	// archiveTag is the archive/<slug>/* tag the pre-flight proved covers the branch's tip.
	archiveTag string
	// repo is the handle on the repository holding the branch, which the archived-tip and unlanded probes read.
	repo *gitrepo.Repo
}

// dirtyArchivedTip declares that the local branch's tip is covered by the archive tag archiveTag.
// It applies to local branches only, and an empty archiveTag is refused.
// repo is the handle on the repository holding the branch.
func dirtyArchivedTip(repo *gitrepo.Repo, archiveTag string) branchDirtiness {
	return branchDirtiness{kind: branchDirtinessArchivedTip, archiveTag: archiveTag, repo: repo}
}

// dirtyArchivedOnRemote declares that the remote branch's tip is covered by the archive tag archiveTag.
// The caller's pre-flight proved that the tag reaches the tip.
// It applies to remote branches only, and an empty archiveTag is refused.
func dirtyArchivedOnRemote(archiveTag string) branchDirtiness {
	return branchDirtiness{kind: branchDirtinessArchivedOnRemote, archiveTag: archiveTag}
}

// dirtyUnlandedWork declares a probe that refuses a branch whose work would be lost.
// parentBranch is empty when the pair has no origin record.
// repo is the handle on the repository holding the branch.
func dirtyUnlandedWork(repo *gitrepo.Repo, parentBranch string) branchDirtiness {
	return branchDirtiness{kind: branchDirtinessUnlandedWork, parentBranch: parentBranch, repo: repo}
}

// dirtyUnlandedRemoteTip declares a probe that refuses a remote branch's leased tip whose work would be lost.
// parentBranch is empty when the pair has no origin record.
// It applies to remote branches only, and requires a non-empty leaseSHA, the tip under test.
// repo is the handle on the repository the tip was fetched into.
func dirtyUnlandedRemoteTip(repo *gitrepo.Repo, parentBranch string) branchDirtiness {
	return branchDirtiness{kind: branchDirtinessUnlandedRemoteTip, parentBranch: parentBranch, repo: repo}
}

// dirtyCheckedOutBranch declares a probe that refuses a branch checked out at any worktree.
func dirtyCheckedOutBranch() branchDirtiness {
	return branchDirtiness{kind: branchDirtinessCheckedOutBranch}
}

// resolvePathOwnership reports whether target satisfies own.
// Every predicate answers false when an enumeration fails, the conservative direction.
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
		// RawTarget compares the one hop a wiring call recorded.
		// PointsTo resolves the whole chain, which fails when a later segment is gone and walks past symlinked targets.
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
// A failed branch read, a detached HEAD included, refuses.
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
		if own.createdBranch == "" || branch != own.createdBranch {
			return false, fmt.Sprintf("%s is not the branch this call created (%q)", branch, own.createdBranch)
		}
		return true, ""
	default:
		return false, "no ownership kind declared"
	}
}

func resolvePairWarpBranch(warpBranch, parentBranch, branch string) (bool, string) {
	if warpBranch == "" || branch != warpBranch {
		return false, fmt.Sprintf("%s is not the pair's own warp branch %q", branch, warpBranch)
	}
	if parentBranch != "" && warpBranch == parentBranch {
		return false, fmt.Sprintf("%s is the branch the pair lands on", branch)
	}
	return true, ""
}

// resolvePairWeftBranch runs the pure name checks first, so a mismatched name refuses without spawning git.
// An unreadable primary weft branch refuses, since a branch deletion is irreversible.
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

// resolveManagedBranch reports whether branch may be deleted as a fabric-managed weft branch.
// An unreadable primary refuses rather than proceeds, since every branch deletion is irreversible.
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

// checkPathRequest runs the gate's checks against req and returns the first refusal.
// The request's shape is validated before the absent-target rule, so a missing declaration refuses whether or not
// the target exists.
// An absent target is then a no-op success, so idempotent removals do not fail on it.
// os.Lstat decides "absent", so a dangling link still reaches the checks.
func checkPathRequest(req pathRequest) error {
	if req.ownership.kind == pathOwnershipUnset {
		return &destructiveRefusal{Check: CheckOwnership, What: req.what, Target: req.target, Reason: "no ownership kind declared"}
	}
	if req.dirtiness.kind == pathDirtinessUnset {
		return &destructiveRefusal{Check: CheckDirtiness, What: req.what, Target: req.target, Reason: "no dirtiness declared"}
	}
	if req.dirtiness.kind == pathDirtinessNA && req.dirtiness.reason == "" {
		return &destructiveRefusal{Check: CheckDirtiness, What: req.what, Target: req.target, Reason: "dirtinessNA requires a non-empty reason"}
	}

	if _, statErr := os.Lstat(req.target); os.IsNotExist(statErr) {
		return nil
	}

	if req.slug != nil {
		if err := validateWorktreeSlug(req.slug.name, req.slug.junctionNames); err != nil {
			return &destructiveRefusal{Check: CheckContainment, What: req.what, Target: req.target, Reason: err.Error()}
		}
	}

	if err := containmentFailure(req.container, req.target); err != nil {
		return &destructiveRefusal{Check: CheckContainment, What: req.what, Target: req.target, Reason: err.Error()}
	}

	if ok, reason := resolvePathOwnership(req.ownership, req.target); !ok {
		return &destructiveRefusal{Check: CheckOwnership, What: req.what, Target: req.target, Reason: reason}
	}

	return checkPathDirtiness(req)
}

// checkPathDirtiness runs the dirtiness step for a pathRequest.
// req.force is consulted only here, so no flag can answer a containment or ownership refusal.
// A probe that cannot run is a refusal, not a pass.
//
// The probe is not atomic with the act it gates: no lock spans the two, so a write landing in that window is destroyed.
// The exposure stays narrow: git re-checks its own removal and reset.
// The RemoveAll fallbacks fire only after git declined.
func checkPathDirtiness(req pathRequest) error {
	if req.dirtiness.kind == pathDirtinessNA {
		return nil
	}
	if req.force {
		return nil
	}
	if req.dirtiness.kind == pathDirtinessTrackedExcept || req.dirtiness.kind == pathDirtinessTrackedOn {
		return checkTrackedPathDirtiness(req)
	}

	dirty, _, err := worktreeDirty(req.dirtiness.scope, req.dirtiness.repo, req.target)
	if err != nil {
		return &destructiveRefusal{Check: CheckDirtiness, What: req.what, Target: req.target, Reason: err.Error()}
	}
	if dirty {
		return &destructiveRefusal{Check: CheckDirtiness, What: req.what, Target: req.target, Reason: "worktree has uncommitted changes; use --force"}
	}
	return nil
}

// checkTrackedPathDirtiness runs the dirtiness step for the tracked-except and tracked-on kinds.
// The refusal names each offending path, and a failed status read refuses too.
func checkTrackedPathDirtiness(req pathRequest) error {
	refuse := func(reason string) error {
		return &destructiveRefusal{Check: CheckDirtiness, What: req.what, Target: req.target, Reason: reason}
	}
	entries, err := req.dirtiness.repo.Status(gitrepo.StatusQuery{Untracked: req.dirtiness.scope.untrackedMode()})
	if err != nil {
		return refuse(fmt.Sprintf("check for uncommitted changes in %s: %v", req.target, err))
	}
	dirty := make([]string, len(entries))
	for i, entry := range entries {
		dirty[i] = entry.Path
	}

	if req.dirtiness.kind == pathDirtinessTrackedExcept {
		if foreign := dirtyPathsOutside(dirty, req.dirtiness.ownPaths); len(foreign) > 0 {
			return refuse("tracked changes outside the run's own paths: " + strings.Join(foreign, ", "))
		}
		return nil
	}
	var touched []string
	for _, path := range dirty {
		if slices.Contains(req.dirtiness.onPaths, pathpkg.Clean(path)) {
			touched = append(touched, path)
		}
	}
	if len(touched) > 0 {
		return refuse("tracked changes on paths the act rewrites: " + strings.Join(touched, ", "))
	}
	return nil
}

func dirtyPathsOutside(dirty, ownPaths []string) []string {
	own := make(map[string]bool, len(ownPaths))
	for _, p := range ownPaths {
		own[pathpkg.Clean(filepath.ToSlash(p))] = true
	}
	var foreign []string
	for _, path := range dirty {
		if !own[pathpkg.Clean(path)] {
			foreign = append(foreign, path)
		}
	}
	return foreign
}

// checkBranchRequest runs the gate's ownership and dirtiness checks against req; containment has no meaning for a ref.
func checkBranchRequest(req branchRequest) error {
	if req.ownership.kind == branchOwnershipUnset {
		return &destructiveRefusal{Check: CheckOwnership, What: req.what, Target: req.branch, Reason: "no ownership kind declared"}
	}
	if req.dirtiness.kind == branchDirtinessUnset {
		return &destructiveRefusal{Check: CheckDirtiness, What: req.what, Target: req.branch, Reason: "no dirtiness declared"}
	}

	if ok, reason := resolveBranchOwnership(req.ownership, req.branch); !ok {
		return &destructiveRefusal{Check: CheckOwnership, What: req.what, Target: req.branch, Reason: reason}
	}

	return checkBranchDirtiness(req)
}

// checkBranchDirtiness runs the dirtiness step for a branchRequest.
// A checked-out branch refuses here, as a named gate refusal rather than git's error.
// req.force is never consulted.
func checkBranchDirtiness(req branchRequest) error {
	if req.dirtiness.kind == branchDirtinessArchivedOnRemote {
		return &destructiveRefusal{Check: CheckDirtiness, What: req.what, Target: req.branch, Reason: "archived-on-remote dirtiness answers a remote question; a local branch delete has no remote tip to prove"}
	}
	if req.dirtiness.kind == branchDirtinessUnlandedRemoteTip {
		return &destructiveRefusal{Check: CheckDirtiness, What: req.what, Target: req.branch, Reason: "unlanded-remote-tip dirtiness answers a remote question; a local branch delete has no remote tip to probe"}
	}
	if req.dirtiness.kind == branchDirtinessArchivedTip {
		return checkArchivedTip(req)
	}
	if req.dirtiness.kind == branchDirtinessUnlandedWork {
		return checkUnlandedWork(req)
	}
	return checkedOutBranchDirtiness(req.ownership.reads, req.ownership.location, req.what, req.branch)
}

// checkArchivedTip refuses a branch whose tip the archive tag does not cover.
func checkArchivedTip(req branchRequest) error {
	refuse := func(reason string) error {
		return &destructiveRefusal{Check: CheckDirtiness, What: req.what, Target: req.branch, Reason: reason}
	}

	tag := req.dirtiness.archiveTag
	if tag == "" {
		return refuse("the branch tip is covered by no archive tag")
	}
	tip, err := req.dirtiness.repo.VerifyCommit("refs/heads/" + req.branch)
	if err != nil {
		return refuse(fmt.Sprintf("cannot resolve the branch tip: %v", err))
	}
	covered, err := isAncestorOrEqual(req.dirtiness.repo, tip, "refs/tags/"+tag+"^{commit}")
	if err != nil {
		return refuse(fmt.Sprintf("cannot compare the branch tip %s with archive tag %q: %v", tip, tag, err))
	}
	if !covered {
		return refuse(fmt.Sprintf("the branch tip %s is not covered by archive tag %q", tip, tag))
	}
	return nil
}

// checkUnlandedRemoteTip refuses a remote tip whose commits no other ref holds and its parent does not contain.
// The leased tip must already be fetched.
// "Another ref" excludes every copy of the same branch, local and remote-tracking.
// A tracking ref always holds the tip, so every pushed branch would otherwise look held.
// With req.localBranchesDoNotHold it also excludes every local branch.
func checkUnlandedRemoteTip(req remoteBranchRequest) error {
	refuse := func(reason string) error {
		return &destructiveRefusal{Check: CheckDirtiness, What: req.what, Target: req.branch, Reason: reason}
	}

	repo := req.dirtiness.repo
	tip := req.leaseSHA
	var holders []gitrepo.RefSet
	if !req.localBranchesDoNotHold {
		holders = append(holders, gitrepo.RefSet{Glob: "refs/heads/*", Except: []string{"refs/heads/" + req.branch}})
	}
	holders = append(holders, gitrepo.RefSet{Glob: "refs/remotes/*", Except: []string{"refs/remotes/*/" + req.branch}}, gitrepo.Tags)
	count, err := repo.CountCommits(gitrepo.CommitQuery{Tips: []string{tip}, HideRefs: holders})
	if err != nil {
		return refuse(fmt.Sprintf("cannot count commits reachable from no other ref: %v", err))
	}
	if count == 0 {
		return nil
	}

	if parent := req.dirtiness.parentBranch; parent != "" && mergeChangesNothing(repo, parent, tip) {
		return nil
	}

	ns, err := originNamespaceAt(repo, req.repoDir)
	if err != nil {
		return refuse(fmt.Sprintf("cannot read the origin layout to name the branch's delete: %v", err))
	}
	return refuse(fmt.Sprintf("%d commit(s) on the remote branch are reachable from no other ref and not landed on the parent; if the work is disposable, delete it by hand with: git push %s --delete %s", count, req.remote, ns.Branch(req.branch)))
}

// checkUnlandedWork refuses a checked-out local branch.
// It also refuses one with commits that neither another ref nor its parent holds.
func checkUnlandedWork(req branchRequest) error {
	refuse := func(reason string) error {
		return &destructiveRefusal{Check: CheckDirtiness, What: req.what, Target: req.branch, Reason: reason}
	}

	repo := req.dirtiness.repo
	branches, err := repo.BranchCheckouts()
	if err != nil {
		return refuse(fmt.Sprintf("list branches failed: %v", err))
	}
	for _, branch := range branches {
		if branch.Name == req.branch && branch.WorktreePath != "" {
			return refuse(fmt.Sprintf("branch is checked out at %s", branch.WorktreePath))
		}
	}

	ref := "refs/heads/" + req.branch
	count, err := repo.CountCommits(gitrepo.CommitQuery{
		Tips:     []string{ref},
		HideRefs: []gitrepo.RefSet{{Glob: "refs/heads/*", Except: []string{ref}}, gitrepo.RemoteBranches, gitrepo.Tags},
	})
	if err != nil {
		return refuse(fmt.Sprintf("cannot count commits reachable from no other ref: %v", err))
	}
	if count == 0 {
		return nil
	}

	if parent := req.dirtiness.parentBranch; parent != "" && mergeChangesNothing(repo, parent, ref) {
		return nil
	}

	return refuse(fmt.Sprintf("%d commit(s) on this branch are reachable from no other ref and not landed on the parent; if the work is disposable, delete it by hand with: git branch -D %s", count, req.branch))
}

// mergeChangesNothing reports whether merging theirs into parent is clean and leaves parent's own tree.
// Anything git cannot resolve or compute, and a conflict, reports false.
func mergeChangesNothing(repo *gitrepo.Repo, parent, theirs string) bool {
	parentSHA, err := repo.VerifyCommit(parent)
	if err != nil {
		return false
	}
	theirSHA, err := repo.VerifyCommit(theirs)
	if err != nil {
		return false
	}
	mergedTree, clean, err := repo.MergeTree(parentSHA, theirSHA)
	if err != nil || !clean {
		return false
	}
	parentTree, err := repo.RefTree(parent)
	return err == nil && mergedTree == parentTree
}

// checkedOutBranchDirtiness refuses a branch that is checked out at any weft worktree, as a named gate refusal.
func checkedOutBranchDirtiness(reader *snapshotReader, l *lymcwd.Location, what, branch string) error {
	branches, err := listWeftBranches(reader, l)
	if err != nil {
		return &destructiveRefusal{Check: CheckDirtiness, What: what, Target: branch, Reason: err.Error()}
	}
	for _, b := range branches {
		if b.Name == branch && b.WorktreePath != "" {
			return &destructiveRefusal{Check: CheckDirtiness, What: what, Target: branch, Reason: fmt.Sprintf("branch is checked out at %s", b.WorktreePath)}
		}
	}
	return nil
}

// checkRemoteBranchRequest runs the gate's ownership and dirtiness checks against req for a remote branch delete.
func checkRemoteBranchRequest(req remoteBranchRequest) error {
	if req.ownership.kind == branchOwnershipUnset {
		return &destructiveRefusal{Check: CheckOwnership, What: req.what, Target: req.branch, Reason: "no ownership kind declared"}
	}
	if req.dirtiness.kind == branchDirtinessUnset {
		return &destructiveRefusal{Check: CheckDirtiness, What: req.what, Target: req.branch, Reason: "no dirtiness declared"}
	}

	if ok, reason := resolveBranchOwnership(req.ownership, req.branch); !ok {
		return &destructiveRefusal{Check: CheckOwnership, What: req.what, Target: req.branch, Reason: reason}
	}

	if req.dirtiness.kind == branchDirtinessArchivedOnRemote {
		if req.dirtiness.archiveTag == "" {
			return &destructiveRefusal{Check: CheckDirtiness, What: req.what, Target: req.branch, Reason: "the remote tip is covered by no archive tag"}
		}
		if req.leaseSHA == "" {
			return &destructiveRefusal{Check: CheckDirtiness, What: req.what, Target: req.branch, Reason: "no lease SHA: the archive-coverage proof holds only for the tip it was computed against"}
		}
		return nil
	}

	if req.dirtiness.kind == branchDirtinessArchivedTip {
		return &destructiveRefusal{Check: CheckDirtiness, What: req.what, Target: req.branch, Reason: "archived-tip dirtiness answers a local question; a remote branch delete has no local tip to prove"}
	}

	if req.dirtiness.kind == branchDirtinessUnlandedRemoteTip {
		if req.leaseSHA == "" {
			return &destructiveRefusal{Check: CheckDirtiness, What: req.what, Target: req.branch, Reason: "no lease SHA: the landed-work probe holds only for the tip it is computed against"}
		}
		return checkUnlandedRemoteTip(req)
	}

	return checkedOutBranchDirtiness(req.ownership.reads, req.ownership.location, req.what, req.branch)
}

// removeContainedPath removes target through an os.Root rooted at container,
// so a symlink flipped at an intermediate segment after a check cannot carry the unlink outside container.
// A final-component link is removed as a link, never followed.
// recursive selects RemoveAll over Remove.
// It reports whether an entry was removed, false for an already-absent target, and whether that entry was a directory.
// container must be a strict ancestor of target; anything else is returned as an error.
func removeContainedPath(container, target string, recursive bool) (removed, wasDir bool, err error) {
	rel, relErr := filepath.Rel(filepath.Clean(container), filepath.Clean(target))
	if relErr != nil {
		return false, false, fmt.Errorf("relate %s to container %s: %w", target, container, relErr)
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false, false, fmt.Errorf("%s is not strictly below container %s", target, container)
	}

	root, err := os.OpenRoot(container)
	if err != nil {
		if os.IsNotExist(err) {
			return false, false, nil
		}
		return false, false, fmt.Errorf("open container %s: %w", container, err)
	}
	defer root.Close()

	info, statErr := root.Lstat(rel)
	if statErr != nil {
		if os.IsNotExist(statErr) {
			return false, false, nil
		}
		// An intermediate symlink escaping container fails here, and that escape is refused.
		return false, false, statErr
	}

	wasDir = info.IsDir()
	if wasDir && recursive {
		err = root.RemoveAll(rel)
	} else {
		err = root.Remove(rel)
	}
	if err != nil && !os.IsNotExist(err) {
		return false, false, err
	}
	return true, wasDir, nil
}

// removePath removes the file or directory req.target after checking req, and tolerates an already-absent target.
// It appends KindPathRemoved to rec, with detail "recursive" for a directory and "single" otherwise;
// an absent target records nothing.
func removePath(rec *Mutations, req pathRequest) error {
	if err := checkPathRequest(req); err != nil {
		return err
	}

	removed, wasDir, err := removeContainedPath(req.container, req.target, true)
	if err != nil {
		return fmt.Errorf("remove %s: %w", req.target, err)
	}
	if !removed {
		return nil
	}

	detail := "single"
	if wasDir {
		detail = "recursive"
	}
	rec.Append(fabriclayout.KindPathRemoved, req.target, detail)
	return nil
}

// leftoverRemoveAttempts bounds the removal of a leftover worktree directory: the first try and two retries.
const leftoverRemoveAttempts = 3

// leftoverSeam holds the injectable steps of a leftover worktree removal; a nil step means production.
type leftoverSeam struct {
	remove func(container, target string) (removed, wasDir bool, err error)
	sleep  func(delay time.Duration)
	// refill runs on target after a clean `git worktree remove`.
	refill func(target string)
}

// removeWorktreeLeftover removes a worktree directory still on disk after `git worktree remove` deregistered it.
// No check runs: the caller's git run passed the gate's checks on this same target.
// A late writer can make a removal fail, so a failed removal is retried after one second, then two;
// any other failure is returned at once.
// A removal appends KindPathRemoved for target to rec.
func removeWorktreeLeftover(rec *Mutations, container, target string, seam leftoverSeam) error {
	remove := seam.remove
	if remove == nil {
		remove = func(container, target string) (bool, bool, error) {
			return removeContainedPath(container, target, true)
		}
	}
	sleep := seam.sleep
	if sleep == nil {
		sleep = time.Sleep
	}

	var err error
	for attempt := 0; attempt < leftoverRemoveAttempts; attempt++ {
		if attempt > 0 {
			sleep(time.Duration(attempt) * time.Second)
		}
		var removed, wasDir bool
		removed, wasDir, err = remove(container, target)
		if err == nil {
			if removed {
				detail := "single"
				if wasDir {
					detail = "recursive"
				}
				rec.Append(fabriclayout.KindPathRemoved, target, detail)
			}
			return nil
		}
		if !isLateWriterError(err) {
			break
		}
	}
	return fmt.Errorf("remove %s: %w", target, err)
}

// finishGitWorktreeRemoval completes a `git worktree remove` of target run from repoDir, whose error is gitErr.
// A directory left on disk is removed under container in two cases:
// git exited cleanly (a late writer refilled it), or git failed after dropping the registration.
// A nil error then means the worktree is gone.
// Every other outcome returns gitErr unchanged.
func finishGitWorktreeRemoval(rec *Mutations, repoDir, container, target string, gitErr error, seam leftoverSeam) error {
	if gitErr == nil {
		if seam.refill != nil {
			seam.refill(target)
		}
	} else {
		var gitRunErr *gitexec.GitError
		if !errors.As(gitErr, &gitRunErr) {
			return gitErr
		}
		// An unlistable repository proves nothing about target, so target is treated as registered.
		// The recursive delete needs proof that git dropped the registration.
		entries, listErr := List(repoDir)
		if listErr != nil || fabriccore.WorktreeListsLinked(entries, target) {
			return gitErr
		}
	}
	if !pathPresent(target) {
		return gitErr
	}
	if err := removeWorktreeLeftover(rec, container, target, seam); err != nil {
		if gitErr != nil {
			return fmt.Errorf("git worktree remove %s deregistered it and failed (%v), and finishing the directory's removal failed: %w", target, gitErr, err)
		}
		return fmt.Errorf("git worktree remove %s succeeded, but the directory was refilled on disk and finishing its removal failed; it is no longer a worktree, so stop whatever refills it and delete it by hand; a pair that remains is then removed by running remove again: %w", target, err)
	}
	return nil
}

// RemoveStrayTaskPath deletes the stray directory at slug's task worktree path and reports whether it deleted anything.
// A stray directory is one no registered linked worktree owns.
// The caller's ownership proof is its own knowledge that a pair of slug stood there.
// It refuses a registered linked worktree and a directory holding a `.git` entry.
// No dirtiness check runs and no force applies, since what stands there is no worktree.
// A delete that fails after the late-writer retries returns an error wrapping ErrStrayPathKept and leaves the path.
func (t *Topology) RemoveStrayTaskPath(l *lymcwd.Location, slug string) (bool, error) {
	if err := validateWorktreeSlug(slug, t.cfg.Dirs()); err != nil {
		return false, err
	}
	if err := refusePrimeSlug(l, slug); err != nil {
		return false, err
	}
	target := WorktreePath(l, slug)
	if !pathPresent(target) {
		return false, nil
	}
	entries, err := List(l.WorktreePath())
	if err != nil {
		return false, fmt.Errorf("list the worktrees to judge %s: %w", target, err)
	}
	if fabriccore.WorktreeListsLinked(entries, target) {
		return false, fmt.Errorf("%s is a registered worktree, so it is a pair to remove and not a stray directory", target)
	}
	if pathPresent(filepath.Join(target, ".git")) {
		return false, fmt.Errorf("%s holds a .git entry, so it is a repository of its own and fabric leaves it alone; save anything worth keeping from it, then delete it", target)
	}
	if err := removeWorktreeLeftover(NewMutations(l.HubPath), l.HubPath, target, t.leftover); err != nil {
		return false, fmt.Errorf("%w: %w; way forward: stop whatever writes into it, such as a build or language server, then delete it", ErrStrayPathKept, err)
	}
	return true, nil
}

// ignoredTaskPathDeletable reports whether the directory at target, a task worktree path, holds only files git ignores.
// It deletes nothing.
// The proof is git's own answer for the repository checked out at l.
// It reports false for a registered worktree, a directory holding a `.git` entry at any depth,
// and a file git does not ignore.
// A step that fails proves nothing, so it reports false and logs the failure.
func ignoredTaskPathDeletable(reader *snapshotReader, l *lymcwd.Location, target string) bool {
	keep := func(cause error) bool {
		logger.Warn("fabricengine: the files at a task worktree path could not be judged as git-ignored, so the path is kept", "path", target, "cause", cause)
		return false
	}
	info, err := os.Lstat(target)
	if err != nil {
		return keep(err)
	}
	if !info.IsDir() {
		return false
	}
	entries, err := List(l.WorktreePath())
	if err != nil {
		return keep(fmt.Errorf("list the worktrees: %w", err))
	}
	if fabriccore.WorktreeListsLinked(entries, target) {
		return false
	}
	files, holdsRepository, err := filesUnderTaskPath(target)
	if err != nil {
		return keep(err)
	}
	if holdsRepository {
		return false
	}
	ignored, err := ignoresEveryPath(reader.repo(l.WorktreePath()), files)
	if err != nil {
		return keep(err)
	}
	return ignored
}

// removeIgnoredTaskPath deletes the directory at target that ignoredTaskPathDeletable approved.
// No dirtiness check runs.
// A delete that fails after the retries returns an error wrapping ErrStrayPathKept and leaves the path on disk.
func (t *Topology) removeIgnoredTaskPath(rec *Mutations, hubPath, target string) error {
	if err := removeWorktreeLeftover(rec, hubPath, target, t.leftover); err != nil {
		return fmt.Errorf("%w: %w; way forward: stop whatever writes into it, such as a build or language server, then delete it", ErrStrayPathKept, err)
	}
	return nil
}

// filesUnderTaskPath returns the slash paths, relative to root, of every non-directory under root.
// It stops at the first `.git` entry and reports it as holdsRepository.
func filesUnderTaskPath(root string) (files []string, holdsRepository bool, err error) {
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.Name() == ".git" {
			holdsRepository = true
			return filepath.SkipAll
		}
		if entry.IsDir() {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, false, fmt.Errorf("list the files under %s: %w", root, err)
	}
	return files, holdsRepository, nil
}

// ignoresEveryPath reports whether git ignores every path in rels, relative to the root of worktree.
// A tracked path is never ignored, and an empty rels is ignored vacuously.
func ignoresEveryPath(worktree *gitrepo.Repo, rels []string) (bool, error) {
	if len(rels) == 0 {
		return true, nil
	}
	paths, err := worktree.IgnoredPaths(rels, gitrepo.IgnoreQuery{})
	if err != nil {
		return false, err
	}
	ignored := make(map[string]bool, len(paths))
	for _, path := range paths {
		ignored[path] = true
	}
	for _, rel := range rels {
		if !ignored[rel] {
			return false, nil
		}
	}
	return true, nil
}

// removeGitWorktree runs the gate, then git worktree remove [--force] from repoDir.
// It returns git's error unwrapped, so a caller recovers the exit code and stderr with errors.As.
// It appends KindWorktreeRemoved to rec only when git succeeded.
func removeGitWorktree(rec *Mutations, req pathRequest, repoDir string) error {
	if checkErr := checkPathRequest(req); checkErr != nil {
		return checkErr
	}

	args := []string{"worktree", "remove"}
	if req.force {
		args = append(args, "--force")
	}
	args = append(args, req.target)

	_, err := gitexec.Run(args, repoDir)
	if err == nil {
		rec.Append(fabriclayout.KindWorktreeRemoved, req.target, "")
	}
	return err
}

// pruneWorktreeRegistrations runs `git worktree prune` from repoDir.
// No check runs: git prunes only registrations whose directory is gone, which hold no work.
// It records nothing.
func pruneWorktreeRegistrations(repoDir string) error {
	_, err := gitexec.Run([]string{"worktree", "prune"}, repoDir)
	return err
}

// unstageTree removes every index entry under root, a repository-relative slash path, of the checkout at repoDir.
// It leaves the files on disk.
// Its caller holds the weft write lock and checks nothing more.
func unstageTree(repoDir, root string) error {
	_, err := gitexec.Run([]string{"rm", "-r", "--cached", "-q", "--", root}, repoDir)
	return err
}

// readHeadIntoIndex replaces the index of the checkout at dir with HEAD's tree, leaving the working tree alone.
// With merge, entries whose stat data still matches keep it, as `read-tree -m` does.
// Its caller runs it on a worktree with nothing staged.
func readHeadIntoIndex(dir string, merge bool) error {
	args := []string{"read-tree", "HEAD"}
	if merge {
		args = []string{"read-tree", "-m", "HEAD"}
	}
	_, err := gitexec.Run(args, dir)
	return err
}

// writeIndexToWorktree writes every index entry of the checkout at dir to its working tree.
// Its caller runs it on a worktree with no files yet.
func writeIndexToWorktree(dir string) error {
	_, err := gitexec.Run([]string{"checkout-index", "-a", "-u"}, dir)
	return err
}

// deleteLocalRef deletes the full ref name ref of the repository at repoDir, whatever it points at.
// Its caller deletes only a ref of a removed pair.
func deleteLocalRef(repoDir, ref string) error {
	_, err := gitexec.Run([]string{"update-ref", "-d", ref}, repoDir)
	return err
}

// updateLocalRef points the full ref name ref of the repository at repoDir at target, whatever it pointed at before.
// Its caller writes only the held-records ref of a run.
func updateLocalRef(repoDir, ref, target string) error {
	_, err := gitexec.Run([]string{"update-ref", ref, target}, repoDir)
	return err
}

// checkoutClean runs git checkout with args in dir, refusing a worktree that holds any uncommitted or untracked file.
// repo is the handle on dir.
func checkoutClean(repo *gitrepo.Repo, dir string, args ...string) error {
	dirty, err := allDirtyPaths(repo, dir)
	if err != nil {
		return err
	}
	if len(dirty) > 0 {
		return fmt.Errorf("fabricengine: %s has uncommitted changes, so nothing is checked out: %s", dir, strings.Join(dirty, ", "))
	}
	if _, err := gitexec.Run(append([]string{"checkout"}, args...), dir); err != nil {
		return fmt.Errorf("fabricengine: git checkout %s in %s: %w", strings.Join(args, " "), dir, err)
	}
	return nil
}

// switchWorktree switches the checkout at dir to the existing branch and records the switch.
// git overwrites an ignored file in its way and refuses a switch that would lose a tracked change, so no check runs.
func switchWorktree(rec *Mutations, dir, branch string) error {
	if _, err := gitexec.Run([]string{"switch", branch}, dir); err != nil {
		return err
	}
	rec.Append(fabriclayout.KindWorktreeSwitched, dir, branch)
	return nil
}

// checkoutNewBranchFrom creates branch at start in the checkout at repoDir and checks it out, its upstream set to start.
// Its caller runs it on a records checkout the clone just made, which holds no work.
func checkoutNewBranchFrom(repoDir, branch, start string) error {
	_, err := gitexec.Run([]string{"checkout", "-b", branch, start}, repoDir)
	return err
}

func sideName(store fabriccore.Store) string {
	if store == fabriccore.StoreCode {
		return "warp"
	}
	return "weft"
}

// pathOwnershipOf returns the ownership the gate checks action's target against.
// An action naming no proof gets the zero ownership, which the gate refuses.
func (env *runEnv) pathOwnershipOf(action fabriccore.Action, repoDir string) pathOwnership {
	switch action.Owner {
	case fabriccore.OwnedRegistered:
		return ownedRegisteredLinkedWorktree(repoDir)
	case fabriccore.OwnedCreated:
		tok := env.tokens.path(action.Path)
		if tok.worktree {
			return ownedFreshlyCreatedWorktree(tok)
		}
		return ownedFreshlyCreatedPath(tok)
	}
	return pathOwnership{}
}

// pathDirtinessOf returns the dirtiness check the gate runs for action.
// An action naming none gets the zero dirtiness, which the gate refuses.
func pathDirtinessOf(reader *snapshotReader, action fabriccore.Action) pathDirtiness {
	switch action.Dirt {
	case fabriccore.DirtyTracked:
		return dirtyScopeTracked(reader.repo(action.Path))
	case fabriccore.DirtyNone:
		return dirtinessNA("the target is this verb call's own creation, which holds no work")
	}
	return pathDirtiness{}
}

// runWorktreeRemove removes the worktree at action.Path from its store's repository through the gate.
// Under Fallback, the directory is removed directly when git declines a worktree the repository still registers.
// That removal uses the same request.
// A registration that vanished after the ownership check, say to a concurrent prune, deletes nothing:
// an unregistered path is never fabric's to remove.
func runWorktreeRemove(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if action.Slug != "" {
		return runPairWorktreeRemove(env, action)
	}
	repoDir, err := env.storeDir(action.Store)
	if err != nil {
		return fabriccore.Produced{}, err
	}
	side := sideName(action.Store)
	req := pathRequest{
		what:      "remove " + side + " worktree",
		container: env.location.HubPath,
		target:    action.Path,
		ownership: env.pathOwnershipOf(action, repoDir),
		dirtiness: pathDirtinessOf(env.reader, action),
		force:     action.Force,
	}
	err = removeGitWorktree(env.rec, req, repoDir)
	if err == nil || !action.Fallback {
		return fabriccore.Produced{}, err
	}
	var gitErr *gitexec.GitError
	if !errors.As(err, &gitErr) {
		// git never ran, or the gate refused before it could: destroy nothing.
		return fabriccore.Produced{}, fmt.Errorf("git worktree remove: %w", err)
	}
	if !isRegisteredLinkedWorktreeIn(repoDir, action.Path) {
		return fabriccore.Produced{}, fmt.Errorf(
			"git refused to remove %s worktree %q (git exit %d): %s; it is no longer a linked worktree of %s, so fabric will not delete the directory itself",
			side, action.Path, gitErr.ExitCode, strings.TrimSpace(gitErr.Stderr), repoDir)
	}
	if removeErr := removePath(env.rec, req); removeErr != nil {
		return fabriccore.Produced{}, fmt.Errorf("remove %s worktree %q failed (git exit %d); fallback cleanup also failed: %w", side, action.Path, gitErr.ExitCode, removeErr)
	}
	return fabriccore.Produced{}, nil
}

// runPairWorktreeRemove tears down the worktree of the action's pair in its store, with Force discarding its changes.
// The code worktree at Path loses its fabric links first.
// The run produces the links swept and whether its path was present right after its removal.
// The records worktree goes with its local branch Ref.
func runPairWorktreeRemove(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	rec, l, slug := env.rec, env.location, action.Slug
	if action.Store == fabriccore.StoreRecords {
		if err := removeWeftWorktree(rec, env.reader, l, slug, action.Ref, action.Force, true, env.topology.leftover); err != nil {
			return fabriccore.Produced{}, fmt.Errorf(
				"warp worktree removed, but weft teardown failed and the weft worktree remains at %s: %w",
				RecordsWorktreePath(l, slug), err)
		}
		return fabriccore.Produced{}, nil
	}

	pairLocation, err := lymcwd.NamedWorktree(l.HubPath, slug)
	if err != nil {
		return fabriccore.Produced{}, fmt.Errorf("read the anchor of %q: %w", slug, err)
	}
	var produced fabriccore.Produced
	// Sweep the anchored directory, not the worktree root, and only links fabric created there:
	// a root sweep would delete the user's own symlinks too.
	// The scratch link is no junction, so unlinkScratchLink removes it separately.
	if scannedNames, scanErr := scanOnDiskJunctionNames(pairLocation, slug); scanErr == nil {
		ownedNames := withoutScratchLink(scannedNames)
		removeErr := removeWarpJunction(rec, pairLocation, slug, ownedNames)
		if err := surfaceRefusal(removeErr); err != nil {
			return produced, err
		}
		if removeErr == nil {
			produced.LinksRemoved = len(ownedNames)
		}
	}
	if err := surfaceRefusal(unlinkScratchLink(rec, pairLocation, slug)); err != nil {
		return produced, err
	}
	if err := removeWarpWorktreeDir(rec, env.reader, l, action.Path, action.Force, env.topology.leftover); err != nil {
		return produced, err
	}
	// Read before the sibling's removal, so a path a late writer refills later still counts as removed.
	produced.PathLeft = pathPresent(action.Path)
	return produced, nil
}

// runLeftoverRemove removes the directory at the action's Path that a late writer refilled after its worktree's removal.
// The run's own removal of the registered worktree is the ownership proof.
// An absent path and a registered worktree are left alone.
// A directory not removed fails with an error wrapping ErrStrayPathKept.
func runLeftoverRemove(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if removeAfterTeardownHook != nil {
		removeAfterTeardownHook()
	}
	repoDir, err := env.storeDir(action.Store)
	if err != nil {
		return fabriccore.Produced{}, err
	}
	target := action.Path
	if !pathPresent(target) || isRegisteredLinkedWorktreeIn(repoDir, target) {
		return fabriccore.Produced{}, nil
	}
	if err := removeWorktreeLeftover(env.rec, env.location.HubPath, target, env.topology.leftover); err != nil {
		logger.Warn("fabricengine: a directory refilled at a removed task worktree's path was not deleted", "slug", action.Slug, "path", target, "error", err)
		return fabriccore.Produced{}, fmt.Errorf("%w: the pair of %q is removed, but %s was refilled after its removal and deleting it failed: %w; way forward: stop whatever writes into it, such as a build or language server, then delete it",
			ErrStrayPathKept, action.Slug, target, err)
	}
	return fabriccore.Produced{}, nil
}

// branchOwnershipOf returns the ownership the gate checks action's branch against.
// An action naming no proof gets the zero ownership, which the gate refuses.
func (env *runEnv) branchOwnershipOf(action fabriccore.Action) branchOwnership {
	switch action.Owner {
	case fabriccore.OwnedManaged:
		return ownedManagedBranch(env.reader, env.location)
	case fabriccore.OwnedPairCode:
		return ownedPairWarpBranch(action.Ref, action.Parent)
	case fabriccore.OwnedCreated:
		return ownedCreatedBranch(env.reader, env.location, env.tokens.branch(action.Ref))
	case fabriccore.OwnedPairRecords:
		return ownedPairWeftBranch(env.reader, env.location, action.CodeBranch)
	}
	return branchOwnership{}
}

// branchDirtinessOf returns the dirtiness check the gate runs for action's branch in repo;
// an action naming none gets the zero dirtiness, which the gate refuses.
func branchDirtinessOf(repo *gitrepo.Repo, action fabriccore.Action) branchDirtiness {
	switch action.Dirt {
	case fabriccore.DirtyCheckedOut:
		return dirtyCheckedOutBranch()
	case fabriccore.DirtyUnlandedRemoteTip:
		return dirtyUnlandedRemoteTip(repo, action.LandedOn)
	case fabriccore.DirtyUnlandedWork:
		return dirtyUnlandedWork(repo, action.LandedOn)
	case fabriccore.DirtyArchived:
		if action.Origin {
			return dirtyArchivedOnRemote(action.Tag)
		}
		return dirtyArchivedTip(repo, action.Tag)
	}
	return branchDirtiness{}
}

// runRefDelete deletes the action's branch through the gate, in its store's repository or, with Origin, on origin.
// A delete on origin is leased to Expect when set, and produces whether origin held the branch and a lost lease.
// A gate refusal produces its reason beside the failure.
// With Tracking it deletes only the tracking ref of the branch Ref in the checkout at Path.
func runRefDelete(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if action.Tracking {
		return fabriccore.Produced{}, dropTrackingRefOfEndedBranch(env.reader.repo(action.Path), action.Path, action.Ref)
	}
	repoDir, err := env.storeDir(action.Store)
	if err != nil {
		return fabriccore.Produced{}, err
	}
	side := sideName(action.Store)
	repo := env.reader.repo(repoDir)
	produced := fabriccore.Produced{Reached: true}
	if action.Origin {
		if action.Store == fabriccore.StoreRecords && removeBeforeWeftDeleteHook != nil {
			removeBeforeWeftDeleteHook()
		}
		produced.Deleted, err = deleteRemoteBranch(env.rec, repo, remoteBranchRequest{
			what:      "delete " + side + " branch on remote",
			repoDir:   repoDir,
			remote:    originRemoteName,
			branch:    action.Ref,
			ownership: env.branchOwnershipOf(action),
			dirtiness: branchDirtinessOf(repo, action),
			leaseSHA:  action.Expect,
		})
		produced.LeaseLost = errors.Is(err, gitrepo.ErrLeaseRejected)
	} else {
		err = deleteBranch(env.rec, branchRequest{
			what:      "delete " + side + " branch",
			repoDir:   repoDir,
			branch:    action.Ref,
			ownership: env.branchOwnershipOf(action),
			dirtiness: branchDirtinessOf(repo, action),
		})
		if err != nil {
			err = fmt.Errorf("delete %s branch %q failed: %w", side, action.Ref, err)
		}
	}
	// An undo's error is never returned, so the log is what makes a branch left behind visible.
	refusal, refused := RefusalOf(err)
	switch {
	case refused:
		produced.Refusal = refusal.Reason
		if action.Undo {
			logger.Warn("fabricengine: an undo's branch deletion was refused by the destructive gate", "branch", action.Ref, "check", string(refusal.Check))
		}
	case err != nil && action.Undo:
		logger.Warn("fabricengine: an undo's branch deletion failed", "branch", action.Ref, "error", err)
	}
	return produced, err
}

// runHubReset removes the hub standing at the action's Path, once it is established as a hub, for the clone Clone spells.
// An absent path is left alone.
func runHubReset(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	return fabriccore.Produced{}, resetHub(env.rec, env.reader, filepath.Dir(action.Path), action.Path, *action.Clone)
}

// runHubTeardown removes the half-built hub at the action's Path through the gate, on the token its creation kept.
// The hub pattern is no proof here: early failures precede any board or records sibling, so it would refuse the hub.
func runHubTeardown(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	err := removePath(env.rec, pathRequest{
		what:      "teardown hub",
		container: filepath.Dir(action.Path),
		target:    action.Path,
		ownership: env.pathOwnershipOf(action, ""),
		dirtiness: pathDirtinessOf(env.reader, action),
	})
	if err != nil {
		return fabriccore.Produced{}, fmt.Errorf("remove the half-built hub at %s: %w", action.Path, err)
	}
	return fabriccore.Produced{}, nil
}

// runStrayPathRemove deletes the directory of ignored output at the task worktree path Path.
// The earlier judgement can be a network round old, so the path is judged again just before the delete.
func runStrayPathRemove(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if !ignoredTaskPathDeletable(env.reader, env.location, action.Path) {
		return fabriccore.Produced{}, &ErrTaskPathTaken{Path: action.Path}
	}
	if err := env.topology.removeIgnoredTaskPath(env.rec, env.location.HubPath, action.Path); err != nil {
		return fabriccore.Produced{}, err
	}
	logger.Info("fabricengine: deleted a directory of git-ignored output at the task worktree path", "path", action.Path)
	return fabriccore.Produced{}, nil
}

func runMoveRecordRemove(_ *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	return fabriccore.Produced{}, RemoveMoveRecord(action.Path)
}

// runRecordsWorktreeUndo removes the records worktree of the new pair Slug, with Force, and the branch Ref when set.
// Nothing is deleted on origin, where the run pushed nothing.
func runRecordsWorktreeUndo(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	at, err := env.pairAt(action)
	if err != nil {
		return fabriccore.Produced{}, err
	}
	return fabriccore.Produced{}, removeWeftWorktree(env.rec, env.reader, at, action.Slug, action.Ref, action.Force, action.Ref != "", env.topology.leftover)
}

// runJunctionsUnwire removes the junctions of the new pair Slug.
// An unreadable repo-wide config gives no names, which removes nothing rather than guessing a wiring set.
func runJunctionsUnwire(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	names, err := RepoWiredNames(env.location)
	if err != nil {
		names = nil
	}
	at, err := env.pairAt(action)
	if err != nil {
		return fabriccore.Produced{}, err
	}
	return fabriccore.Produced{}, removeWarpJunction(env.rec, at, action.Slug, names)
}

func runDropLocal(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	_, err := DropLocal(env.rec, env.reader, env.location, action.Ref)
	return fabriccore.Produced{}, err
}

// runTakeoverReplay moves the branch of the records worktree at the action's Path back to SHA, dropping the entry commit.
// It then replays Commits onto origin's tip Ref.
// The gate refuses while a path of Paths holds an uncommitted change.
func runTakeoverReplay(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	repo := env.reader.repo(action.Path)
	req := replayRequest(repo, action.Path, ownedWarpCheckout(action.Path), action.Paths)
	if err := dropTakeoverEntryAndReplayOnto(env.rec, env.reader, req, repo, action.SHA, action.Ref, action.Commits); err != nil {
		return fabriccore.Produced{}, fmt.Errorf("replay this machine's other commits of %s onto origin's tip: %w", action.Path, err)
	}
	return fabriccore.Produced{}, nil
}

func runTakeoverEntryDrop(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	repo := env.reader.repo(action.Path)
	req := replayRequest(repo, action.Path, ownedWarpCheckout(action.Path), nil)
	return fabriccore.Produced{}, dropTakeoverEntryAndReplayOnto(env.rec, env.reader, req, repo, action.SHA, action.SHA, nil)
}

// runJunctionRemove removes the stale junction Ref from the code worktree of the pair Slug through the gate.
// It then removes the junction's exclude entry.
// A failed removal keeps the exclude entry, or the junction still on disk would show as untracked dirt.
func runJunctionRemove(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	slug, name := action.Slug, action.Ref
	pair, err := env.namedPair(slug)
	if err != nil {
		return fabriccore.Produced{}, err
	}
	if err := removeWarpJunction(env.rec, pair, slug, []string{name}); err != nil {
		var refusal *destructiveRefusal
		if errors.As(err, &refusal) {
			logger.Warn("fabricengine: stale-junction removal refused", "worktree", slug, "junction", name, "error", refusal.Error())
		} else {
			logger.Warn("fabricengine: stale-junction removal failed", "worktree", slug, "junction", name, "error", err.Error())
		}
		return fabriccore.Produced{}, err
	}
	_, _ = unseedGitExclude(env.rec, env.reader, pair, slug, []string{name}, false)
	return fabriccore.Produced{}, nil
}

// removeLink runs the gate, then removes the link req.target.
// The removal is rooted at req.container, so a symlink planted in the link's ancestry is refused at act time.
// It appends KindLinkRemoved to rec only when the link was there.
func removeLink(rec *Mutations, req pathRequest) error {
	if err := checkPathRequest(req); err != nil {
		return err
	}

	removed, _, err := removeContainedPath(req.container, req.target, false)
	if err != nil {
		return fmt.Errorf("remove link %s: %w", req.target, err)
	}
	if removed {
		rec.Append(fabriclayout.KindLinkRemoved, req.target, "")
	}
	return nil
}

// repointLink removes a drifted or dangling link so the caller can recreate it.
// It enforces containment and ownership and declares dirtiness not applicable; being a repair, it takes no force.
// It records only removeLink's entry, since a re-point is a removal plus the caller's creation.
func repointLink(rec *Mutations, what, container, target string, own pathOwnership) error {
	req := pathRequest{
		what:      what,
		container: container,
		target:    target,
		ownership: own,
		dirtiness: dirtinessNA("re-pointing a drifted or dangling link is repair, not teardown; there is no work to lose"),
		force:     false,
	}
	return removeLink(rec, req)
}

// deleteBranch runs the gate, then git branch -D from req.repoDir, and returns git's error unwrapped.
// It appends KindBranchDeleted to rec only when git succeeded.
// It uses AppendRef, since a branch is a ref and needs no hub-relative conversion.
func deleteBranch(rec *Mutations, req branchRequest) error {
	if checkErr := checkBranchRequest(req); checkErr != nil {
		return checkErr
	}

	_, err := gitexec.Run([]string{"branch", "-D", req.branch}, req.repoDir)
	if err == nil {
		rec.AppendRef(fabriclayout.KindBranchDeleted, req.branch, "")
	}
	return err
}

// deleteRemoteBranch runs the gate, then deletes the branch on the remote by its full ref name, and wraps nothing.
// A non-empty req.leaseSHA makes the delete leased.
// It appends KindRemoteBranchDeleted to rec via AppendRef only when the delete took effect;
// deleted is false for an already-absent branch, which is an idempotent success and records nothing.
// repo is the handle on req.repoDir that runs the push.
func deleteRemoteBranch(rec *Mutations, repo *gitrepo.Repo, req remoteBranchRequest) (deleted bool, err error) {
	if checkErr := checkRemoteBranchRequest(req); checkErr != nil {
		return false, checkErr
	}

	ns, err := originNamespaceAt(repo, req.repoDir)
	if err != nil {
		return false, err
	}
	if req.leaseSHA != "" {
		if err = repo.DeleteRemoteBranchLeased(req.remote, req.branch, req.leaseSHA, ns); err != nil {
			return false, err
		}
		rec.AppendRef(fabriclayout.KindRemoteBranchDeleted, req.branch, req.remote)
		return true, nil
	}

	deleted, err = repo.DeleteRemoteBranch(req.remote, req.branch, ns)
	if err == nil && deleted {
		rec.AppendRef(fabriclayout.KindRemoteBranchDeleted, req.branch, req.remote)
	}
	return deleted, err
}

// updateRemoteBranch runs the gate over req.pathReq, then the leased force push of the pair's own branch.
// It re-reads the checkout's branch first, so the parent branch is never moved.
// A lease that no longer holds returns a *leaseLostError, since the remote tip moved after the caller read it.
// It appends KindRemoteBranchUpdated to rec via AppendRef only once the push succeeded.
func updateRemoteBranch(rec *Mutations, req remoteBranchUpdateRequest) error {
	if err := checkPathRequest(req.pathReq); err != nil {
		return err
	}

	current, err := req.repo.CurrentBranch()
	if err != nil {
		return &destructiveRefusal{Check: CheckOwnership, What: req.pathReq.what, Target: req.branch, Reason: fmt.Sprintf("cannot read the branch checked out at %s: %v", req.pathReq.target, err)}
	}
	if current != req.branch || current == req.parentBranch {
		return &destructiveRefusal{Check: CheckOwnership, What: req.pathReq.what, Target: req.branch, Reason: fmt.Sprintf("%s has %q checked out, not the pair's own branch %q", req.pathReq.target, current, req.branch)}
	}

	err = req.repo.UpdateRemoteBranchLeased(req.remote, req.branch, req.sha, req.leaseSHA, gitrepo.RefNamespace{})
	switch {
	case errors.Is(err, gitrepo.ErrLeaseRejected):
		return &leaseLostError{message: fmt.Sprintf("the remote task branch %s moved while this reset ran, so it may now hold commits this checkout lacks; %s", req.branch, fabriccore.RemoteDivergenceWayForward(req.remote, req.branch))}
	case err != nil:
		return fmt.Errorf("moving the remote task branch %s to %s failed: %w; way forward: re-run this reset once the remote is reachable", req.branch, req.sha, err)
	}
	rec.AppendRef(fabriclayout.KindRemoteBranchUpdated, req.remote+"/"+req.branch, req.sha)
	return nil
}

// leaseLostError is updateRemoteBranch's refusal for a lease that no longer holds.
// It wraps gitrepo.ErrLeaseRejected so a caller tells it from a failed move.
type leaseLostError struct {
	message string
}

// Error returns the divergence advice.
func (e *leaseLostError) Error() string { return e.message }

// Unwrap returns gitrepo.ErrLeaseRejected.
func (e *leaseLostError) Unwrap() error { return gitrepo.ErrLeaseRejected }

// seedPushHook, when non-nil, is called with the origin ref about to be pushed, before each push of pushCloneSeed.
var seedPushHook func(ref string)

// checkSeedPush runs the destructive gate for one origin ref of a seed push or its restore.
// The hub must be the directory this clone created.
// The ref must be the prime's records branch or the board branch, leased at a tip this seed knows.
// lease is the tip the act is leased on, and pushedTip the tip the seed pushed to branch, empty before it did.
func checkSeedPush(seed *cloneSeed, branch, lease, pushedTip string) error {
	req := pathRequest{
		what:      "push the --single-repo seed",
		container: seed.container,
		target:    seed.hubPath,
		slug:      nil,
		ownership: ownedFreshlyCreatedPath(seed.hubTok),
		dirtiness: dirtinessNA("an origin ref carries no checkout file"),
		force:     false,
	}
	if err := checkPathRequest(req); err != nil {
		return err
	}
	leaseKnown := false
	switch branch {
	case seed.recordsBranch:
		leaseKnown = lease == seed.observedTip || (pushedTip != "" && lease == pushedTip)
	case fabriclayout.OneRepositoryBoardBranch:
		leaseKnown = lease == "" || (pushedTip != "" && lease == pushedTip)
	}
	if !leaseKnown {
		return &destructiveRefusal{Check: CheckOwnership, What: req.what, Target: branch, Reason: fmt.Sprintf("%s is not a ref of this seed, or its lease %q is not a tip the seed knows", branch, lease)}
	}
	return nil
}

// pushCloneSeed pushes a --single-repo clone's records branch and then its board to origin's records namespace.
// The records branch is leased on the tip the precondition check observed, or on its absence.
// The board goes last, leased on absence: it is the key by which a layout is detected, so it lands only whole.
// A failed push removes the hub, after returning a landed records push to what the check observed.
// A push that ended without origin's answer may still land, so origin's ref is read before anything is rolled back:
// a ref at the seed's tip is withdrawn;
// a ref origin may hold keeps the hub;
// a board at another tip is another hub's and is left alone.
func pushCloneSeed(rec *Mutations, reader *snapshotReader, seed *cloneSeed) error {
	ns := oneRepositoryNamespace()
	records := reader.repo(seed.recordsPath)

	fail := func(cause error, recordsTip string) error {
		if recordsTip != "" {
			if restoreErr := restoreSeededRecordsBranch(records, seed, recordsTip); restoreErr != nil {
				cause = fmt.Errorf("%w; restoring the records branch %s on origin also failed: %v", cause, seed.recordsBranch, restoreErr)
			} else {
				cause = fmt.Errorf("the records branch was returned to what origin held before; %w", cause)
			}
		}
		return teardownHub(rec, seed.container, seed.hubPath, seed.hubTok, cause)
	}

	recordsTip, err := records.RefSHA("refs/heads/" + seed.recordsBranch)
	if err != nil {
		return fail(fmt.Errorf("read the records branch %s to seed it: %w", seed.recordsBranch, err), "")
	}
	boardTip, err := reader.repo(seed.boardDir).CurrentSHA()
	if err != nil {
		return fail(fmt.Errorf("read the board to seed it: %w", err), "")
	}

	if err := checkSeedPush(seed, seed.recordsBranch, seed.observedTip, ""); err != nil {
		return err
	}
	if seed.observedTip != "" {
		// The seed replaces the branch origin holds, and a failed seed moves it back to that tip.
		// The tip's objects reach this store only if fetched before the push.
		if err := records.Fetch(); err != nil {
			return fail(fmt.Errorf("fetch the records branch %s that the seed replaces: %w", seed.recordsBranch, err), "")
		}
	}
	if seedPushHook != nil {
		seedPushHook(ns.Branch(seed.recordsBranch))
	}
	if err := records.UpdateRemoteBranchLeased(originRemoteName, seed.recordsBranch, recordsTip, seed.observedTip, ns); err != nil {
		if fabriccore.SeedPushMayHaveLanded(seedPushFailureOf(err)) {
			restoreRecords := func() error { return restoreSeededRecordsBranch(records, seed, recordsTip) }
			keep, cause := settleUnansweredSeedPush(records, seed, false, recordsTip, restoreRecords, err)
			if keep != nil {
				return keep
			}
			err = cause
		}
		return fail(seedPushCause("records branch", false, err), "")
	}
	rec.AppendRef(fabriclayout.KindRemoteBranchUpdated, originRemoteName+"/"+seed.recordsBranch, recordsTip)

	if err := checkSeedPush(seed, fabriclayout.OneRepositoryBoardBranch, "", ""); err != nil {
		return fail(err, recordsTip)
	}
	if seedPushHook != nil {
		seedPushHook(ns.Branch(fabriclayout.OneRepositoryBoardBranch))
	}
	if err := records.UpdateRemoteBranchLeased(originRemoteName, fabriclayout.OneRepositoryBoardBranch, boardTip, "", ns); err != nil {
		if fabriccore.SeedPushMayHaveLanded(seedPushFailureOf(err)) {
			deleteBoard := func() error { return deleteSeededBoard(records, seed, boardTip) }
			keep, cause := settleUnansweredSeedPush(records, seed, true, boardTip, deleteBoard, err)
			if keep != nil {
				return keep
			}
			err = cause
		}
		return fail(seedPushCause("board", true, err), recordsTip)
	}
	rec.AppendRef(fabriclayout.KindRemoteBranchUpdated, originRemoteName+"/"+fabriclayout.OneRepositoryBoardBranch, boardTip)

	for _, branch := range []string{fabriclayout.OneRepositoryBoardBranch, seed.recordsBranch} {
		if err := records.SetBranchUpstream(branch, originRemoteName, ns.Branch(branch)); err != nil {
			return fmt.Errorf("set the upstream of the branch %s after seeding origin: %w; "+
				"way forward: origin now holds the seeded hub, so run `lym fabric clone <url>` to join it, "+
				"or set branch.%s.remote and branch.%s.merge in the records store by hand", branch, err, branch, branch)
		}
	}
	return nil
}

func seedPushFailureOf(cause error) fabriccore.SeedPushFailure {
	failure := fabriccore.SeedPushFailure{
		LeaseLost:   errors.Is(cause, gitrepo.ErrLeaseRejected),
		AuthRefused: errors.Is(cause, gitrepo.ErrPushAuthRefused),
	}
	var gitErr *gitexec.GitError
	if errors.As(cause, &gitErr) {
		failure.GitRan, failure.Stalled, failure.Killed, failure.Stderr = true, gitErr.Stalled, gitErr.ExitCode == -1, gitErr.Stderr
	}
	return failure
}

// settleUnansweredSeedPush handles a seed push that ended without origin's answer.
// It runs the reads and the withdrawal that fabriccore asks for.
// board names the board's push, otherwise it is the records branch's.
// pushedTip is the tip the seed pushed, withdraw the act that takes it off origin, and cause the push's error.
// keep is the error to stop on with the hub kept; otherwise rollBack is the error the seed rolls back with.
// rollBack matches gitrepo.ErrLeaseRejected when another clone's board stands.
// records is the handle on the seed's records store, which lists origin.
func settleUnansweredSeedPush(records *gitrepo.Repo, seed *cloneSeed, board bool, pushedTip string, withdraw func() error, cause error) (keep, rollBack error) {
	ns := oneRepositoryNamespace()
	branch := seed.recordsBranch
	if board {
		branch = fabriclayout.OneRepositoryBoardBranch
	}
	facts := fabriccore.UnansweredSeedPush{
		Board:       board,
		Ref:         ns.Branch(branch),
		RecordsRef:  ns.Branch(seed.recordsBranch),
		HubPath:     seed.hubPath,
		RecordsPath: seed.recordsPath,
		PushedTip:   pushedTip,
		ObservedTip: seed.observedTip,
		Cause:       cause,
	}
	for {
		verdict := fabriccore.JudgeUnansweredSeedPush(facts)
		switch verdict.Step {
		case fabriccore.SeedPushListOrigin:
			listing, err := records.ListRemote(originRemoteName, gitrepo.RemoteQuery{Patterns: []string{facts.Ref}})
			facts.ListRead, facts.ListError = true, err
			if err == nil {
				facts.ListedTip, _ = listing.Tip(facts.Ref)
			}
		case fabriccore.SeedPushWithdraw:
			facts.WithdrawRan, facts.WithdrawError = true, withdraw()
		case fabriccore.SeedPushKeep:
			return verdict.Err, nil
		default:
			if verdict.LeaseLost {
				return nil, fmt.Errorf("%w: %w", gitrepo.ErrLeaseRejected, verdict.Err)
			}
			return nil, verdict.Err
		}
	}
}

// deleteSeededBoard deletes the board the seed pushed from origin, leased on pushedTip,
// so a board another push moved since stays as that push left it.
// records is the handle on the seed's records store.
func deleteSeededBoard(records *gitrepo.Repo, seed *cloneSeed, pushedTip string) error {
	if err := checkSeedPush(seed, fabriclayout.OneRepositoryBoardBranch, pushedTip, pushedTip); err != nil {
		return err
	}
	return records.DeleteRemoteBranchLeased(originRemoteName, fabriclayout.OneRepositoryBoardBranch, pushedTip, oneRepositoryNamespace())
}

// restoreSeededRecordsBranch returns the prime's records branch on origin to what the precondition check observed:
// deleted when origin held none, moved back to the observed tip otherwise.
// It is leased on pushedTip, so a branch another push moved since stays as that push left it.
// records is the handle on the seed's records store.
func restoreSeededRecordsBranch(records *gitrepo.Repo, seed *cloneSeed, pushedTip string) error {
	if err := checkSeedPush(seed, seed.recordsBranch, pushedTip, pushedTip); err != nil {
		return err
	}
	ns := oneRepositoryNamespace()
	if seed.observedTip == "" {
		return records.DeleteRemoteBranchLeased(originRemoteName, seed.recordsBranch, pushedTip, ns)
	}
	return records.UpdateRemoteBranchLeased(originRemoteName, seed.recordsBranch, seed.observedTip, pushedTip, ns)
}

// seedPushCause wraps the failure of one seed push with the way forward its kind calls for.
// what names the pushed ref in the message, and board is true for the board push.
// A refused board push cannot be the host's refusal, since origin took the records branch beside it,
// so it is blamed on origin's own hooks or rules.
func seedPushCause(what string, board bool, cause error) error {
	switch {
	case board && gitrepo.IsPermanentRemoteRejection(cause):
		boardRef := oneRepositoryNamespace().Branch(fabriclayout.OneRepositoryBoardBranch)
		return fmt.Errorf("origin took the records branch, but its hooks or rules declined the board ref %s: %w; "+
			"way forward: fix or lift the rule that declines %s, then run the same clone again", boardRef, cause, boardRef)
	case gitrepo.IsPermanentRemoteRejection(cause):
		return fmt.Errorf("origin refused the seed push of the %s: %w; way forward: use a host that accepts refs outside refs/heads/ and refs/tags/, "+
			"or make a two-repository hub with `lym fabric clone <records-url> <code-url>`", what, cause)
	case errors.Is(cause, gitrepo.ErrPushAuthRefused):
		return fmt.Errorf("origin refused the seed push of the %s for want of authentication or permission: %w; "+
			"way forward: give this machine's git credentials push access to origin, then run the same clone again", what, cause)
	case board && errors.Is(cause, gitrepo.ErrLeaseRejected):
		return fmt.Errorf("origin now holds another hub's board, so the seed push of the %s lost its lease: %w; "+
			"way forward: run `lym fabric clone <url>` to join that hub, or use another origin to seed a separate one", what, cause)
	default:
		return fmt.Errorf("the seed push of the %s failed: %w; way forward: run the same clone again", what, cause)
	}
}

// createExclusiveDir creates path as a new directory and returns the createdToken proving this call created it.
// A symlink planted at path's final component makes the call fail with EEXIST.
// A symlink in path's parent ancestry is followed, since os.OpenRoot resolves its argument first,
// so it suffices only where the parent is operator-controlled.
// It appends KindDirCreated to rec after the mkdir.
func createExclusiveDir(rec *Mutations, path string) (createdToken, error) {
	cleaned := filepath.Clean(path)
	parent := filepath.Dir(cleaned)
	root, err := os.OpenRoot(parent)
	if err != nil {
		return createdToken{}, err
	}
	defer root.Close()
	if err := root.Mkdir(filepath.Base(cleaned), 0o755); err != nil {
		return createdToken{}, err
	}
	rec.Append(fabriclayout.KindDirCreated, path, "")
	return createdToken{path: cleaned, worktree: false}, nil
}

// createGitWorktree adds a git worktree at target, a direct child of container, in the shape add selects.
// On success it returns the createdToken proving this call added the worktree,
// and the createdBranchToken proving the add created createdBranch, and appends KindWorktreeCreated to rec.
// On failure it returns zero tokens, which no ownership kind accepts, and the error unwrapped for errors.As.
// repo is the handle on repoDir.
func createGitWorktree(rec *Mutations, repo *gitrepo.Repo, repoDir, container, target, createdBranch string, add gitrepo.WorktreeAdd) (createdToken, createdBranchToken, error) {
	if err := containedWorktreeAdd(repo, repoDir, container, target, add); err != nil {
		return createdToken{}, createdBranchToken{}, err
	}
	rec.Append(fabriclayout.KindWorktreeCreated, target, "")
	return createdToken{path: filepath.Clean(target), worktree: true}, createdBranchToken{branch: createdBranch}, nil
}

// containedWorktreeAdd runs `git worktree add` and fails closed when git writes outside container.
// `git worktree add <path>` follows a symlink at its destination, and os.Root cannot reach through the git subprocess.
// So git writes at a staging leaf under a random 0700 parent created through an os.Root on container.
// The leaf is then renamed to target, a direct child of container.
// The leaf keeps target's base name, so git names its admin directory after the slug.
// Two levels are needed because os.Root.Rename refuses a symlink at an intermediate source component.
// Two runs of stagedWorktreeContained bind containment to the act.
// One checks the leaf after git writes.
// The other checks target after the rename, which catches a leaf swapped in between.
// A failed check removes the escaped worktree and the staging debris.
// An out-of-container worktree is therefore never reported as placed.
// A same-UID or root planter can still race the add, but the function never returns nil for it.
// repo is the handle on repoDir that adds and repairs the worktree.
func containedWorktreeAdd(repo *gitrepo.Repo, repoDir, container, target string, add gitrepo.WorktreeAdd) error {
	rel, relErr := filepath.Rel(filepath.Clean(container), filepath.Clean(target))
	if relErr != nil {
		return fmt.Errorf("relate worktree target %s to container %s: %w", target, container, relErr)
	}
	if rel == "." || rel == ".." || strings.ContainsRune(rel, filepath.Separator) {
		return fmt.Errorf("worktree target %s is not a direct child of container %s", target, container)
	}

	root, err := os.OpenRoot(container)
	if err != nil {
		return fmt.Errorf("open worktree container %s: %w", container, err)
	}
	defer root.Close()

	stagingParent, err := mkWorktreeStagingDir(root)
	if err != nil {
		return err
	}
	stagingRel := filepath.Join(stagingParent, rel)
	stagingPath := filepath.Join(container, stagingRel)

	// cleanupStagingDebris removes whatever the staging path resolves to, which git may have registered.
	// It then removes the staging parent and any dangling registration.
	cleanupStagingDebris := func() {
		_, _ = gitexec.Run([]string{"worktree", "remove", "--force", stagingPath}, repoDir)
		_ = root.RemoveAll(stagingParent)
		_ = pruneWorktreeRegistrations(repoDir)
	}

	if err := repo.AddWorktree(stagingPath, add); err != nil {
		// git left at most a staging tree it never registered as a worktree.
		_ = root.RemoveAll(stagingParent)
		return err
	}

	// A resolve done before git ran cannot see a symlink toggled in during git's write,
	// so the leaf git wrote to must be a real directory reached without traversing a symlink.
	if !stagedWorktreeContained(root, stagingRel) {
		cleanupStagingDebris()
		return fmt.Errorf("place worktree at %s: staging leaf was not a contained directory after git wrote it (a symlink planted during the add carried the worktree outside %s)", target, container)
	}

	if err := root.Rename(stagingRel, rel); err != nil {
		cleanupStagingDebris()
		return fmt.Errorf("place worktree at %s: %w", target, err)
	}

	// The leaf may have been swapped for a symlink between the check and the rename.
	// The rename would then move that link onto target.
	// Then the worktree it points at is removed and the link unlinked, so target is left absent.
	if !stagedWorktreeContained(root, rel) {
		if dest, readErr := root.Readlink(rel); readErr == nil {
			if !filepath.IsAbs(dest) {
				dest = filepath.Join(container, filepath.Dir(rel), dest)
			}
			_, _ = gitexec.Run([]string{"worktree", "remove", "--force", dest}, repoDir)
		}
		_ = root.Remove(rel)
		cleanupStagingDebris()
		return fmt.Errorf("place worktree at %s: target was replaced by a symlink during placement (worktree escaped %s)", target, container)
	}

	// RemoveAll, not Remove, so stray entries a planter left in the staging parent cannot keep it.
	// A failure here leaves only a staging dir, so it does not fail the add.
	_ = root.RemoveAll(stagingParent)

	if err := repo.RepairWorktree(target); err != nil {
		// The registration still names the staging path, and `git worktree remove` would choke on it,
		// so the half-registered worktree goes before the caller's rollback.
		_, _ = gitexec.Run([]string{"worktree", "remove", "--force", target}, repoDir)
		_ = pruneWorktreeRegistrations(repoDir)
		return fmt.Errorf("repair worktree registration at %s: %w", target, err)
	}
	return nil
}

// stagedWorktreeContained reports whether rel, resolved through root's own handle, is a real directory.
// A symlink leaf, an escaping ancestry and any error all report false, failing closed.
func stagedWorktreeContained(root *os.Root, rel string) bool {
	info, err := root.Lstat(rel)
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeSymlink == 0 && info.IsDir()
}

// mkWorktreeStagingDir creates a fresh staging parent directly under root and returns its base name.
// The name is unpredictable and the mode 0700.
// A planter under another UID can therefore neither pre-plant a symlink at it nor write the leaf git creates inside.
func mkWorktreeStagingDir(root *os.Root) (string, error) {
	for attempt := 0; attempt < 100; attempt++ {
		var buf [16]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return "", fmt.Errorf("generate worktree staging name: %w", err)
		}
		name := fabriclayout.WorktreeStagingPrefix + hex.EncodeToString(buf[:])
		err := root.Mkdir(name, 0o700)
		if err == nil {
			return name, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("create worktree staging dir: %w", err)
		}
	}
	return "", fmt.Errorf("create worktree staging dir under %s: exhausted attempts", root.Name())
}

// resetHardTo rewinds the checkout of repo to sha, once the gate passes for req, which must name repo's own checkout.
// It appends KindWorktreeReset to rec, with sha as the detail, on success.
func resetHardTo(rec *Mutations, req pathRequest, repo *gitrepo.Repo, sha string) error {
	if err := checkPathRequest(req); err != nil {
		return err
	}
	if err := repo.ResetHard(sha); err != nil {
		return err
	}
	rec.Append(fabriclayout.KindWorktreeReset, req.target, sha)
	return nil
}

// resetKeepUnderArchive moves the checkout at req.target to sha with `git reset --keep`, once the gate passes for req.
// It first refuses, leaving the checkout alone, unless archiveTag is on origin at the tip the reset leaves.
// It appends KindWorktreeReset to rec, with sha as the detail, on success.
func resetKeepUnderArchive(rec *Mutations, req pathRequest, reader *snapshotReader, sha, archiveTag string) error {
	if err := checkPathRequest(req); err != nil {
		return err
	}
	repo := reader.repo(req.target)
	leftTip, err := repo.CurrentSHA()
	if err != nil {
		return fmt.Errorf("read the tip %s leaves: %w", req.target, err)
	}
	onOrigin, err := remoteTagsUnder(reader, req.target, archiveTag)
	if err != nil {
		return fmt.Errorf("look up the archive tag %q on %q: %w", archiveTag, originRemoteName, err)
	}
	if onOrigin[archiveTag] != leftTip {
		return &destructiveRefusal{Check: CheckOwnership, What: req.what, Target: req.target, Reason: fmt.Sprintf("the archive tag %q is not on %s at the tip %s the reset leaves", archiveTag, originRemoteName, leftTip)}
	}
	if err := repo.ResetKeep(sha); err != nil {
		return err
	}
	rec.Append(fabriclayout.KindWorktreeReset, req.target, sha)
	return nil
}

// ResetParentToOrigin moves the code branch checked out at l back to its tracking ref with `git reset --keep`.
// The move drops the commits origin lacks.
// A tracked change on a path the move rewrites refuses it, and so does a branch with no tracking ref.
func ResetParentToOrigin(l *lymcwd.Location) error {
	worktree := l.WorktreePath()
	repo := newSnapshotReader(l.HubPath, nil).repo(worktree)
	upstream, err := repo.UpstreamSHA()
	if err != nil {
		return fmt.Errorf("read origin's tip of the branch at %s: %w", worktree, err)
	}
	touched, err := pathsChangedBetween(repo, worktree, "HEAD", upstream)
	if err != nil {
		return err
	}
	req := pathRequest{
		what:      "drop a landing commit by moving the parent branch to origin's tip",
		container: filepath.Dir(worktree),
		target:    worktree,
		ownership: ownedWarpCheckout(worktree),
		dirtiness: dirtyTrackedOn(repo, touched),
		force:     false,
	}
	if err := checkPathRequest(req); err != nil {
		return err
	}
	return repo.ResetKeep(upstream)
}

// DropLocalResult reports a local drop: its mutation record and the archive tags it kept.
type DropLocalResult struct {
	fabriclayout.MutationRecord
	// Tags lists the local archive tags that hold the tips the drop moved branches off, one per moved branch.
	Tags []string `json:"tags,omitempty"`
}

// dropLocalPlan describes one branch to move.
// untracked lists the untracked files of a records checkout that the origin tip tracks, slash paths relative to it.
type dropLocalPlan struct {
	req       pathRequest
	repo      *gitrepo.Repo
	tip       string
	onto      string
	localOnly []string
	untracked []string
}

// DropLocal moves the code and records branches of the pair slug to the tips origin last held for them.
// Before each move it keeps the local tip under a local `archive/<slug>/<tip>` tag.
// A later remote teardown of the slug may push that tag.
// Only a branch holding commits its tracking ref lacks is moved; one with no tracking ref, or a detached pair, is left.
// The gate runs against every branch before any is tagged or moved, so a refusal changes nothing.
// A records branch whose anchor is empty or differs from the origin tip's refuses wrapping ErrAnchorChange.
// Before a records branch moves, each untracked, unignored file the origin tip tracks is removed.
// `reset --keep` would refuse to overwrite it.
// A code branch's untracked files are never removed.
// It appends tag_created, path_removed and commits_dropped entries, each after its effect, to rec and to the result.
func DropLocal(rec *Mutations, reader *snapshotReader, l *lymcwd.Location, slug string) (res DropLocalResult, err error) {
	own := NewMutations(l.HubPath)
	defer func() {
		res.Mutations = own.Snapshot()
		rec.Extend(res.Mutations)
	}()

	targets, _, _, _, _, err := originTargets(reader, l, fabriclayout.ReconcileScope{Run: slug})
	if err != nil {
		return res, err
	}
	var plans []dropLocalPlan
	for _, target := range targets {
		repo := reader.repo(target.Worktree)
		var tip string
		var localOnly []string
		acts, err := fabriccore.DropLocalActsOn(fabriccore.DropLocalPair{Prime: target.Prime, Slug: target.Slug, Detached: target.Detached}, slug, func() (int, error) {
			var err error
			if tip, err = repo.CurrentSHA(); err != nil {
				return 0, err
			}
			if localOnly, err = repo.CommitsNotIn(tip, target.Tracking); err != nil {
				return 0, err
			}
			return len(localOnly), nil
		})
		if err != nil {
			return res, err
		}
		if !acts {
			continue
		}
		if target.Repo == fabriclayout.RepoRecords {
			if err := refuseDropLocalAnchorChange(repo, l, slug, target.Worktree, target.Tracking); err != nil {
				return res, err
			}
		}
		touched, err := pathsChangedBetween(repo, target.Worktree, "HEAD", target.Tracking)
		if err != nil {
			return res, err
		}
		req := pathRequest{
			what:      "drop local commits to origin's tip",
			container: filepath.Dir(target.Worktree),
			target:    target.Worktree,
			ownership: ownedRegisteredLinkedWorktree(target.RepoDir),
			dirtiness: dirtyTrackedOn(repo, touched),
			force:     false,
		}
		if err := checkPathRequest(req); err != nil {
			return res, err
		}
		plan := dropLocalPlan{req: req, repo: repo, tip: tip, onto: target.Tracking, localOnly: localOnly}
		if target.Repo == fabriclayout.RepoRecords {
			if plan.untracked, err = untrackedOnPaths(repo, target.Worktree, touched); err != nil {
				return res, err
			}
		}
		plans = append(plans, plan)
	}

	for _, plan := range plans {
		tag, err := keepArchiveTag(own, reader, plan.repo, slug, plan.tip)
		if err != nil {
			return res, err
		}
		res.Tags = append(res.Tags, tag)
		for _, rel := range plan.untracked {
			removal := pathRequest{
				what:      "remove an untracked weft file origin's tip tracks",
				container: plan.req.target,
				target:    filepath.Join(plan.req.target, filepath.FromSlash(rel)),
				ownership: ownedUntrackedTrackedAt(plan.repo, plan.req.target, plan.onto),
				dirtiness: dirtinessNA("the file is untracked, so git holds no change of it, and the origin tip the branch moves to carries its own copy"),
				force:     false,
			}
			if err := removePath(own, removal); err != nil {
				return res, fmt.Errorf("clear the way for %s to move to origin's tip %s: %w; the local tip is kept under the tag %s", plan.req.target, plan.onto, err, tag)
			}
		}
		if err := plan.repo.ResetKeep(plan.onto); err != nil {
			return res, fmt.Errorf("move %s to origin's tip %s: %w; the local tip is kept under the tag %s", plan.req.target, plan.onto, err, tag)
		}
		own.Append(fabriclayout.KindCommitsDropped, plan.req.target, strings.Join(plan.localOnly, " "))
	}
	return res, nil
}

// untrackedOnPaths returns the untracked, unignored files of the checkout at worktree that paths names.
// It returns them as slash paths relative to worktree.
// An ignored file is left out, since git overwrites one without refusing.
// repo is the handle on worktree.
func untrackedOnPaths(repo *gitrepo.Repo, worktree string, paths []string) ([]string, error) {
	untracked, err := repo.Files(gitrepo.FileQuery{Untracked: true})
	if err != nil {
		return nil, fmt.Errorf("list the untracked files of %s: %w", worktree, err)
	}
	var found []string
	for _, path := range untracked {
		if slices.Contains(paths, path) {
			found = append(found, path)
		}
	}
	return found, nil
}

// keepArchiveTag puts the local archive tag for slug on sha in repo and returns its name.
// A tag already on sha is kept, and one on another commit is an error.
// It appends KindTagCreated, targeting the repository root with the tag name as detail, once the tag exists.
func keepArchiveTag(rec *Mutations, reader *snapshotReader, repo *gitrepo.Repo, slug, sha string) (string, error) {
	tag := fabriclayout.ArchiveTagName(slug, sha)
	commonDir, err := repo.CommonDir()
	if err != nil {
		return "", fmt.Errorf("tag local tip %s: %w", sha, err)
	}
	common := reader.repo(commonDir)
	existing, tagged, err := common.RefObject("refs/tags/" + tag)
	if err != nil {
		return "", fmt.Errorf("look up archive tag %q: %w", tag, err)
	}
	switch {
	case !tagged:
		if err := common.CreateTag(tag, sha); err != nil {
			return "", fmt.Errorf("create archive tag %q at %s: %w", tag, sha, err)
		}
	case existing != sha:
		return "", fmt.Errorf("archive tag %q already exists at %s, not %s", tag, existing, sha)
	}
	rec.Append(fabriclayout.KindTagCreated, filepath.Dir(commonDir), tag)
	return tag, nil
}

// restoreReplayTip puts repo's branch back on tip with `reset --keep` after a replay failed past its pick.
// Git may refuse the reset over a file the failed replay wrote; the error then names the tag that holds tip.
func restoreReplayTip(rec *Mutations, reader *snapshotReader, repo *gitrepo.Repo, tip string) error {
	if err := resetKeepOrTag(rec, reader, repo, tip); err != nil {
		return fmt.Errorf("restore %s after a failed board replay: %w", tip, err)
	}
	return nil
}

// resetKeepOrTag resets repo to tip with `reset --keep`.
// When git refuses, tip is tagged so the commits the branch moved off stay reachable,
// and the error names the tag and the command that restores it.
func resetKeepOrTag(rec *Mutations, reader *snapshotReader, repo *gitrepo.Repo, tip string) error {
	resetErr := repo.ResetKeep(tip)
	if resetErr == nil {
		return nil
	}
	tag, tagErr := setAsideTag(rec, reader, repo, "restore-failed", tip)
	if tagErr != nil {
		return errors.Join(resetErr, tagErr)
	}
	return fmt.Errorf("%w; the starting tip is tagged %s, restore it with `git reset --keep %s`", resetErr, tag, tag)
}

// cherryPickOnto runs the gate against req and resets repo to onto, keeping uncommitted changes.
// It then cherry-picks commits, oldest first.
// A commit that changes no path, or whose change onto already carries, is dropped and returned in dropped.
// A dirtiness refusal, or a reset git refuses over a local change, returns ErrReplayDirty with nothing changed.
// A conflicting pick aborts and restores the starting tip, and returns a *replayConflict naming the paths,
// so the repo is never left mid-replay.
// It appends KindRepoAdvanced, with the new tip as detail, once HEAD moved, and nothing on a refusal or failure.
func cherryPickOnto(rec *Mutations, reader *snapshotReader, req pathRequest, repo *gitrepo.Repo, onto string, commits []string) (dropped []string, err error) {
	if err := checkPathRequest(req); err != nil {
		var refusal *destructiveRefusal
		if errors.As(err, &refusal) && refusal.Check == CheckDirtiness {
			return nil, fmt.Errorf("%w: %s", ErrReplayDirty, refusal.Reason)
		}
		return nil, err
	}
	startTip, err := repo.CurrentSHA()
	if err != nil {
		return nil, err
	}
	// A missing onto is not a dirty stop, so it is checked before the reset.
	if _, err := repo.ResolveSHA(onto + "^{commit}"); err != nil {
		return nil, fmt.Errorf("resolve %s to replay onto: %w", onto, err)
	}
	if err := repo.ResetKeep(onto); err != nil {
		if gitrepo.IsLocalChangeRefusal(err) {
			return nil, fmt.Errorf("%w: %w", ErrReplayDirty, err)
		}
		return nil, fmt.Errorf("reset to %s to replay onto it: %w", onto, err)
	}
	resetBack := func(abortPick bool) error {
		var abortErr error
		if abortPick {
			abortErr = repo.CherryPickAbort()
		}
		if err := errors.Join(abortErr, resetKeepOrTag(rec, reader, repo, startTip)); err != nil {
			return fmt.Errorf("restore %s after a failed replay: %w", startTip, err)
		}
		return nil
	}
	for _, commit := range commits {
		detail, err := repo.CommitDetail(commit)
		if err != nil {
			return nil, errors.Join(err, resetBack(false))
		}
		if len(detail.Paths) == 0 {
			dropped = append(dropped, commit)
			continue
		}
		before, err := repo.CurrentSHA()
		if err != nil {
			return nil, errors.Join(err, resetBack(false))
		}
		if pickErr := repo.CherryPick(commit); pickErr != nil {
			conflicting, listErr := repo.ConflictedFiles()
			if restoreErr := resetBack(true); restoreErr != nil {
				return nil, errors.Join(pickErr, restoreErr)
			}
			if listErr != nil {
				conflicting = nil
			}
			return nil, &replayConflict{commit: commit, paths: conflicting, cause: pickErr}
		}
		after, err := repo.CurrentSHA()
		if err != nil {
			return nil, errors.Join(err, resetBack(false))
		}
		if after == before {
			dropped = append(dropped, commit)
		}
	}
	endTip, err := repo.CurrentSHA()
	if err != nil {
		return nil, errors.Join(err, resetBack(false))
	}
	if endTip != startTip {
		rec.Append(fabriclayout.KindRepoAdvanced, req.target, endTip)
	}
	return dropped, nil
}

// dropTakeoverEntryAndReplayOnto runs the gate against req and resets repo to base, keeping uncommitted changes.
// base is the tip the takeover entry commit was made on.
// It then replays commits onto onto.
// A reset git refuses over a local change returns an error with nothing moved.
// A failed replay leaves the branch at base, never on the entry commit or a half replay.
func dropTakeoverEntryAndReplayOnto(rec *Mutations, reader *snapshotReader, req pathRequest, repo *gitrepo.Repo, base, onto string, commits []string) error {
	if err := checkPathRequest(req); err != nil {
		return err
	}
	if err := repo.ResetKeep(base); err != nil {
		return fmt.Errorf("drop the takeover entry commit: reset %s to %s: %w", req.target, base, err)
	}
	_, err := cherryPickOnto(rec, reader, req, repo, onto, commits)
	return err
}

// resetWeftToIntegrated moves the weft branch checked out at weftPath to onto, keeping uncommitted changes.
// The gate refuses a tracked change on a path onto rewrites against HEAD.
// A dirtiness refusal, or a reset git refuses over a local change, returns ErrReplayDirty with nothing changed.
// It appends KindRepoAdvanced, with onto as detail, once the branch moved.
// repo is the handle on weftPath.
func resetWeftToIntegrated(rec *Mutations, repo *gitrepo.Repo, weftPath, onto string) error {
	touched, err := diffNames(repo, "HEAD", onto, nil)
	if err != nil {
		return fmt.Errorf("list the paths %s rewrites in %s: %w", onto, weftPath, err)
	}
	req := replayRequest(repo, weftPath, ownedWarpCheckout(weftPath), touched)
	if err := checkPathRequest(req); err != nil {
		var refusal *destructiveRefusal
		if errors.As(err, &refusal) && refusal.Check == CheckDirtiness {
			return fmt.Errorf("%w: %s", ErrReplayDirty, refusal.Reason)
		}
		return err
	}
	startTip, err := repo.CurrentSHA()
	if err != nil {
		return err
	}
	if err := repo.ResetKeep(onto); err != nil {
		if gitrepo.IsLocalChangeRefusal(err) {
			return fmt.Errorf("%w: %w", ErrReplayDirty, err)
		}
		return fmt.Errorf("reset %s to %s: %w", weftPath, onto, err)
	}
	if endTip, err := repo.CurrentSHA(); err == nil && endTip != startTip {
		rec.Append(fabriclayout.KindRepoAdvanced, weftPath, endTip)
	}
	return nil
}

// restoreMovePathsToHead restores to HEAD the paths an unfinished anchor move rewrote in the weft worktree at weftPath.
// pathspecs are slash paths relative to weftPath.
// The gate runs against every pathspec, owning what lies under them with dirtiness not applicable.
// The move record, or the failing step that raised it, proves the changes there are the move's own.
// Untracked files git does not ignore are removed, so nothing HEAD does not track stays under the pathspecs.
// It appends KindWorktreeReset, with HEAD as detail, only when it found a change to undo.
// repo is the handle on weftPath.
func restoreMovePathsToHead(rec *Mutations, repo *gitrepo.Repo, weftPath string, pathspecs []string) error {
	const what = "restore the paths of an anchor move to HEAD"
	own := ownedMovePathspecs(weftPath, pathspecs)
	for _, spec := range pathspecs {
		clean := pathpkg.Clean(spec)
		if pathpkg.IsAbs(clean) || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
			return &destructiveRefusal{Check: CheckContainment, What: what, Target: spec, Reason: "the pathspec does not name a path below the weft worktree"}
		}
		req := pathRequest{
			what:      what,
			container: weftPath,
			target:    filepath.Join(weftPath, filepath.FromSlash(clean)),
			ownership: own,
			dirtiness: dirtinessNA("the move record, or the failing step that raised it, proves the changes under the move's paths are the move's own"),
			force:     false,
		}
		if err := checkPathRequest(req); err != nil {
			return err
		}
	}

	literal := []string{"GIT_LITERAL_PATHSPECS=1"}
	git := func(args ...string) (string, error) {
		return gitexec.RunWithEnv(args, weftPath, literal)
	}
	const literalMagic = ":(literal)"
	literalSpecs := make([]string, len(pathspecs))
	for i, spec := range pathspecs {
		literalSpecs[i] = literalMagic + spec
	}
	changes, err := repo.Status(gitrepo.StatusQuery{Untracked: gitrepo.UntrackedAll, Pathspec: literalSpecs})
	if err != nil {
		return fmt.Errorf("list the changes under the move's paths in %s: %w", weftPath, err)
	}
	if len(changes) == 0 {
		return nil
	}
	if _, err := git(append([]string{"reset", "-q", "HEAD", "--"}, pathspecs...)...); err != nil {
		return fmt.Errorf("reset the index under the move's paths in %s: %w", weftPath, err)
	}
	var tracked []string
	for _, spec := range pathspecs {
		listed, err := repo.Files(gitrepo.FileQuery{Pathspec: []string{literalMagic + spec}})
		if err != nil {
			return fmt.Errorf("list the tracked files of %s in %s: %w", spec, weftPath, err)
		}
		if len(listed) > 0 {
			tracked = append(tracked, spec)
		}
	}
	if len(tracked) > 0 {
		if _, err := git(append([]string{"checkout", "--"}, tracked...)...); err != nil {
			return fmt.Errorf("restore the tracked files under the move's paths in %s: %w", weftPath, err)
		}
	}
	if _, err := git(append([]string{"clean", "-f", "-d", "-q", "--"}, pathspecs...)...); err != nil {
		return fmt.Errorf("remove the untracked files under the move's paths in %s: %w", weftPath, err)
	}
	rec.Append(fabriclayout.KindWorktreeReset, weftPath, "HEAD")
	return nil
}

// ResetHard resets the warp checkout's HEAD, index, and working tree to sha, the prime checkout included.
// It discards local commits past sha and uncommitted tracked changes, never untracked files, and never forces.
// The resulting worktree_reset entry goes to rec.
func (f *Fabric) ResetHard(rec *Mutations, sha string) error {
	req := pathRequest{
		what:      "reset warp checkout",
		container: filepath.Dir(f.warpPath),
		target:    f.warpPath,
		ownership: ownedWarpCheckout(f.warpPath),
		dirtiness: dirtyScopeTracked(f.code),
		force:     false,
	}
	return resetHardTo(rec, req, f.code, sha)
}

// runRefMove moves origin's branch Ref to the action's SHA through the gate, leased on Expect.
// It pushes from the pair's code worktree and tells the run of the commit it pushed.
func runRefMove(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	codeDir, weftDir := env.location.WorktreePath(), RecordsWorktree(env.location)
	code := env.reader.repo(codeDir)
	err := updateRemoteBranch(env.rec, remoteBranchUpdateRequest{
		pathReq: pathRequest{
			what:      "move the code branch of the run's pair on origin",
			container: filepath.Dir(codeDir),
			target:    codeDir,
			ownership: ownedPairWarpCheckout(code, env.reader.repo(weftDir), codeDir, weftDir, ""),
			dirtiness: dirtinessNA("a move of origin's branch touches no checkout file, and the worktree still holds the uncommitted files the archive keeps"),
		},
		repo:     code,
		remote:   originRemoteName,
		branch:   action.Ref,
		sha:      action.SHA,
		leaseSHA: action.Expect,
	})
	if err == nil && env.refPushed != nil {
		env.refPushed(action.SHA)
	}
	return fabriccore.Produced{}, err
}

// runParentReset resets the parent branch checked out at the action's Path to SHA, its upstream.
// The reset goes through the gate under the archive tag Ref.
func runParentReset(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	req := pathRequest{
		what:      "reset the parent branch to its upstream under an archive tag",
		container: filepath.Dir(action.Path),
		target:    action.Path,
		ownership: ownedWarpCheckout(action.Path),
		dirtiness: dirtinessNA("git reset --keep carries uncommitted changes across and refuses by itself where one touches a file the reset moves"),
	}
	if err := resetKeepUnderArchive(env.rec, req, env.reader, action.SHA, action.Ref); err != nil {
		return fabriccore.Produced{}, fmt.Errorf("reset the parent branch at %s to its upstream: %w", action.Path, err)
	}
	return fabriccore.Produced{}, nil
}

// runReplayPick resets the checkout at the action's Path onto SHA and cherry-picks Commits through the gate.
// The gate refuses a tracked change on any of Paths.
// It produces the picks that became empty and the paths a pick conflicted on.
func runReplayPick(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	ownership := ownedWarpCheckout(action.Path)
	if action.Store == fabriccore.StoreBolt {
		ownership = ownedBoardWorktree()
	}
	repo := env.reader.repo(action.Path)
	req := replayRequest(repo, action.Path, ownership, slices.Clone(action.Paths))
	dropped, err := cherryPickOnto(env.rec, env.reader, req, repo, action.SHA, action.Commits)
	produced := fabriccore.Produced{Dropped: dropped}
	var conflict *replayConflict
	if errors.As(err, &conflict) {
		produced.Paths = conflict.paths
	}
	return produced, err
}

func runReplayRestore(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	return fabriccore.Produced{}, restoreReplayTip(env.rec, env.reader, env.reader.repo(action.Path), action.SHA)
}

// runMovePathsRestore puts the paths an anchor move from FromAnchor to Anchor rewrites in the weft at Path back to HEAD.
func runMovePathsRestore(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	specs := movePathspecs(action.FromAnchor, action.Anchor, action.Paths)
	return fabriccore.Produced{}, restoreMovePathsToHead(env.rec, env.reader.repo(action.Path), action.Path, specs)
}

// runMergeReset resets the code checkout of the run's pair to the action's SHA, its commit before the merge.
// The reset goes over the tracked changes the merge left.
func runMergeReset(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	return fabriccore.Produced{}, env.fabric.resetMergeSides(env.rec, action.SHA)
}

// runResetHard resets the code checkout of the run's pair to the action's SHA through the gate, from the head Expect.
// It records the advance when the head moved.
// It produces the warning of a failed worktree event, which never fails the reset.
func runResetHard(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	f := env.fabric
	if err := f.ResetHard(env.rec, action.SHA); err != nil {
		return fabriccore.Produced{}, err
	}
	f.recordWarpAdvance(env.rec, action.Expect)
	return fabriccore.Produced{Warning: f.fireTookIn(action.Expect, action.SHA)}, nil
}

// ResetPairCode resets a task pair's warp checkout's HEAD, index and working tree to sha.
// It discards uncommitted tracked changes only on the paths in ownPaths, and never touches untracked files or the weft.
// The gate refuses the prime checkout, a pair on parentBranch, a detached HEAD, and a pair whose weft branch differs.
//
// It also moves the pair's task branch on origin to sha, so a later push is not rejected as diverged.
// That move is leased on the remote tip the ancestry read saw.
// The gate and, unless opts.SkipPush, the fetch and ancestry read precede the remote update,
// so a refusal before it leaves the remote and the checkout unchanged.
// opts.SkipPush is the only bypass of the remote update; opts.SkipGit does not skip it.
// A repository with no remote, a remote without the branch, and a remote tip equal to or behind sha skip it.
// If the checkout rewrite fails after the remote moved, the error says so.
// rec then holds the remote_branch_updated entry, and re-running converges.
// The resulting worktree_reset entry goes to rec.
func (f *Fabric) ResetPairCode(rec *Mutations, sha, parentBranch string, ownPaths []string, opts SyncOptions) error {
	req := pathRequest{
		what:      "reset pair warp checkout",
		container: filepath.Dir(f.warpPath),
		target:    f.warpPath,
		ownership: ownedPairWarpCheckout(f.code, f.records, f.warpPath, f.weftPath, parentBranch),
		dirtiness: dirtyTrackedExcept(f.code, ownPaths),
		force:     false,
	}
	if err := checkPathRequest(req); err != nil {
		return err
	}

	moved, err := f.moveRemoteTaskBranch(rec, req, sha, parentBranch, opts)
	if err != nil {
		return err
	}
	if err := resetHardTo(rec, req, f.code, sha); err != nil {
		if moved {
			return fmt.Errorf("the remote task branch was already updated to %s, but rewriting the checkout failed: %w; way forward: re-run this reset, which converges", sha, err)
		}
		return err
	}
	return nil
}

// moveRemoteTaskBranch moves the pair's remote task branch to sha, refusing when it holds commits HEAD lacks.
// It reports whether it updated the remote branch.
func (f *Fabric) moveRemoteTaskBranch(rec *Mutations, req pathRequest, sha, parentBranch string, opts SyncOptions) (moved bool, err error) {
	var facts fabriccore.RemoteResetFacts
	var branch string
	action, err := fabriccore.DecideRemoteReset(opts.SkipPush, func() (fabriccore.RemoteResetFacts, error) {
		var err error
		facts.OriginTip, facts.OriginOnly, err = f.RemoteOnlyCommits()
		if err != nil {
			return facts, fmt.Errorf("cannot read the remote task branch: %w; way forward: re-run this reset once the remote is reachable", err)
		}
		if facts.OriginTip == "" {
			return facts, nil
		}
		if branch, err = f.code.CurrentBranch(); err != nil {
			return facts, fmt.Errorf("cannot read the task branch: %w", err)
		}
		if len(facts.OriginOnly) > 0 {
			return facts, nil
		}
		if facts.PastTip, err = f.code.CommitsNotIn(facts.OriginTip, sha); err != nil {
			return facts, fmt.Errorf("cannot compare the remote task branch with %s: %w", sha, err)
		}
		return facts, nil
	})
	if err != nil {
		return false, err
	}
	switch action {
	case fabriccore.RemoteResetSkip:
		return false, nil
	case fabriccore.RemoteResetRefuse:
		return false, fmt.Errorf("the remote task branch %s holds commits this checkout lacks:\n%s\n%s", branch, f.describeCommits(facts.OriginOnly), fabriccore.RemoteDivergenceWayForward(originRemoteName, branch))
	}

	err = updateRemoteBranch(rec, remoteBranchUpdateRequest{
		pathReq:      req,
		repo:         f.code,
		remote:       originRemoteName,
		branch:       branch,
		parentBranch: parentBranch,
		sha:          sha,
		leaseSHA:     facts.OriginTip,
	})
	return err == nil, err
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

// resetMergeSides restores the warp checkout to warpSHA, the SHA it had before the merge started.
// It forces the reset, because an abort discards the dirt the merge left, such as unresolved conflict markers.
// MergeAbort refuses to run without a fabric-written record, so the discard covers only that merge's dirt.
// The weft is never reset here: its commits land independently of any merge,
// so a reset would discard pushed status history and break the next push.
func (f *Fabric) resetMergeSides(rec *Mutations, warpSHA string) error {
	warpReq := pathRequest{
		what:      "reset warp checkout for merge abort",
		container: filepath.Dir(f.warpPath),
		target:    f.warpPath,
		ownership: ownedWarpCheckout(f.warpPath),
		dirtiness: dirtyScopeTracked(f.code),
		force:     true,
	}
	return resetHardTo(rec, warpReq, f.code, warpSHA)
}
