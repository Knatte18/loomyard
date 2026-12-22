// hostrecords.go serves the records commit and the records pull a confined session asks the host to make.
// Each acts on the pair's own records branch.
// It holds the host git of the records worktree, the facts each is judged by, and their runs.

package fabricengine

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// commitIndexFileName names, in an operation's stage directory, the index a records commit builds its tree in.
const commitIndexFileName = "commit-index"

// OpenHostRecordsGit prepares a HostGit for the records worktree of the pair at l.
// It refuses with nothing changed while the hub's host git policy is missing or not approved.
func OpenHostRecordsGit(l *lymcwd.Location) (*HostGit, error) {
	return openHostGitAt(l.HubPath, RecordsWorktree(l), true)
}

// ReadHostRecordsFacts reads what judging the records commit or records pull op takes.
// host is open on the records worktree of l.
// The own branch is the records branch of the pair's own code branch, found by the pair's name, never by following HEAD.
// No read runs a filter of the worktree or of a repository nested in it.
// It refuses the prime worktree, which has no own branch.
func ReadHostRecordsFacts(host *HostGit, l *lymcwd.Location, op HostGitOp) (HostGitFacts, error) {
	code, refusal, err := readOwnBranch(l)
	if err != nil || refusal != "" {
		return HostGitFacts{OwnRefusal: refusal}, err
	}
	name := fabriclayout.RecordsBranchName(code.Name)
	tip, found, err := refTip(host.store, "refs/heads/"+name)
	if err != nil {
		return HostGitFacts{}, err
	}
	if refusal := fabriccore.HostRecordsBranchRefusal(name, found); refusal != "" {
		return HostGitFacts{OwnRefusal: refusal}, nil
	}
	return host.readWorktreeFacts(HostGitFacts{OwnName: name, OwnTip: tip}, op)
}

// runHostRecordsCommit stages op's pathspecs into the records worktree's index.
// It then commits on own the worktree content of those pathspecs alone, over own's tip.
// Any other staged path stays staged and out of the commit.
// It answers the commit, and empty when the pathspecs change nothing and op admits no empty commit.
// It takes no records write lock: the confined verb that asks for the commit holds that lock across its request.
func runHostRecordsCommit(rec *Mutations, host *HostGit, own OwnBranch, op HostGitOp) (string, error) {
	if err := refuseLinkedRecordsGitFiles(host.worktree); err != nil {
		return "", err
	}
	if err := host.Stage(rec, op.Pathspecs); err != nil {
		return "", err
	}
	tipTree, err := host.store.CommitTree(own.Tip)
	if err != nil {
		return "", err
	}
	tree, err := host.treeOverTip(tipTree, op.Pathspecs)
	if err != nil {
		return "", err
	}
	if fabriccore.HostRecordsCommitSkips(tree == tipTree, op.AllowEmpty) {
		return "", nil
	}
	sha, err := host.store.WriteCommitTree(tree, []string{own.Tip}, op.Message)
	if err != nil {
		return "", err
	}
	if err := moveOwnRef(rec, host.store, own, sha, hostRunReason+"records commit"); err != nil {
		return "", err
	}
	return sha, nil
}

