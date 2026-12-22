// hostgit.go holds the rules of the single git operations the host runs for a confined session:
// its commit, reset, records, Bolt and own-branch choices, and whether a write goes to the host at all.

package fabriccore

import (
	"fmt"
	"path/filepath"
	"slices"
)

// HostCommitRefusal returns "" when a commit may be made, and otherwise the refusal of an empty one.
func HostCommitRefusal(treeUnchanged, allowEmpty bool) string {
	if treeUnchanged && !allowEmpty {
		return "nothing to commit; way forward: stage a change first, or pass --allow-empty"
	}
	return ""
}

// HostResetMoves reports whether a reset to target moves the own branch:
// a target that is the own tip or HEAD's commit moves no branch.
func HostResetMoves(target, ownTip, headCommit string) bool {
	return target != ownTip && target != headCommit
}

// HostGitFloorFacts is what is read so far in looking for the floor of the own branch's reset.
type HostGitFloorFacts struct {
	Remote  string
	OwnName string
	// ParentBranch is the pair's parent branch, empty when it is unread or the pair names none.
	ParentBranch string
	// Missing holds the refs read and found absent.
	Missing []string
}

// HostGitFloorSource returns the ref to read next for the floor, and "" when there is no floor.
// The own branch's tracking ref comes first, and its tip is the floor.
// The parent branch's local ref and then its tracking ref follow,
// and the floor is the merge base of the own tip with the first of the two that exists.
func HostGitFloorSource(f HostGitFloorFacts) string {
	refs := []string{"refs/remotes/" + f.Remote + "/" + f.OwnName}
	if f.ParentBranch != "" {
		refs = append(refs, "refs/heads/"+f.ParentBranch, "refs/remotes/"+f.Remote+"/"+f.ParentBranch)
	}
	for _, ref := range refs {
		if !slices.Contains(f.Missing, ref) {
			return ref
		}
	}
	return ""
}

// HostOwnBranchRefusal returns why the pair's own branch cannot be read, and whether that is a hard error.
// The prime worktree is a hard error, whose text follows the worktree's name.
// Otherwise ownBranchErr, the failure of finding the branch, is the refusal.
func HostOwnBranchRefusal(prime bool, ownBranchErr string) (string, bool) {
	if prime {
		return "is the prime worktree, which has no own branch", true
	}
	return ownBranchErr, false
}

// HostRecordsBranchRefusal returns "" when the pair's records branch was found, and otherwise the refusal naming it.
func HostRecordsBranchRefusal(branch string, found bool) string {
	if found {
		return ""
	}
	return fmt.Sprintf("the pair's records branch %s does not exist", branch)
}

// HostRecordsCommitSkips reports whether a records commit lands nothing:
// its pathspecs change nothing and no empty commit is admitted.
func HostRecordsCommitSkips(treeUnchanged, allowEmpty bool) bool {
	return treeUnchanged && !allowEmpty
}

// HostRecordsPullFacts is what is read so far for a pull of the pair's records branch.
type HostRecordsPullFacts struct {
	OwnName string
	OwnTip  string
	// UpstreamRef is the branch's upstream ref, empty when it tracks none.
	UpstreamRef string
	// UpstreamRead reports whether the upstream ref was read, and UpstreamTip is its commit, empty when it does not exist.
	UpstreamRead bool
	UpstreamTip  string
	// OwnHoldsUpstream reports whether the upstream tip is an ancestor of the own tip, nil while unread.
	OwnHoldsUpstream *bool
	// UpstreamHoldsOwn reports whether the own tip is an ancestor of the upstream tip, nil while unread.
	UpstreamHoldsOwn *bool
}

// HostPullStep is what a records pull does next.
type HostPullStep int

// The steps of a records pull.
const (
	// HostPullRefuse refuses with nothing moved.
	HostPullRefuse HostPullStep = iota
	// HostPullNothing leaves the branch, which holds its upstream's tip already.
	HostPullNothing
	// HostPullFastForward moves the branch to its upstream's tip.
	HostPullFastForward
	// HostPullReadUpstream asks for the commit of the upstream ref.
	HostPullReadUpstream
	// HostPullReadOwnHolds asks whether the upstream tip is an ancestor of the own tip.
	HostPullReadOwnHolds
	// HostPullReadUpstreamHolds asks whether the own tip is an ancestor of the upstream tip.
	HostPullReadUpstreamHolds
)

// HostRecordsPull returns the next step of a records pull, and with HostPullRefuse the refusal.
func HostRecordsPull(f HostRecordsPullFacts) (HostPullStep, string) {
	switch {
	case f.UpstreamRef == "":
		return HostPullRefuse, fmt.Sprintf("%s tracks no upstream, so there is nothing to pull; "+
			"way forward: push the records branch from a host shell first", f.OwnName)
	case !f.UpstreamRead:
		return HostPullReadUpstream, ""
	case f.UpstreamTip == "":
		return HostPullRefuse, fmt.Sprintf("%s, the upstream of %s, does not exist; way forward: pull from a host shell",
			f.UpstreamRef, f.OwnName)
	case f.UpstreamTip == f.OwnTip:
		return HostPullNothing, ""
	case f.OwnHoldsUpstream == nil:
		return HostPullReadOwnHolds, ""
	case *f.OwnHoldsUpstream:
		return HostPullNothing, ""
	case f.UpstreamHoldsOwn == nil:
		return HostPullReadUpstreamHolds, ""
	case !*f.UpstreamHoldsOwn:
		return HostPullRefuse, fmt.Sprintf("%s has diverged from its upstream %s, so it does not fast-forward; "+
			"way forward: push or replay its commits from a host shell", f.OwnName, f.UpstreamRef)
	}
	return HostPullFastForward, ""
}

// HostBoltHeadRefusal returns "" when the Bolt checkout's HEAD names a branch with a commit, and otherwise the refusal.
func HostBoltHeadRefusal(checkout, headRef, headCommit string) string {
	if headRef != "" && headCommit != "" {
		return ""
	}
	return fmt.Sprintf("the HEAD of the Bolt checkout %s names no branch with a commit", checkout)
}

// HostRouteFacts is what is read of a process and of a write of the records store's git.
type HostRouteFacts struct {
	// InTent reports whether the process runs inside a tent, and WorktreeSet whether it is told its own worktree.
	InTent      bool
	WorktreeSet bool
	// Path is the directory the write lands in.
	Path string
	// OwnDir is the directory of the own pair or hub that Path is held against:
	// the records worktree or the Bolt directory, empty while unread.
	OwnDir string
}

// HostRoutes reports whether a write goes to the host.
// With OwnDir unread, it reports whether the write may still go there, so the own pair is worth resolving.
func HostRoutes(f HostRouteFacts) bool {
	if !f.InTent || !f.WorktreeSet {
		return false
	}
	return f.OwnDir == "" || filepath.Clean(f.Path) == filepath.Clean(f.OwnDir)
}
