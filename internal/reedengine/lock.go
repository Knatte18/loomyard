// lock.go defines the Engine type, the domain kernel's public handle, and the reed operation lock.

package reedengine

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

// reedLockFileName names the reed operation lock file, in the .lym directory under the anchor path.
// It is distinct from reed.json's own lock file.
// reed.lock guards the whole engine-op cycle (read -> mutate -> persist -> render -> apply);
// reed.json.lock guards only the JSON file swap inside that cycle.
// Lock ordering is strictly outer (reed.lock) then inner (reed.json.lock).
const reedLockFileName = "reed.lock"

// Engine is the domain kernel's public handle:
// a resolved Config, the Geometry it was told, and the TmuxCmd bound to this hub's socket.
// The zero Engine is not valid: build one with New.
type Engine struct {
	cfg  Config
	geom Geometry
	tmux TmuxCmd
	// toldTmux is set when the engine was built over a told tmux, which also runs the session spawn.
	toldTmux bool
	// skipRevival is set under the op lock while a step runs after the earlier worktrees were revived.
	skipRevival bool
	// activityFailures guards the operator-activity read failure, which repeats on every watchdog tick.
	activityFailures logger.Episode
	// nameRepairFailures guards pane capture and rename failures of the name repair, one episode per strand and step.
	nameRepairFailures logger.EpisodeSet
	// calleeFailures guards tmux reads and writes in the watch and public-op callees, one per read;
	// goroutines share it.
	calleeFailures logger.EpisodeSet
	// stateLoadNotices remembers the last binding clear a state load logged;
	// a clear is never saved, so it repeats.
	stateLoadNotices stateLoadNotices
	// build is this binary's VCS identity, which the navigation bindings stamp.
	build buildvcs.Identity
	// scrub is the set of environment keys the tmux server spawn must not inherit.
	scrub EnvScrub
	// ensureServerGone is a test seam for the wait after kill-server;
	// nil selects the production wait.
	ensureServerGone func(server reapTarget) error
	// serverProcesses is a test seam for the scan for live servers of this engine's socket key.
	// nil selects the OS process table.
	serverProcesses func() ([]socketServer, error)
	// serverGrace is how long a server that answers nothing, or lists no session, gets to settle before it is judged.
	// A process whose open files cannot be read gets as long to exit.
	// New sets it to staleSocketGrace.
	serverGrace time.Duration
	// reapTimeout bounds how long a teardown waits for pane children and the server to exit before it force-kills them.
	// New sets it to reapExitTimeout.
	reapTimeout time.Duration
	// bootPollInterval is how long the boot loop sleeps between checks that the new session answers.
	// New sets it to bootPoll.
	bootPollInterval time.Duration
	// socketGonePoll is how long the capability probe sleeps between checks that its private server's socket is gone.
	// New sets it to processExitPoll.
	socketGonePoll time.Duration
	// paneAge reports the elapsed time of a pane's first process;
	// New sets it to PaneProcessAge.
	paneAge func(pid int) (time.Duration, bool)
	// capMemory moves a pane's shell into a memory-capped scope of the systemd user manager.
	capMemory func(pid int, unit string, limit int64) (cgroup string, err error)
	// newGUID mints the guid of each strand an add creates.
	newGUID func() (string, error)
	// executablePath resolves the running lym binary's path.
	executablePath func() (string, error)
	// reviveRewrite rewrites a stored command line of a strand before a resume replays it;
	// nil keeps the line.
	reviveRewrite func(strand Strand, line string) string
	// replayCheck refuses a resume that would replay stored lines; nil refuses none.
	replayCheck func() error
}

// SetReplayCheck installs the check a resume passes before it replays any stored command line.
// Its error ends the resume with no strand launched.
func (e *Engine) SetReplayCheck(check func() error) {
	e.replayCheck = check
}

// SetRevival installs the rewrite of each stored command line a resume replays.
// The rewrite is given the strand and its line, and brings the line up to date.
// It drops what the current configuration no longer allows, and names the session the strand has now.
// A nil rewrite replays the line as stored.
// It runs on the line chosen for replay, the resume command or its fallback command, and never on a fresh launch.
// The strand's record keeps the stored line.
func (e *Engine) SetRevival(rewrite func(strand Strand, line string) string) {
	e.reviveRewrite = rewrite
}

// revivalCmd returns the line a resume of strand replays:
// its resume command, else its command, rewritten.
func (e *Engine) revivalCmd(strand Strand) string {
	line := strand.ResumeCmd
	if line == "" {
		line = strand.Cmd
	}
	if e.reviveRewrite == nil {
		return line
	}
	return e.reviveRewrite(strand, line)
}