// runHostRecordsPull fast-forwards own, with the records worktree's index and worktree, to the branch's upstream.
// It first fetches the records store under its remote-refs lock.
// As `git pull --ff-only` does, it keeps the uncommitted changes the move does not overwrite.
// It moves nothing for a branch that already holds its upstream's tip, ahead of it or level.
// It refuses with nothing moved a branch with no upstream, one that has diverged from its upstream,
// and a move that fails, such as one that would overwrite an uncommitted change.
// It moves the branch by compare-and-swap before the worktree, and moves it back when the worktree move fails.
// It takes no records write lock: the confined verb that asks for the pull may hold that lock across its request.
func runHostRecordsPull(rec *Mutations, host *HostGit, own OwnBranch) error {
	if err := refuseLinkedRecordsGitFiles(host.worktree); err != nil {
		return err
	}
	// The fetch waits for the remote-refs lock, whose holder the host git's start may hold frozen.
	release, free, err := host.store.TryHoldRemoteRefs()
	if err != nil {
		return err
	}
	if free {
		err = release()
	} else {
		err = host.runner.Suspend()
	}
	if err != nil {
		return err
	}
	if err := host.store.Fetch(); err != nil {
		return fmt.Errorf("fabricengine: fetch the records store for %s: %w", own.Name, err)
	}
	upstream, err := recordsPullTarget(host.store, own)
	if err != nil || upstream == "" {
		return err
	}
	if err := host.refuseHeldIndex(); err != nil {
		return err
	}
	if err := moveOwnRef(rec, host.store, own, upstream, hostRunReason+"records pull"); err != nil {
		return err
	}
	if err := host.confined.ReadTreeMove(own.Tip, upstream); err != nil {
		moved := OwnBranch{Name: own.Name, Ref: own.Ref, Tip: upstream}
		if backErr := moveOwnRef(rec, host.store, moved, own.Tip, hostRunReason+"records pull undo"); backErr != nil {
			return errors.Join(host.asRefusal(err), backErr)
		}
		return fmt.Errorf("fabricengine: the move of the index and worktree of %s to its upstream failed, so nothing moved; "+
			"way forward: commit or drop an uncommitted change the cause names, or otherwise run the lym verb again: %w",
			own.Name, host.asRefusal(err))
	}
	return nil
}

// recordsPullTarget returns the commit a pull of own fast-forwards to, empty when own holds it already.
// It reads the upstream and its ancestry only as far as the pull's rule asks, and answers the rule's refusal as an error.
func recordsPullTarget(store *gitrepo.Repo, own OwnBranch) (string, error) {
	upstreamRef, err := store.BranchUpstreamRef(own.Name)
	if err != nil {
		return "", err
	}
	facts := fabriccore.HostRecordsPullFacts{OwnName: own.Name, OwnTip: own.Tip, UpstreamRef: upstreamRef}
	for {
		step, refusal := fabriccore.HostRecordsPull(facts)
		switch step {
		case fabriccore.HostPullRefuse:
			return "", errors.New("fabricengine: " + refusal)
		case fabriccore.HostPullNothing:
			return "", nil
		case fabriccore.HostPullFastForward:
			return facts.UpstreamTip, nil
		case fabriccore.HostPullReadUpstream:
			facts.UpstreamRead = true
			facts.UpstreamTip, _, err = refTip(store, upstreamRef)
		case fabriccore.HostPullReadOwnHolds:
			var holds bool
			holds, err = store.IsAncestor(facts.UpstreamTip, own.Tip)
			facts.OwnHoldsUpstream = &holds
		case fabriccore.HostPullReadUpstreamHolds:
			var holds bool
			holds, err = store.IsAncestor(own.Tip, facts.UpstreamTip)
			facts.UpstreamHoldsOwn = &holds
		}
		if err != nil {
			return "", err
		}
	}
}

// treeOverTip writes the tree tipTree with the worktree content of pathspecs over it, and returns the tree.
// It builds the tree in an index of its own in the stage directory, so the worktree's index is not read.
// A gitlink under pathspecs refuses.
func (h *HostGit) treeOverTip(tipTree string, pathspecs []string) (string, error) {
	if len(pathspecs) == 0 {
		return tipTree, nil
	}
	indexPath := filepath.Join(h.stageDir, commitIndexFileName)
	if err := h.confined.ReadTreeIntoIndex(indexPath, tipTree); err != nil {
		return "", h.asRefusal(err)
	}
	if err := h.addInOwnStart((*gitrepo.Repo).StageIntoIndex, indexPath, pathspecs); err != nil {
		return "", h.asRefusal(err)
	}
	if err := h.refuseGitlinks(indexPath, pathspecs); err != nil {
		return "", err
	}
	tree, err := h.confined.WriteIndexTree(indexPath)
	if err != nil {
		return "", h.asRefusal(err)
	}
	return tree, nil
}
