// pairparts.go holds the read-only reads of what is left of a pair, and the task branches a slug prefix names.

package fabricengine

import (
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// PairParts reports which parts of slug's pair are present, read locally.
func (t *Topology) PairParts(l *lymcwd.Location, slug string) (fabriclayout.PairParts, error) {
	state, err := t.inspectPair(newSnapshotReader(l.HubPath, nil), l, slug)
	if err != nil {
		return fabriclayout.PairParts{}, err
	}
	return fabriclayout.PairParts{
		TaskWorktree:    state.TaskWorktree,
		RecordsWorktree: state.SiblingWorktree,
		RecordsBranch:   state.SiblingBranch,
		TaskBranch:      state.TaskBranch,
		StrayPath:       state.StrayPath,
	}, nil
}

// TaskBranchOnOrigin reports whether slug's task branch exists on the task repository's origin.
// A repository with no origin remote reads false, and a failed lookup on a configured origin is returned.
// More than one branch that another machine's prefix could name is an error.
func (t *Topology) TaskBranchOnOrigin(l *lymcwd.Location, slug string) (bool, error) {
	found, err := t.originTaskBranch(l, slug)
	return found != "", err
}

// TaskBranchSlugs lists the slugs starting with prefix whose task branch exists in the prime's warp repository.
// A task branch counts as a local branch or as an origin remote-tracking branch, as the last fetch left it.
// The result is sorted and has no duplicates, and no network call is made.
func TaskBranchSlugs(prime *lymcwd.Location, prefix string) ([]string, error) {
	cfg, err := LoadConfig(ConfigDirs(prime))
	if err != nil {
		return nil, err
	}
	repo := newSnapshotReader(prime.HubPath, nil).repo(prime.WorktreePath())
	var branches []string
	for _, remote := range []string{"", originRemoteName} {
		names, err := repo.BranchNames(remote)
		if err != nil {
			return nil, err
		}
		branches = append(branches, names...)
	}
	return fabriccore.TaskBranchSlugs(cfg.BranchPrefix, prefix, branches), nil
}