// Outside holds what an Engine reaches outside the repository, and the source of the guids it mints.
// A zero field selects the real thing.
// Those are the Config's tmux binary, the kernel's process table, the systemd user manager and a random guid.
type Outside struct {
	// Tmux runs one tmux subcommand on the engine's server in place of the tmux binary.
	// It also runs the session spawn that starts the server.
	// args is the subcommand argv without the server flags, and stdin is nil unless the call writes standard input.
	// capture is true for a call whose standard output is read.
	// A failure carries tmux's standard error in its text, as the real binary's does.
	Tmux func(capture bool, stdin []byte, args ...string) (string, error)
	// TmuxVersion is the `tmux -V` line the version floor reads while Tmux is set;
	// empty admits any version.
	TmuxVersion string
	// PaneAge reports the elapsed time of process pid, and false when it cannot be read.
	PaneAge func(pid int) (time.Duration, bool)
	// CapMemory moves process pid into the scope unit capped at limit bytes, and returns the scope's cgroup.
	CapMemory func(pid int, unit string, limit int64) (cgroup string, err error)
	// NewGUID mints a strand guid.
	NewGUID func() (string, error)
}

// New builds an Engine for the given Config, Geometry and EnvScrub over the real tmux, process table and user manager.
// The caller populates every Geometry field, since New validates none of them.
func New(cfg Config, geom Geometry, scrub EnvScrub) *Engine {
	return NewOver(cfg, geom, scrub, Outside{})
}

// NewOver builds an Engine for the given Config, Geometry and EnvScrub,
// reaching what outside sets in place of the real thing.
// The caller populates every Geometry field, since NewOver validates none of them.
func NewOver(cfg Config, geom Geometry, scrub EnvScrub, outside Outside) *Engine {
	if len(scrub.Names) == 0 && len(scrub.Prefixes) == 0 {
		panic("reedengine: New and NewOver need a non-empty EnvScrub")
	}
	e := &Engine{
		cfg:   cfg,
		geom:  geom,
		scrub: scrub,
		tmux:  NewTmuxCmd(cfg.Tmux, geom.SocketKey),

		serverGrace:      staleSocketGrace,
		reapTimeout:      reapExitTimeout,
		bootPollInterval: bootPoll,
		socketGonePoll:   processExitPoll,
		build:            buildvcs.Running(),
		paneAge:          PaneProcessAge,
		capMemory:        capFreshPaneProcess,
		newGUID:          newGUID,
		executablePath:   selfexec.LymBinary,
	}
	if outside.Tmux != nil {
		e.toldTmux = true
		e.tmux.execHook = outside.Tmux
		e.tmux.floorLine = outside.TmuxVersion
	}
	if outside.PaneAge != nil {
		e.paneAge = outside.PaneAge
	}
	if outside.CapMemory != nil {
		e.capMemory = outside.CapMemory
	}
	if outside.NewGUID != nil {
		e.newGUID = outside.NewGUID
	}
	return e
}

// Socket returns this engine's tmux -L socket name.
func (e *Engine) Socket() string {
	return e.geom.SocketKey
}

// SessionName returns this engine's tmux session name.
func (e *Engine) SessionName() string {
	return e.geom.SessionName
}

// TmuxPath returns the resolved tmux binary path this engine uses.
func (e *Engine) TmuxPath() string {
	return e.cfg.Tmux
}

// ShellPath returns the configured shell for Windows.
// It validates and defaults nothing: an unset shell is returned as the empty string.
func (e *Engine) ShellPath() string {
	return e.cfg.Shell
}

// withOpLock acquires the operation lock, runs fn while holding it, and releases the lock before returning.
// It is non-reentrant.
// Under the lock and before fn, it re-pins the status bar and the navigation bindings an older build pinned.
// A deployed binary thus reaches a running server at its first op.
func (e *Engine) withOpLock(fn func() error) error {
	_, err := e.withOpLockTakenBy(waitForOpLock, func() error {
		e.repinStaleBindingsLocked()
		return fn()
	})
	return err
}

// withTryOpLock runs fn under the operation lock when nobody else holds it, and releases the lock before returning.
// A lock held by someone else is a deferral, not a failure: it is reported as (false, nil) and fn is never called.
// It re-pins no stale bindings.
func (e *Engine) withTryOpLock(fn func() error) (acquired bool, err error) {
	return e.withOpLockTakenBy(lock.TryAcquireWriteLock, fn)
}

// withSessionState runs fn under the operation lock on this worktree's loaded state.
// It refuses when the worktree's session does not exist.
// It does not save the state; fn does.
func (e *Engine) withSessionState(fn func(st *ReedState) error) error {
	return e.withOpLock(func() error {
		if err := e.requireSessionLocked(); err != nil {
			return err
		}
		st, err := e.loadOrInitStateLocked()
		if err != nil {
			return err
		}
		return fn(st)
	})
}

