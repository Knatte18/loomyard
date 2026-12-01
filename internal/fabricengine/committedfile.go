// committedfile.go reads one anchored file as committed, at HEAD or at every first-parent commit that changed it.
// A caller never names the side of the pair that holds the file.
// Uncommitted edits to the working-tree copy never show.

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

// CommittedAnchoredFile returns relPath's contents as committed at HEAD.
// It is unaffected by any uncommitted edit to the working-tree copy.
//
// relPath is anchor-relative, so a caller never joins the anchor path itself.
// The commit target is the records worktree that l resolves to.
//
// found is false with a nil error when the path is absent at HEAD or HEAD is unborn;
// every other failure is an error.
// It is read-only, so the Fabric Git Invariant exempts it from the commit seam.
func CommittedAnchoredFile(l *lymcwd.Location, relPath string) (data []byte, found bool, err error) {
	repo := gitrepo.New(RecordsWorktree(l))
	sha, err := repo.CurrentSHA()
	if err != nil {
		if errors.Is(err, gitrepo.ErrNoCommits) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("fabricengine: resolve HEAD for %s: %w", relPath, err)
	}

	scoped := fabriclayout.ScopedPathspec(l.AnchorRel, []string{relPath})[0]
	data, err = repo.FileAtRevision(sha, filepath.ToSlash(scoped))
	if err != nil {
		if errors.Is(err, gitrepo.ErrPathNotAtRevision) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("fabricengine: read %s at %s: %w", relPath, sha, err)
	}
	return data, true, nil
}

// AnchoredFileFirstParentHistory returns relPath's contents at each records-branch first-parent commit that changed it.
// The versions come newest first, in first-parent order and never in committer time.
// Commits made within the same second therefore keep their order.
// A commit counts as changing the path when the path differs from the commit's first parent;
// a root commit counts every path as changed.
// A commit that deleted the path holds no contents and is skipped.
//
// relPath is anchor-relative, and the commit target is the records worktree that l resolves to.
// A path with no history, or an unborn HEAD, returns an empty slice and a nil error;
// every other failure is an error naming the path.
// It is read-only, so the Fabric Git Invariant exempts it from the commit seam.
func AnchoredFileFirstParentHistory(l *lymcwd.Location, relPath string) ([]fabriclayout.AnchoredFileVersion, error) {
	repo, line, err := recordsFirstParentLine(l)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: list history for %s: %w", relPath, err)
	}
	versions := []fabriclayout.AnchoredFileVersion{}
	if len(line) == 0 {
		return versions, nil
	}

	scoped := filepath.ToSlash(fabriclayout.ScopedPathspec(l.AnchorRel, []string{relPath})[0])
	changed, err := repo.FirstParentPathCommits(line[0], scoped)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: list commits that changed %s: %w", relPath, err)
	}
	positions := fabriccore.FirstParentPositions(line)
	for _, sha := range changed {
		data, err := repo.FileAtRevision(sha, scoped)
		if err != nil {
			if errors.Is(err, gitrepo.ErrPathNotAtRevision) {
				continue
			}
			return nil, fmt.Errorf("fabricengine: read %s at %s: %w", relPath, sha, err)
		}
		versions = append(versions, fabriclayout.AnchoredFileVersion{SHA: sha, Position: positions[sha], Data: data})
	}
	return versions, nil
}
