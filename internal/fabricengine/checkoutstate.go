// checkoutstate.go holds the read-only readings of the two checkouts of a pair:
// CheckoutStates reads each checkout's HEAD, changed tracked paths and untracked paths.
// RecordsPathsChangedSince lists the weft paths committed since a revision.

package fabricengine

import (
	"errors"
	"fmt"
	"sort"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// CheckoutStates reads the state of the warp (code) checkout and of the weft (records) worktree paired with l.
// It reads only; a path ignored by either checkout's rules is in neither list.
func CheckoutStates(l *lymcwd.Location) (code, records fabriclayout.CheckoutState, err error) {
	reader := newSnapshotReader(l.HubPath, nil)
	code, err = readCheckoutState(reader.repo(l.WorktreePath()), l.WorktreePath())
	if err != nil {
		return fabriclayout.CheckoutState{}, fabriclayout.CheckoutState{}, err
	}
	records, err = readCheckoutState(reader.repo(RecordsWorktree(l)), RecordsWorktree(l))
	if err != nil {
		return fabriclayout.CheckoutState{}, fabriclayout.CheckoutState{}, err
	}
	return code, records, nil
}

// readCheckoutState reads the HEAD, changed tracked paths and untracked paths of the checkout at root.
// repo is the handle on root.
func readCheckoutState(repo *gitrepo.Repo, root string) (fabriclayout.CheckoutState, error) {
	state := fabriclayout.CheckoutState{Root: root}

	head, err := repo.CurrentSHA()
	if err != nil && !errors.Is(err, gitrepo.ErrNoCommits) {
		return fabriclayout.CheckoutState{}, fmt.Errorf("fabricengine: read HEAD of %s: %w", root, err)
	}
	state.Head = head

	dirty, err := trackedDirtyPaths(repo, root)
	if err != nil {
		return fabriclayout.CheckoutState{}, err
	}
	untracked, err := repo.UntrackedFiles()
	if err != nil {
		return fabriclayout.CheckoutState{}, fmt.Errorf("fabricengine: list untracked paths of %s: %w", root, err)
	}
	state.Changed, state.Untracked = fabriccore.CheckoutPaths(root, dirty, untracked)
	return state, nil
}

// RecordsPathsChangedSince returns the weft paths whose committed content differs between rev and the weft HEAD.
// The paths are slash-separated, relative to the weft worktree's root, sorted and never nil.
func RecordsPathsChangedSince(l *lymcwd.Location, rev string) ([]string, error) {
	changed, err := newSnapshotReader(l.HubPath, nil).repo(RecordsWorktree(l)).ChangedFilesSince(rev)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: list weft paths changed since %s: %w", rev, err)
	}
	paths := append([]string{}, changed...)
	sort.Strings(paths)
	return paths, nil
}
