// resetpaircode.go moves a task pair's code branch back to an earlier commit, on origin and in the checkout.
// It keeps the branch's old tip under a local tag.

package fabricengine

import (
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
)

// ResetPairCode resets a task pair's warp checkout's HEAD, index and working tree to sha.
// It discards uncommitted tracked changes only on the paths in ownPaths, and never touches untracked files or the weft.
//
// It first keeps the branch's tip under a local tag `set-aside/<slug>/<short sha>`, whose name it returns.
// The name is empty, and no tag is made, when sha already reaches that tip.
//
// It also moves the pair's task branch on origin to sha, so a later push is not rejected as diverged.
// That move is leased on the remote tip this call read.
// A refusal before the remote update leaves the remote and the checkout unchanged.
// opts.SkipPush is the only bypass of the remote update; opts.SkipGit does not skip it.
// A repository with no remote, a remote without the branch, and a remote tip equal to or behind sha skip it.
// If keeping the tip or rewriting the checkout fails after the remote moved, the error says so.
// rec then holds the remote_branch_updated entry, and re-running converges.
// The resulting tag_created and worktree_reset entries go to rec.
func (f *Fabric) ResetPairCode(rec *Mutations, sha, parentBranch string, ownPaths []string, opts SyncOptions) (keptTag string, err error) {
	req := pathRequest{
		what:      "reset pair warp checkout",
		container: filepath.Dir(f.warpPath),
		target:    f.warpPath,
		ownership: ownedPairWarpCheckout(f.code, f.records, f.warpPath, f.weftPath, parentBranch),
		dirtiness: dirtyTrackedExcept(f.code, ownPaths),
		force:     false,
	}
	if err := checkPathRequest(req); err != nil {
		return "", err
	}

	moved, err := f.moveRemoteTaskBranch(rec, req, sha, parentBranch, opts)
	if err != nil {
		return "", err
	}
	// The remote move can take seconds, so the tip is read after it, right before the reset that drops it.
	keptTag, err = f.keepCodeTip(rec, sha)
	if err == nil {
		err = resetHardTo(rec, req, f.code, sha)
	}
	if err != nil {
		if moved {
			return keptTag, fmt.Errorf("the remote task branch was already updated to %s, but moving the checkout there failed: %w; way forward: re-run this reset, which converges", sha, err)
		}
		return keptTag, err
	}
	return keptTag, nil
}

// keepCodeTip puts a local set-aside tag on the code checkout's tip and returns the tag's name.
// It makes no tag and returns an empty name when sha already reaches the tip.
func (f *Fabric) keepCodeTip(rec *Mutations, sha string) (tag string, err error) {
	tip, err := f.code.CurrentSHA()
	if err != nil {
		return "", fmt.Errorf("read the task branch's tip: %w", err)
	}
	reached, err := f.code.IsAncestor(tip, sha)
	if err != nil {
		return "", fmt.Errorf("compare the task branch's tip with %s: %w", sha, err)
	}
	if reached {
		return "", nil
	}
	return setAsideTag(rec, newSnapshotReader(), f.code, filepath.Base(f.warpPath), tip)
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
		reads:        newSnapshotReader(),
		remote:       originRemoteName,
		branch:       branch,
		parentBranch: parentBranch,
		sha:          sha,
		leaseSHA:     facts.OriginTip,
	})
	return err == nil, err
}
