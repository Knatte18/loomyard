// addparent.go resolves the parent pair that a new pair forks from, when the caller names one.
// It holds the pre-flight refusals for a parent that cannot be forked from, each naming the way forward.

package fabricengine

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// addParent is the pair that a new pair forks from:
// its worktree location, the branch checked out there, the records branch of that branch, and the commit at its HEAD.
type addParent struct {
	location      *lymcwd.Location
	branch        string
	recordsBranch string
	headSHA       string
}

// resolveAddParent resolves the pair slug parent of l's hub into the fork point of a new pair.
// It refuses a parent that is not a live pair of the hub, or that is the prime.
// It refuses a parent on a detached HEAD or an unborn branch.
// It refuses a parent whose checked-out branch is not its own pair branch.
// A branch is its own pair branch under the configured prefix, as the bare slug, or as any branch with a records branch;
// the last case covers a pair made under another prefix.
// Each refusal names the way forward.
// It reads and mutates nothing.
func resolveAddParent(l *lymcwd.Location, cfg Config, parent string) (addParent, error) {
	entries, err := List(l.AnchorPath())
	if err != nil {
		return addParent{}, err
	}
	parentPath := filepath.Clean(WorktreePath(l, parent))
	facts := fabriccore.AddParentFacts{Parent: parent, ParentPath: parentPath}
	for _, entry := range entries {
		if entry.Prunable || filepath.Clean(filepath.FromSlash(entry.Path)) != parentPath {
			continue
		}
		facts.Found, facts.IsPrime = true, entry.Main
	}
	// Asked before any read of the parent, so a read that fails there never hides these two refusals.
	if refusal := fabriccore.RefuseAddParent(facts); refusal != nil {
		return addParent{}, refusal
	}

	location, err := lymcwd.ResolveWorktree(parentPath)
	if err != nil {
		return addParent{}, fmt.Errorf("resolve the worktree of --parent %q: %w", parent, err)
	}
	reader := newSnapshotReader(l.HubPath, nil)
	branch, detached, err := reader.headRef(parentPath)
	if err != nil {
		return addParent{}, fmt.Errorf("read HEAD of --parent %q: %w", parent, err)
	}
	headSHA, shaErr := reader.headCommit(parentPath)
	facts.HeadRead = true
	facts.DetachedOrUnborn = detached || errors.Is(shaErr, gitrepo.ErrNoCommits)
	if !facts.DetachedOrUnborn && shaErr != nil {
		return addParent{}, fmt.Errorf("read HEAD commit of --parent %q: %w", parent, shaErr)
	}
	facts.Branch, facts.PairNames = branch, pairBranchNames(cfg, parent)
	facts.HasRecordsBranch = !facts.DetachedOrUnborn && !slices.Contains(facts.PairNames, branch) &&
		weftBranchExists(reader, l, fabriclayout.RecordsBranchName(branch))
	if refusal := fabriccore.RefuseAddParent(facts); refusal != nil {
		return addParent{}, refusal
	}
	return addParent{location: location, branch: branch, recordsBranch: fabriclayout.RecordsBranchName(branch), headSHA: headSHA}, nil
}
