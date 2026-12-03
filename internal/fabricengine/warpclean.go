// warpclean.go checks whether the warp and weft worktrees of a fabric pair are clean.
// A pair is dirty when either side has uncommitted or untracked paths.

package fabricengine

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// Clean reports whether both the warp and weft worktrees have no dirty paths, including untracked files.
// The weft-side check is skipped when the weft worktree does not exist.
// weftExempt names anchor-relative weft paths, or git pathspec globs, whose dirty content the weft-side check ignores.
// Each path also exempts everything beneath it.
// It returns a non-empty reason when dirty, and a non-nil error for a system failure.
func Clean(l *lymcwd.Location, weftExempt ...string) (clean bool, reason string, err error) {
	reader := newSnapshotReader(l.HubPath, nil)
	warpReason, err := dirtyReason(reader.repo(l.WorktreePath()), "git status --porcelain", l.WorktreePath())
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

	reason = fabriccore.CleanReason(warpReason, weftReason)
	return reason == "", reason, nil
}

// exemptPathspec returns the status pathspec that matches the whole worktree except the exempt paths.
// Each exempt path is anchor-relative and scoped under anchorRel.
// It returns nil when exempt is empty, so the probe runs unscoped.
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

// dirtyReason runs `git status --porcelain` at dir, limited to pathspec when given, and returns its trimmed output.
// The output is empty when clean and non-empty when dirty.
// label names the command in wrapped errors so a warp-vs-weft spawn failure is distinguishable.
// repo is the handle on dir.
func dirtyReason(repo *gitrepo.Repo, label, dir string, pathspec ...string) (string, error) {
	_, detail, err := worktreeDirty(scopeAll, repo, dir, pathspec...)
	if err != nil {
		return "", fmt.Errorf("%s: %w", label, err)
	}
	return detail, nil
}