// waitForOpLock acquires the lock file at lockPath, waiting for as long as someone else holds it.
func waitForOpLock(lockPath string) (*lock.FileLock, bool, error) {
	held, err := lock.AcquireWriteLock(lockPath)
	return held, err == nil, err
}

// withOpLockTakenBy runs fn while holding the operation lock, and releases the lock before returning.
// take acquires the lock file at the given path, and reports false when someone else holds it.
// fn is then never called, and the result is (false, nil).
// It is the only acquisition point for reed.lock in the package.
//
// It is the single chokepoint every public engine op passes, so the told-geometry pre-flight runs here.
// The engine validates no Geometry field when it is built, so this is the first point to refuse an unusable identity.
// The pre-flight runs before the lock, and so before any tmux round trip, directory creation or state read.
// A bad identity therefore creates no substrate that no reed verb can address.
// Nor does it create state outside the worktree.
// The order is:
// told tmux identity, then told anchor shape, then told worktree-root shape and liveness, then MkdirAll, then the lock.
// The worktree-root liveness check runs last, because it is the only validator that touches the filesystem.
// The two cheap contract refusals therefore fire first on a geometry that is wrong in several ways at once.
func (e *Engine) withOpLockTakenBy(take func(lockPath string) (*lock.FileLock, bool, error), fn func() error) (acquired bool, err error) {
	if err := validateToldTmuxIdentity(e.geom); err != nil {
		return false, err
	}
	if err := validateToldAnchorPath(e.geom); err != nil {
		return false, err
	}
	if err := validateToldWorktreeRootLive(e.geom); err != nil {
		return false, err
	}

	dotLym := e.stateDir()
	// gofrs/flock opens the lock file with O_CREATE but never creates missing parent directories,
	// so a brand-new worktree's first reed operation, before .lym exists, must create the directory here first.
	if err := os.MkdirAll(dotLym, 0o755); err != nil {
		return false, fmt.Errorf("create %s: %w", dotLym, err)
	}

	lockPath := filepath.Join(dotLym, reedLockFileName)
	l, locked, err := take(lockPath)
	if err != nil {
		return false, fmt.Errorf("acquire reed op lock: %w", err)
	}
	if !locked {
		return false, nil
	}
	defer l.Release()

	// heldLockFile is the identity of the lock file, snapshotted while it is provably at lockPath.
	// The post-op check uses it to tell whether the lock file is still the file that was held.
	// A stat failure leaves no baseline, so the check is skipped.
	heldLockFile, heldErr := os.Stat(lockPath)
	if heldErr != nil {
		logger.Debug("reed: could not identify the op lock file, skipping the post-op exclusion check",
			"socket", e.Socket(), "lock", lockPath, "err", heldErr)
	}

	opErr := fn()
	if heldErr != nil {
		return true, opErr
	}
	if lockErr := opLockCompromisedError(lockPath, heldLockFile); lockErr != nil {
		if opErr != nil {
			return true, fmt.Errorf("%w — and the operation itself failed: %w", lockErr, opErr)
		}
		return true, lockErr
	}
	return true, opErr
}

// opLockCompromisedError reports an error when the file this op's lock was held on is no longer the file at lockPath.
// That means the exclusion the lock provides did not hold for the operation.
//
// A flock is held on an inode, not on a name.
// Deleting .lym while an op holds reed.lock unlinks that inode without disturbing the lock.
// An ordinary `rm -rf` does this, and so does `git clean -xdf`, a sanctioned operator action.
// The next op's os.MkdirAll and O_CREATE then mint a fresh inode, and its lock is granted at once.
// Two reed ops then drive the same tmux session and the same reed.json concurrently, and the last writer wins.
//
// The check detects this and does not prevent it:
// an unlinked inode is unreachable by name, so no name-based lock can make the second op wait for the first.
// Such an operation says so, instead of returning ok:true over possibly interleaved state.
// The same reasoning applies to reed.json.lock, which this check leaves alone:
// reed.lock is the outer lock, and the op that notices a compromise there already reports it.
func opLockCompromisedError(lockPath string, heldLockFile os.FileInfo) error {
	current, err := os.Stat(lockPath)
	if err == nil && os.SameFile(heldLockFile, current) {
		return nil
	}
	return fmt.Errorf(
		"reed's operation lock %s was removed or replaced while this operation was running, so it did not exclude other reed processes — "+
			"something deleted the .lym directory (an rm, or a `git clean -xdf` in the worktree) mid-operation. "+
			"Reed state and the tmux session may now disagree; run \"lym reed status\" to inspect, or \"lym reed down\" and \"lym reed resume\" to rebuild",
		lockPath)
}
