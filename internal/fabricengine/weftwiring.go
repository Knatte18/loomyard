// weftwiring.go implements the weft worktree spawn and teardown helpers for paired topology operations.
// Every branch argument is a concrete, already-suffixed weft branch name; the file never derives one.

package fabricengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/weftname"
)

// RecordsWorktreePath returns the path to a sibling weft worktree with the given slug.
func RecordsWorktreePath(l *lymcwd.Location, slug string) string {
	return weftname.SiblingPath(l.HubPath, slug)
}

// WeftLymDirFor returns the path to the _lym directory within a named slug's weft worktree.
// The _lym junction on the code side points at this path.
func WeftLymDirFor(l *lymcwd.Location, slug string) string {
	return filepath.Join(RecordsWorktreePath(l, slug), l.AnchorRel, lymdirs.LymDirName)
}

// CodeLocation returns the Location of the code worktree that l, a weft sibling, pairs with.
// A cwd reached through a worktree's .scratch link resolves to its weft sibling, so a verb that acts on code needs this.
// An l that is no weft sibling, or whose code worktree directory is absent, comes back unchanged.
func CodeLocation(l *lymcwd.Location) (*lymcwd.Location, error) {
	slug, ok := fabriclayout.WeftWarpSlug(l.WorktreeName)
	if !ok {
		return l, nil
	}
	if info, err := os.Stat(filepath.Join(l.HubPath, slug)); err != nil || !info.IsDir() {
		return l, nil
	}
	return lymcwd.NamedWorktree(l.HubPath, slug)
}

// weftRepoExists reports whether a weft repo exists and is a valid git repository; an unresolvable root reports false.
func weftRepoExists(reader *snapshotReader, l *lymcwd.Location) bool {
	weftRepoRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return false
	}

	info, err := os.Stat(weftRepoRoot)
	if err != nil || !info.IsDir() {
		return false
	}

	_, err = reader.repo(weftRepoRoot).GitDir()
	return err == nil
}

// weftBranchExists reports whether the weft branch exists in the weft repo;
// an unresolvable root or failed read reports false.
func weftBranchExists(reader *snapshotReader, l *lymcwd.Location, branch string) bool {
	weftRepoRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return false
	}
	exists, err := reader.branchExists(weftRepoRoot, branch)
	return err == nil && exists
}

// createWeftWorktree creates a new weft worktree on branch, forked from startPoint to share its merge-base.
// On success it records KindWorktreeCreated at the weft worktree path and KindBranchCreated for branch.
// A zero exit of `-b` means this call created the branch;
// whether it already existed is the caller's adopt-or-create decision.
// Creation is not destruction, so the record is written by hand rather than through the destruction gate.
func createWeftWorktree(rec *Mutations, reader *snapshotReader, l *lymcwd.Location, slug, branch, startPoint string) error {
	weftPath := RecordsWorktreePath(l, slug)
	weftRepoRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return fmt.Errorf("resolve weft repo root: %w", err)
	}
	// Git follows a symlink standing at weftPath itself.
	// A target swapped in after the caller's check would carry the worktree outside the hub;
	// containedWorktreeAdd checks that case.
	if err := containedWorktreeAdd(reader.repo(weftRepoRoot), weftRepoRoot, l.HubPath, weftPath, gitrepo.WorktreeAdd{NewBranch: branch, Start: startPoint}); err != nil {
		return fmt.Errorf("create weft worktree %q for branch %q failed: %w", weftPath, branch, err)
	}
	rec.Append(fabriclayout.KindWorktreeCreated, weftPath, "")
	rec.AppendRef(fabriclayout.KindBranchCreated, branch, refDetail("records", weftRepoRoot, ""))
	if _, err := ensureWeftLockDirAt(reader.repo(weftPath), weftPath); err != nil {
		return fmt.Errorf("create weft lock dir in %q: %w", weftPath, err)
	}
	return nil
}

func removeWarpJunction(rec *Mutations, l *lymcwd.Location, slug string, names []string) error {
	return removeJunctionRecords(rec, WorktreePath(l, slug), WarpJunctions(l, slug, names))
}

