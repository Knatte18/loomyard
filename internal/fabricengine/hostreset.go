// hostreset.go resets a pair's own code branch on the host for a confined session, origin's branch included.
// It refuses a target off the branch and an origin branch holding commits the local one lacks.

package fabricengine

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// HostHeadOnOwn returns the own branch of the pair at l, and refuses unless the worktree's HEAD names that branch.
// It reads HEAD without following a link.
func HostHeadOnOwn(l *lymcwd.Location) (OwnBranch, error) {
	cfg, err := LoadConfig(ConfigDirs(l))
	if err != nil {
		return OwnBranch{}, err
	}
	own, err := NewTopology(cfg).PairOwnBranch(l, l.WorktreeName)
	if err != nil {
		return OwnBranch{}, err
	}
	geometry, err := dotgit.Read(l.WorktreePath())
	if err != nil {
		return OwnBranch{}, fmt.Errorf("fabricengine: find the git data of %s: %w", l.WorktreePath(), err)
	}
	head, err := ReadTentFile(geometry.GitDir, headFileName)
	if err != nil {
		return OwnBranch{}, fmt.Errorf("fabricengine: read HEAD of %s: %w", l.WorktreePath(), err)
	}
	branch, _ := dotgit.ParseHead(head)
	if refusal := fabriccore.HostResetHeadRefusal(branch, own.Name); refusal != "" {
		return OwnBranch{}, errors.New(refusal)
	}
	return own, nil
}

// HostResetOwnBranch hard-resets the own branch of the pair at l to target.
// It moves the branch on origin first and then locally, and it resets the index and the worktree through host.
// It refuses a target that is not own's tip or an ancestor of it, and an origin branch with commits own's tip lacks.
// The move may take the branch below the pushed tip.
// The origin branch moves under a lease on the tip read here, so an origin that moved since leaves everything unchanged.
// With the environment's push skip set, origin is neither read nor moved.
// The moves are recorded in rec.
func HostResetOwnBranch(l *lymcwd.Location, rec *Mutations, host *HostGit, own OwnBranch, target string) error {
	facts := fabriccore.HostResetFacts{Target: target, OwnName: own.Name}
	// The ref is read by name, since the confined session can move HEAD after any check of it.
	onOwn, err := host.store.IsAncestor(target, own.Ref)
	if err != nil {
		return fmt.Errorf("fabricengine: compare %s with the own branch of %s: %w", target, l.WorktreeName, err)
	}
	facts.TargetOnOwn = onOwn

	var originTip string
	if !EnvSyncOptions().SkipPush {
		written := append([]string{"refs/remotes/" + originRemoteName, "logs/refs/remotes/" + originRemoteName},
			gitrepo.CommonDirLockFiles()...)
		if err := refuseLinkedGitFiles(host.commonDir, written...); err != nil {
			return err
		}
		originTip, facts.OriginOnly, err = remoteOnlyCommitsOf(host.store, host.commonDir, own.Name, own.Tip)
		if err != nil {
			return fmt.Errorf("cannot read the remote task branch of %s: %w; way forward: the operator runs `lym webster reset --to report-head` from a host shell once the remote is reachable", l.WorktreeName, err)
		}
	}

	if refusal := fabriccore.HostResetRefusal(facts); refusal != "" {
		return errors.New(refusal)
	}
	err = host.ResetMoving(rec, own, target, ResetModeHard, ResetMoveOptions{Push: true, PushLease: originTip})
	// With no origin tip nothing was pushed, so the error of a moved branch names no way on by itself.
	if errors.Is(err, gitrepo.ErrRefMoved) && originTip == "" {
		return fmt.Errorf("%w; way forward: the operator runs `lym webster reset --to report-head` from a host shell", err)
	}
	return err
}
