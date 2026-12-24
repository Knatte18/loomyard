// warpclean.go checks whether the warp and weft worktrees of a fabric pair are clean.

package fabricengine

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// Clean reports whether both the warp and weft worktrees have no dirty paths, including untracked files.
// The warp check ignores the never-committed structural directories at the anchor and everything beneath them:
// they must not read as code changes, even when their exclude line is missing.
// An untracked link at the anchor into the pair's weft worktree is dirty, with a reason naming its missing exclude line.
// The weft-side check is skipped when the weft worktree does not exist.
// weftExempt names anchor-relative weft paths, or git pathspec globs.
// The weft check ignores them and everything beneath them.
// It returns a non-empty reason when dirty.
func Clean(l *lymcwd.Location, weftExempt ...string) (clean bool, reason string, err error) {
	reader := newSnapshotReader(l.HubPath, nil)
	warpExempt := exemptPathspec(l.AnchorRel, fabriclayout.StructuralNeverCommittedDirs())
	warpReason, err := dirtyReason(reader.repo(l.WorktreePath()), "git status --porcelain", l.WorktreePath(), warpExempt...)
	if err != nil {
		return false, "", err
	}
	warpReason, unexcluded, err := splitUntrackedRecordsLinks(l, warpReason)
	if err != nil {
		return false, "", err
	}

	var weftReason string
	if _, statErr := os.Stat(RecordsWorktree(l)); statErr == nil {
		weftReason, err = dirtyReason(reader.repo(RecordsWorktree(l)), "git status --porcelain", RecordsWorktree(l), exemptPathspec(l.AnchorRel, weftExempt)...)
		if err != nil {
			return false, "", err
		}
	} else if !os.IsNotExist(statErr) {
		return false, "", statErr
	}

	reason = fabriccore.CleanReason(warpReason, weftReason, unexcluded)
	return reason == "", reason, nil
}

// splitUntrackedRecordsLinks splits the warp's `git status --porcelain` output.
// links holds the path of each untracked entry that is a link at the anchor into the pair's weft worktree.
// rest holds every other entry.
// A tracked change at such a path is no untracked entry, so it stays in rest.
func splitUntrackedRecordsLinks(l *lymcwd.Location, status string) (rest string, links []string, err error) {
	var kept []string
	for _, line := range strings.Split(status, "\n") {
		rel, untracked := strings.CutPrefix(line, "?? ")
		if untracked && path.Dir(rel) == filepath.ToSlash(filepath.Clean(l.AnchorRel)) {
			link := filepath.Join(l.WorktreePath(), filepath.FromSlash(rel))
			isLink, err := fslink.IsLink(link)
			if err != nil {
				return "", nil, fmt.Errorf("islink %s: %w", link, err)
			}
			if isLink {
				owned, err := linkIsFabricOwned(l, filepath.Base(l.WorktreePath()), link)
				if err != nil {
					return "", nil, err
				}
				if owned {
					links = append(links, rel)
					continue
				}
			}
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n"), links, nil
}

// exemptPathspec returns a git pathspec for everything except the exempt entries, taken relative to anchorRel.
// It returns nil when exempt is empty.
func exemptPathspec(anchorRel string, exempt []string) []string {
	if len(exempt) == 0 {
		return nil
	}
	pathspec := []string{"."}
	for _, path := range fabriclayout.ScopedPathspec(anchorRel, exempt) {
		pathspec = append(pathspec, ":(exclude)"+filepath.ToSlash(path))
	}
	return pathspec
}

// dirtyReason returns the trimmed `git status --porcelain` output at dir, empty when clean.
// label names the command in wrapped errors.
func dirtyReason(repo *gitrepo.Repo, label, dir string, pathspec ...string) (string, error) {
	_, detail, err := worktreeDirty(scopeAll, repo, dir, pathspec...)
	if err != nil {
		return "", fmt.Errorf("%s: %w", label, err)
	}
	return detail, nil
}