// removeJunctionRecords removes each junction best-effort, continuing past failures and accumulating their errors.
// A non-nil error does not mean that no junction was removed.
// container is the containment boundary every junction must resolve strictly below.
// It is passed in because the gated site can only check containment against a parent it receives.
func removeJunctionRecords(rec *Mutations, container string, junctions []WarpJunction) error {
	links := make([]string, len(junctions))
	for i, j := range junctions {
		links[i] = j.Link
	}

	var errs []error
	for _, j := range junctions {
		req := pathRequest{
			what:      "remove warp junction",
			container: container,
			target:    j.Link,
			slug:      nil,
			ownership: ownedWiredJunction(links, j.Target),
			dirtiness: dirtinessNA("a junction holds no content; the weft target it points at is untouched"),
			force:     false,
		}
		if err := removeLink(rec, req); err != nil {
			errs = append(errs, fmt.Errorf("remove warp junction %s: %w", j.Link, err))
		}
	}
	return errors.Join(errs...)
}

// gitEntryName is the entry at a checkout's root that makes it a repository or a linked worktree.
const gitEntryName = ".git"

// weftDirDeregistered reports whether a directory stands at slug's records worktree path that git no longer registers.
// git leaves one behind when its removal of the worktree dropped the registration and then failed on the directory.
// Such a directory holds no work git can read, and it is the removed worktree's own.
// A directory holding a `.git` directory is a repository of its own and reports false.
// So does any path while the records repository cannot be resolved or its worktrees cannot be listed.
func weftDirDeregistered(l *lymcwd.Location, slug string) bool {
	weftPath := RecordsWorktreePath(l, slug)
	info, err := os.Lstat(weftPath)
	if err != nil || !info.IsDir() {
		return false
	}
	if gitInfo, err := os.Lstat(filepath.Join(weftPath, gitEntryName)); err == nil && gitInfo.IsDir() {
		return false
	}
	weftRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return false
	}
	entries, err := List(weftRoot)
	return err == nil && !fabriccore.WorktreeListsLinked(entries, weftPath)
}

// removeWeftWorktree tears down the weft worktree, optionally its local branch, and prunes stale worktree entries.
// It returns the first error among worktree removal, local branch deletion and prune.
// A worktree directory that git deregistered but left on disk is finished by the leftover seam.
// That holds whether this call's git run or an earlier one deregistered it.
func removeWeftWorktree(rec *Mutations, reader *snapshotReader, l *lymcwd.Location, slug, branch string, force, alsoDeleteBranch bool, leftover leftoverSeam) error {
	weftPath := RecordsWorktreePath(l, slug)
	weftRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return fmt.Errorf("resolve weft repo root: %w", err)
	}

	var firstErr error

	if weftDirDeregistered(l, slug) {
		// No git run is left to make, and the gate's ownership check would refuse the unregistered path.
		firstErr = removeWorktreeLeftover(rec, l.HubPath, weftPath, leftover)
	} else {
		req := pathRequest{
			what:      "remove weft worktree",
			container: l.HubPath,
			target:    weftPath,
			slug:      nil,
			ownership: ownedRegisteredLinkedWorktree(weftRoot),
			dirtiness: dirtyScopeAll(reader.repo(weftPath)),
			force:     force,
		}
		firstErr = finishGitWorktreeRemoval(rec, weftRoot, l.HubPath, weftPath, removeGitWorktree(rec, req, weftRoot), leftover)
	}

	if alsoDeleteBranch {
		branchReq := branchRequest{
			what:      "delete weft branch",
			repoDir:   weftRoot,
			branch:    branch,
			ownership: ownedManagedBranch(reader, l),
			dirtiness: dirtyCheckedOutBranch(),
			force:     false,
		}
		if deleteErr := deleteBranch(rec, branchReq); deleteErr != nil && firstErr == nil {
			firstErr = deleteErr
		}
	}

	if err := pruneWorktreeRegistrations(weftRoot); err != nil {
		if firstErr == nil {
			firstErr = err
		}
	}

	return firstErr
}
