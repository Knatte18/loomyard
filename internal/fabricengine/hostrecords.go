// hostrecords.go serves the records commit a confined session asks the host to make on its pair's own records branch:
// the host git of the records worktree, the facts a records commit is judged by, and its run.

package fabricengine

import (
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// commitIndexFileName names, in an operation's stage directory, the index a records commit builds its tree in.
const commitIndexFileName = "commit-index"

// OpenHostRecordsGit prepares a HostGit for the records worktree of the pair at l.
// It refuses with nothing changed while the hub's host git policy is missing or not approved.
func OpenHostRecordsGit(l *lymcwd.Location) (*HostGit, error) {
	return openHostGitAt(l.HubPath, RecordsWorktree(l))
}

// ReadHostRecordsFacts reads what judging the records commit op takes, with host open on the records worktree of l.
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
	if !found {
		return HostGitFacts{OwnRefusal: fmt.Sprintf("the pair's records branch %s does not exist", name)}, nil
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
	if tree == tipTree && !op.AllowEmpty {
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
	if err := h.confined.StageIntoIndex(indexPath, pathspecs); err != nil {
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
