// hostbolt.go serves the board commit and the board pull a confined session asks the host to make in its hub's board.
// It reads the facts each is judged by, and runs them.
// The Bolt checkout is the records store's main checkout, where no confined host git opens.
// Their git therefore runs in this process, as every host verb's git there does.

package fabricengine

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// ReadHostBoltFacts reads what judging the board commit or board pull op takes in the Bolt checkout of hubPath.
// The own branch is the branch the checkout's HEAD names; a detached HEAD or an unborn branch is the refusal.
// No read runs a filter of the checkout or of a repository nested in it.
func ReadHostBoltFacts(hubPath string, op HostGitOp) (HostGitFacts, error) {
	boltDir := fabriclayout.BoltDir(hubPath)
	geometry, err := dotgit.Read(boltDir)
	if err != nil {
		return HostGitFacts{}, fmt.Errorf("fabricengine: find the git data of %s: %w", boltDir, err)
	}
	var facts HostGitFacts
	if err := readHeadFacts(boltDir, geometry.GitDir, gitrepo.NewAtGitDir(geometry.CommonDir), &facts); err != nil {
		return HostGitFacts{}, err
	}
	if refusal := fabriccore.HostBoltHeadRefusal(boltDir, facts.HeadRef, facts.HeadCommit); refusal != "" {
		return HostGitFacts{OwnRefusal: refusal}, nil
	}
	facts.OwnName, facts.OwnTip = facts.HeadRef, facts.HeadCommit
	unfinished, err := ReadUnfinishedOperations(geometry.GitDir)
	if err != nil {
		return HostGitFacts{}, err
	}
	facts.InProgress, facts.MergeInProgress = unfinished.InProgress, unfinished.MergeInProgress
	if op.Kind == HostGitBoardCommit {
		repo := gitrepo.New(boltDir)
		nested, err := embeddedRepositories(repo, boltDir, op.Pathspecs)
		if err != nil {
			return HostGitFacts{}, err
		}
		gitlinks, err := repo.IndexGitlinks(filepath.Join(geometry.GitDir, indexFileName), op.Pathspecs)
		if err != nil {
			return HostGitFacts{}, err
		}
		facts.Embedded = append(nested, gitlinks...)
		slices.Sort(facts.Embedded)
		facts.Embedded = slices.Compact(facts.Embedded)
	}
	return facts, nil
}

// RunHostBoltOperation runs op, which the caller admitted, in the Bolt checkout of the hub at hubPath.
// A board commit commits the worktree content of its pathspecs alone.
// It answers the commit, empty when they change nothing.
// It takes no board write lock, since the confined verb that asks for it holds that lock across its request.
// A board pull brings the board up to date as any Bolt pull does, and takes the board's push lock and write lock itself.
// It answers the skip that left the board where it was.
// A failure answers exit status 1 with its text, which names the way forward.
func RunHostBoltOperation(hubPath string, op HostGitOp) HostGitResult {
	bolt := NewBolt(fabriclayout.BoltDir(hubPath))
	switch op.Kind {
	case HostGitBoardCommit:
		sha, _, err := bolt.CommitPathsHeld(op.Message, op.Pathspecs)
		if err != nil {
			return HostGitResult{ExitCode: 1, Stderr: err.Error() + "\n"}
		}
		return HostGitResult{Commit: sha}
	case HostGitBoardPull:
		skip, detail, err := bolt.Pull(SyncOptions{}, NewMutations(hubPath))
		if err != nil {
			return HostGitResult{ExitCode: 1, Stderr: err.Error() + "\n"}
		}
		return HostGitResult{Skip: skip, SkipDetail: detail}
	}
	return HostGitResult{ExitCode: 1, Stderr: fmt.Sprintf("fabricengine: no host operation %q in the Bolt checkout\n", op.Kind)}
}
