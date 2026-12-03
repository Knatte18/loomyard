// weftwiring.go implements the weft worktree spawn and teardown helpers for paired topology operations.
//
// These unexported helpers handle the weft-side lifecycle: creating weft worktrees, pushing to the
// weft remote, and tearing down both the weft worktree and branch.
// Every git operation here runs with an explicit cwd (RecordsRepoRoot or RecordsWorktreePath), never an inherited one.
// Operations that spawn git go through gitrepo or the gated primitives of destroy.go.
// The bool-returning predicate weftRepoExists reads through gitrepo, and weftBranchExists through a snapshot reader.
// Their signatures have no error channel, so every outcome collapses to a bool.
// Every branch argument here is a concrete, already-suffixed weft branch name produced by RecordsBranchName.
// This file never derives a branch name itself; branchname.go holds the single derivation point.
//
// Weft branch model: each weft branch forks from its parent's weft branch, a non-orphan sharing a merge-base.
// _lym is isolated by pathspec, not by orphan topology.
// A detached or unborn warp HEAD aborts the spawn before any creation, so no partial state is left.
//
// Push honors the SkipGit and SkipPush options.

package fabricengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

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
// A cwd reached through a worktree's .scratch link resolves to its weft sibling,
// so a verb that acts on code takes the code worktree from here.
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

// weftRepoExists reports, reading through reader, whether a weft repo exists and is a valid git repository.
// An unresolvable weft repo root reports false, the same as an absent directory.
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

// weftBranchExists reports, reading through reader, whether the weft branch exists in the weft repo.
// An unresolvable weft repo root or a failed read reports false, the same as a branch that is absent.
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
// The git call always passes `-b`, so a zero exit means this call created the branch.
// Whether the branch already existed is the caller's adopt-or-create decision, which this function cannot observe.
// Creation is not destruction, so this record is written by hand rather than through the destruction gate.
// The weft repository is reached through reader.
func createWeftWorktree(rec *Mutations, reader *snapshotReader, l *lymcwd.Location, slug, branch, startPoint string) error {
	weftPath := RecordsWorktreePath(l, slug)
	weftRepoRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return fmt.Errorf("resolve weft repo root: %w", err)
	}
	// Git resolves and follows a symlink standing at weftPath itself.
	// A target swapped in during the caller's check-then-act window would carry the worktree outside the hub.
	// The add goes through containedWorktreeAdd, which checks that case; a bare `git worktree add` does not.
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

// removeWarpJunction removes every warp junction for slug.
// It returns nil when all of them are already absent, so a repeat call is safe.
// rec is the calling verb's own recorder, passed through unchanged.
func removeWarpJunction(rec *Mutations, l *lymcwd.Location, slug string, names []string) error {
	return removeJunctionRecords(rec, WorktreePath(l, slug), WarpJunctions(l, slug, names))
}

// removeJunctionRecords removes each junction in a best-effort loop.
// It continues past per-junction failures and accumulates their errors.
// It returns nil if empty or all absent, so a repeat call is safe.
// A non-nil error does not mean that no junction was removed.
//
// container is the containment boundary that every junction must resolve strictly below.
// It is passed in because the gated site can only check containment against a parent it receives.
// Callers pass WorktreePath(l, slug).
// rec is the calling verb's own recorder, passed through to each removal.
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

// removeWeftWorktree tears down the weft worktree, optionally its local branch, and prunes stale worktree entries.
// It returns the first error among worktree removal, local branch deletion and prune.
// rec is the calling verb's own recorder, passed on to every removal this function makes.
// A worktree directory that git deregistered but left on disk is finished by the leftover seam.
// The branch deletion's ownership check reads through reader.
func removeWeftWorktree(rec *Mutations, reader *snapshotReader, l *lymcwd.Location, slug, branch string, force, alsoDeleteBranch bool, leftover leftoverSeam) error {
	weftPath := RecordsWorktreePath(l, slug)
	weftRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return fmt.Errorf("resolve weft repo root: %w", err)
	}

	var firstErr error

	req := pathRequest{
		what:      "remove weft worktree",
		container: l.HubPath,
		target:    weftPath,
		slug:      nil,
		ownership: ownedRegisteredLinkedWorktree(weftRoot),
		dirtiness: dirtyScopeAll(reader.repo(weftPath)),
		force:     force,
	}
	if err := finishGitWorktreeRemoval(rec, weftRoot, l.HubPath, weftPath, removeGitWorktree(rec, req, weftRoot), leftover); err != nil {
		firstErr = err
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
