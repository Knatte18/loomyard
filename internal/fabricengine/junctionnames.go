// junctionnames.go turns the repo-wide fabric.yaml pathspec into the wired name set the junction primitives use.
// Wiring callers take names only from WiredNames or RepoWiredNames, so the hub-reserved-name guard cannot be skipped.

package fabricengine

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// pathspecNames returns the pathspec/commit-routing set for cfg.
// It never contains a fabriclayout.StructuralNeverCommittedDirs entry, because committing such a path would be a bug.
func pathspecNames(cfg Config) []string {
	return fabriccore.PathspecNames(cfg.Dirs())
}

// PathspecNames loads the fabric config under dirs and returns its pathspec/commit-routing name set.
// A weft sync must take its names from here, never from the raw directory list, because the config may omit `_lym`.
func PathspecNames(dirs configengine.Dirs) ([]string, error) {
	cfg, err := LoadConfig(dirs)
	if err != nil {
		return nil, err
	}
	return pathspecNames(cfg), nil
}

// BoardWriteLockPath returns the absolute path to the Bolt write lock file of hub, creating its directory.
func BoardWriteLockPath(hub string) (string, error) {
	return BoltLockPath(fabriclayout.BoltDir(hub), fabriclayout.BoardWriteLockFile)
}

// BoltLockPath returns the path of the lock file named name in the Bolt checkout at boltDir.
// The file sits in the checkout's never-tracked lock directory, which BoltLockPath creates,
// so a stage-all board commit never sweeps a lock in.
func BoltLockPath(boltDir, name string) (string, error) {
	path := lock.TrackedLockPath(boltDir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", fmt.Errorf("fabricengine: create the Bolt lock directory of %s: %w", boltDir, err)
	}
	return path, nil
}

// ConfigDirs returns the directories that a layered config load for the location draws from:
// the anchor, plus the hub's Bolt checkout and the paired weft checkout when each exists as a directory.
// A stat failure other than absence is treated as absence and logged,
// and a loader then degrades or refuses under its own base-layer rule.
// A hub of the old layout, which holds no Bolt checkout, is told as the reason for the absent board dir,
// so a refusal names the clone that replaces it.
// Beside a Bolt checkout, the hub's prime is marked as such, since its tracked config is the Bolt checkout's.
func ConfigDirs(l *lymcwd.Location) configengine.Dirs {
	dirs := configengine.Dirs{
		Anchor:  l.AnchorPath(),
		Board:   existingDirOrLog(fabriclayout.BoltDir(l.HubPath), "fabricengine: Bolt checkout not statable, loading the standalone config stack"),
		Records: existingDirOrLog(RecordsWorktree(l), "fabricengine: weft checkout not statable, telling no records checkout"),
	}
	if dirs.Board == "" {
		dirs.NoBoard = oldLayoutWayForward(l)
	} else {
		dirs.Prime = isMainWorktree(l.WorktreePath())
	}
	return dirs
}

// isMainWorktree reports whether the worktree at root is its repository's main worktree, which in a hub is the prime.
// It reads the `.git` entry and spawns nothing.
// A root whose `.git` entry does not read is no main worktree.
func isMainWorktree(root string) bool {
	geometry, err := dotgit.Read(root)
	return err == nil && geometry.GitDir == geometry.CommonDir
}

// existingDirOrLog returns path when it exists as a directory and the empty string otherwise.
// A stat failure other than absence is logged as a warning, with the path and the error.
func existingDirOrLog(path, warning string) string {
	info, err := os.Stat(path)
	switch {
	case err == nil && info.IsDir():
		return path
	case err != nil && !os.IsNotExist(err):
		logger.Warn(warning, "path", path, "error", err)
	}
	return ""
}

// WiredNames loads the fabric config under dirs and returns its wired name-set.
// The set is the structural directories plus the pathspec directory names.
// The wiring guard filters only the pathspec names:
// a structural name is never filtered, which is why `.lym` must stay out of the reserved names.
// The set is wider than the pathspec set by the structural never-committed directories.
// Those are junctioned and excluded but never named in a git invocation.
// It returns a nil set and the error when the config fails to load, with no fallback default.
func WiredNames(dirs configengine.Dirs) ([]string, error) {
	cfg, err := LoadConfig(dirs)
	if err != nil {
		return nil, err
	}
	return fabriccore.JunctionNames(cfg.Dirs()), nil
}

// RepoWiredNames returns the wired name-set of the repo-wide fabric config, read through the given location.
// Every worktree therefore converges on the one repo-wide pathspec, not its own weft base.
func RepoWiredNames(l *lymcwd.Location) ([]string, error) {
	return WiredNames(ConfigDirs(l))
}
