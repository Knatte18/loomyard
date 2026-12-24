// checkoutstate.go holds the read-only readings of the two checkouts of a pair.

package fabricengine

import (
	"errors"
	"fmt"
	"sort"
	"strings"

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

// readCheckoutState returns the state of the checkout at root, whose repository is repo.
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

// RecordsCommit is one weft commit: its subject line and the paths it changed.
type RecordsCommit struct {
	// Subject is the first line of the commit's message.
	Subject string
	// Paths are the slash-separated paths the commit changed against its first parent, relative to the weft worktree's root.
	Paths []string
}

// RecordsCommitsSince returns the weft commits reachable from the weft HEAD and not from rev, newest first.
func RecordsCommitsSince(l *lymcwd.Location, rev string) ([]RecordsCommit, error) {
	repo := newSnapshotReader(l.HubPath, nil).repo(RecordsWorktree(l))
	wrap := func(err error) error { return fmt.Errorf("fabricengine: list the weft commits since %s: %w", rev, err) }
	head, err := repo.CurrentSHA()
	if err != nil {
		return nil, wrap(err)
	}
	shas, err := repo.CommitsNotIn(head, rev)
	if err != nil {
		return nil, wrap(err)
	}
	commits := make([]RecordsCommit, 0, len(shas))
	for _, sha := range shas {
		detail, err := repo.CommitDetail(sha)
		if err != nil {
			return nil, wrap(err)
		}
		subject, _, _ := strings.Cut(detail.Message, "\n")
		commits = append(commits, RecordsCommit{Subject: subject, Paths: detail.Paths})
	}
	return commits, nil
}

// RecordsFileAt returns relPath, relative to the weft worktree's root, as stored in the weft commit rev.
// found is false with a nil error when the path is absent at rev.
func RecordsFileAt(l *lymcwd.Location, rev, relPath string) ([]byte, bool, error) {
	data, err := newSnapshotReader(l.HubPath, nil).repo(RecordsWorktree(l)).FileAtRevision(rev, relPath)
	if err != nil {
		if errors.Is(err, gitrepo.ErrPathNotAtRevision) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("fabricengine: read the weft path %s at %s: %w", relPath, rev, err)
	}
	return data, true, nil
}
