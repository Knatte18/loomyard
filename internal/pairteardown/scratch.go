// scratch.go removes what a removed pair left outside its worktrees:
// the temporary directories of its ended agent sessions and the folders its tents had outside it.

package pairteardown

import (
	"slices"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// endedScratchDirs returns the temporary directories of the ended agent sessions that ran in the pair slug's worktree.
// Call it before the pair is removed, since the pair's own files help to find the sessions.
// A lookup that fails is logged, and its directories are left out.
func (t *Teardown) endedScratchDirs(slug string) []string {
	pair, err := lymcwd.NamedWorktree(t.prime.HubPath, slug)
	if err != nil {
		logger.Warn("pairteardown: could not locate the pair, so its sessions' temporary directories stay", "slug", slug, "error", err)
		return nil
	}
	launchDirs := slices.Compact([]string{pair.WorktreePath(), pair.AnchorPath()})
	var found []string
	for engine, reads := range shuttleengines.RecordReaders(fabricengine.ConfigDirs(pair)) {
		if reads.Scratch == nil {
			continue
		}
		for _, launchDir := range launchDirs {
			dirs, err := reads.Scratch.EndedScratchDirs(launchDir)
			if err != nil {
				logger.Warn("pairteardown: could not find the sessions' temporary directories, so they stay", "slug", slug, "engine", engine, "error", err)
				continue
			}
			found = append(found, dirs...)
		}
	}
	slices.Sort(found)
	return slices.Compact(found)
}

// dropTentFiles removes the folders that the tents of the removed pair slug had outside the pair:
// the one they handed files over through, and the one of the gate runs their calls started.
// A failure is only logged.
func (t *Teardown) dropTentFiles(slug string) {
	for _, dir := range []string{fabriclayout.TentFilesDir(t.prime.HubPath, slug), fabriclayout.TentRunsDir(t.prime.HubPath, slug)} {
		if err := lymtemp.RemoveTree(dir); err != nil {
			logger.Warn("pairteardown: could not remove the folder of the pair's tents", "slug", slug, "dir", dir, "error", err)
		}
	}
}

// removeScratchDirs removes dirs, the temporary directories of the removed pair slug's ended sessions.
// One that a live process uses stays, and all stay when that cannot be told.
// A failure is only logged.
func removeScratchDirs(slug string, dirs []string) {
	if len(dirs) == 0 {
		return
	}
	used, err := proc.PathsInUse(dirs)
	if err != nil {
		logger.Warn("pairteardown: could not tell which of the sessions' temporary directories are in use, so they stay", "slug", slug, "error", err)
		return
	}
	for _, dir := range dirs {
		if used[dir] {
			logger.Warn("pairteardown: a live process uses a session's temporary directory, so it stays", "slug", slug, "dir", dir)
			continue
		}
		if err := lymtemp.RemoveTree(dir); err != nil {
			logger.Warn("pairteardown: could not remove a session's temporary directory", "slug", slug, "dir", dir, "error", err)
			continue
		}
		logger.Info("pairteardown: removed the temporary directory of an ended session", "slug", slug, "dir", dir)
	}
}
