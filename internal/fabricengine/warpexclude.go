// warpexclude.go seeds the `fabric.warp_exclude` list into the repository's `info/exclude`.

package fabricengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// seedWarpExcludeLines appends one `/<anchorRel>/<path>` line per path to `info/exclude` of the repository at worktree.
// When anchorRel is ".", the line is `/<path>`.
// The lines are anchored at the repository root, since a slash-free pattern matches at every depth.
// A line already present is skipped, and no line is ever removed, since `info/exclude` is shared by every worktree.
// rec records KindFileWritten on the exclude file only when it changed.
func seedWarpExcludeLines(rec *Mutations, repo *gitrepo.Repo, worktree, anchorRel string, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	excludePath, changed, err := mutateGitExclude(repo, worktree, func(content string) (string, error) {
		return fabriccore.WithExcludeLines(content, fabriccore.WarpExcludeLines(anchorRel, paths)), nil
	})
	if err != nil {
		return err
	}
	if changed {
		rec.Append(fabriclayout.KindFileWritten, excludePath, "")
	}
	return nil
}

// SeedWarpExclude loads fabric's config and seeds its warp exclude list under l's anchor into an exclude file.
// The file belongs to the repository that owns l's warp worktree.
// It returns the listed paths, relative to the anchor, and records no mutation.
func SeedWarpExclude(l *lymcwd.Location) ([]string, error) {
	cfg, err := LoadConfig(ConfigDirs(l))
	if err != nil {
		return nil, err
	}
	paths := cfg.WarpExcludePaths()
	warpPath := l.WorktreePath()
	if err := seedWarpExcludeLines(nil, newSnapshotReader(l.HubPath, nil).repo(warpPath), warpPath, l.AnchorRel, paths); err != nil {
		return nil, err
	}
	return paths, nil
}

// ExcludeWayForward returns the refusal text for a path the warp exclude list does not name.
func ExcludeWayForward(path string) string {
	return fmt.Sprintf("%s is not on fabric's warp exclude list, so it would show as untracked; way forward: add it to the %s key in \"lym config fabric\" and run again", path, configengine.KeyName("fabric", ExcludeListKey))
}
