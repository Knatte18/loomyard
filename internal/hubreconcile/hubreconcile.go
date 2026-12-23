// hubreconcile.go declares the hub config walk's geometry, options, entry point and error types.

package hubreconcile

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/logger"
)

// DefaultLockWait bounds how long Ensure waits for the hub lock when Options.LockWait is zero.
// It is well above a walk with no contended pair lock.
const DefaultLockWait = 2 * time.Minute

// Geometry holds the paths of one hub that the walk works on.
type Geometry struct {
	// BoardDir is the hub's Bolt checkout: the hub-wide config is at _lym/config/, the stamp and lock at .lym/config/.
	BoardDir string
	// WorktreePath is the caller's code worktree root, from which the walk lists the hub's code worktrees.
	WorktreePath string
	// PrimeAnchor is the prime's anchor.
	// A per-worktree module's config file there makes the build stamp stale, so a walk folds it into the board's.
	// Empty skips that check.
	PrimeAnchor string
}

// StampPath returns the build stamp file, in the untracked scratch dir of the hub-wide config.
func (g Geometry) StampPath() string {
	return configengine.BuildStampPath(g.BoardDir)
}

// carriedMarker returns the untracked marker, beside the build stamp.
// It records that this machine carried the change named id.
func (g Geometry) carriedMarker(id string) string {
	return filepath.Join(configengine.ScratchDir(g.BoardDir), "carried-"+id)
}

// LockPath returns the hub lock file, beside the build stamp.
func (g Geometry) LockPath() string {
	return filepath.Join(configengine.ScratchDir(g.BoardDir), "reconcile.lock")
}

// Options tunes one Ensure call.
type Options struct {
	// LockWait bounds the wait for the hub lock; zero means DefaultLockWait.
	LockWait time.Duration
	// Pair is a code worktree root.
	// When set, Ensure reconciles that one pair unconditionally, ignoring the build stamp, and neither reads nor writes it.
	Pair string
}

// Ensure reconciles the hub's config once per binary build, under the hub lock, and commits what it wrote.
// A build stamp naming the running build returns nil with no lock and no git.
// That check reads the stamp and stats each per-worktree module's repo default and its file in the prime's anchor.
// An absent repo default or a present prime file makes the stamp stale.
// Options.Pair selects the unconditional single-pair call instead of the stamp-gated walk over the whole hub.
// A lock not acquired within the wait returns *LockTimeoutError; a reconcile or commit failure returns *WorktreeError.
func Ensure(geom Geometry, opts Options) error {
	return ensure(geom, opts, walkHooks{})
}

// reconcileWayForward is the way forward a failed reconcile's warning names.
const reconcileWayForward = "fix the cause the error names, then re-run this verb once the reconcile can finish, or run a start verb to retry it: `lym loom resume` in the task worktree, or `lym batten run` or `lym beam start` from the prime"

// EnsureOrWarn is Ensure for a caller that reads a hub's config and goes on when the reconcile fails.
// A failure logs one warning naming the error and the way forward, and returns nothing.
// It leaves the stamp stale, so the next verb that loads a reconciled config retries the walk.
func EnsureOrWarn(geom Geometry, opts Options) {
	if err := Ensure(geom, opts); err != nil {
		logger.Warn("hubreconcile: hub config reconcile failed, going on with the config as it is", "error", err, "way_forward", reconcileWayForward)
	}
}

// LockTimeoutError reports that another lym command held the hub lock for the whole wait.
type LockTimeoutError struct {
	// Path is the hub lock file.
	Path string
	// Wait is how long the caller waited for it.
	Wait time.Duration
	// Holder is a clause naming the process that held the lock when the wait ran out.
	Holder string
}

// Error names the lock and its holder and ends with the way forward.
func (e *LockTimeoutError) Error() string {
	return fmt.Sprintf("hubreconcile: another lym command holds the hub's reconcile lock %s (waited %s; %s); re-run this command once it finishes", e.Path, e.Wait, e.Holder)
}

// WorktreeError reports a reconcile or commit failure in one worktree.
type WorktreeError struct {
	// Worktree is the root of the worktree, or the board dir, that failed.
	Worktree string
	// File is the config file that failed; empty when the failure names no file.
	File string
	// Module is the config module of File; empty when File is empty or belongs to none, such as a template base.
	Module string
	// Board marks a failure at the board dir, whose files are edited at the default layer from the prime worktree.
	Board bool
	// Prime marks a failure in the prime, whose own config files no config command writes.
	Prime bool
	// Err is the underlying failure.
	Err error
}

// Error names the worktree, the file and the cause, and ends with the way forward.
// A failing board file names the default-layer command.
// A file that belongs to no config module, or a file of the prime, names only the file to fix or delete and the re-run.
func (e *WorktreeError) Error() string {
	switch {
	case e.File == "":
		return fmt.Sprintf("hubreconcile: reconcile config in %s: %v; re-run this command", e.Worktree, e.Err)
	case e.Module == "":
		return fmt.Sprintf("hubreconcile: reconcile config in %s: %s: %v; fix %s, then re-run this command", e.Worktree, e.File, e.Err, e.File)
	case e.Prime && !e.Board:
		return fmt.Sprintf("hubreconcile: reconcile config in %s: %s: %v; fix %s or delete it, then re-run this command", e.Worktree, e.File, e.Err, e.File)
	case e.Board:
		return fmt.Sprintf("hubreconcile: reconcile config in %s: %s: %v; fix %s (or run \"lym config %s --layer default\" from the hub's prime worktree), then re-run this command", e.Worktree, e.File, e.Err, e.File, e.Module)
	}
	return fmt.Sprintf("hubreconcile: reconcile config in %s: %s: %v; fix %s (or run \"lym config %s\" on it), then re-run this command", e.Worktree, e.File, e.Err, e.File, e.Module)
}

// Unwrap returns the underlying failure.
func (e *WorktreeError) Unwrap() error {
	return e.Err
}
