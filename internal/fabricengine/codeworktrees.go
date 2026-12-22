// codeworktrees.go holds the path-based reads of a hub's code worktrees:
// listing them, opening one's fabric handle, and checking whether a pair is complete.

package fabricengine

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// CodeWorktrees lists the code worktrees of the repository that the worktree at worktreePath belongs to.
// The main worktree comes first.
// A prunable entry and an entry whose directory no longer exists are skipped.
// So is an entry with no records sibling on a subdirectory-anchored hub, with a warning, since it has no anchor yet.
// Any other failure to resolve an entry is returned naming its path.
func CodeWorktrees(worktreePath string) ([]fabriclayout.CodeWorktree, error) {
	entries, err := List(worktreePath)
	if err != nil {
		return nil, err
	}
	var worktrees []fabriclayout.CodeWorktree
	for _, entry := range entries {
		path := filepath.Clean(filepath.FromSlash(entry.Path))
		dirGone := !entry.Prunable && requireDir(path) != nil
		if skip, _ := fabriccore.CodeWorktreeSkip(entry.Prunable, dirGone, false); skip {
			continue
		}
		l, err := lymcwd.ResolveWorktree(path)
		if skip, warn := fabriccore.CodeWorktreeSkip(false, false, errors.Is(err, lymcwd.ErrRecordsSiblingMissing)); skip {
			if warn {
				logger.Warn("fabricengine: a pair with no records sibling is left out of the code worktrees", "worktree", path, "error", err)
			}
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("fabricengine: resolve code worktree %s: %w", path, err)
		}
		worktrees = append(worktrees, fabriclayout.CodeWorktree{Path: path, Anchor: l.AnchorPath(), Main: entry.Main})
	}
	return worktrees, nil
}

// OpenCodeWorktree resolves the worktree root at path and opens its fabric handle.
// A path that does not exist returns an *ErrMissingPath naming it.
func OpenCodeWorktree(path string) (*Fabric, error) {
	if err := requireDir(path); err != nil {
		return nil, err
	}
	l, err := lymcwd.ResolveWorktree(path)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: resolve code worktree %s: %w", path, err)
	}
	return Open(l)
}

// PairCompleteAt reports whether the pair whose worktree root is path is complete, with the reason when it is not.
// A path that does not exist returns an *ErrMissingPath naming it.
func PairCompleteAt(path string) (ok bool, reason string, err error) {
	if err := requireDir(path); err != nil {
		return false, "", err
	}
	l, err := lymcwd.ResolveWorktree(path)
	if errors.Is(err, lymcwd.ErrRecordsSiblingMissing) {
		return false, fabriccore.PairIncompleteReason(fabriccore.PairCompleteFacts{SiblingMissing: true}), nil
	}
	if err != nil {
		return false, "", fmt.Errorf("fabricengine: resolve code worktree %s: %w", path, err)
	}
	return PairComplete(l)
}
