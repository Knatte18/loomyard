// lock.go defines the Engine type, the domain kernel's public handle, and the reed operation lock.
// Every public engine op acquires that lock exactly once at its outer boundary.
// The other files in this package declare their methods on *Engine.

package reedengine

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

// reedLockFileName names the reed operation lock file, in the directory stateDir returns under Geometry.AnchorPath.
// It is distinct from reed.json's own lock file.
// reed.lock guards the whole engine-op cycle (read -> mutate -> persist -> render -> apply);
// reed.json.lock guards only the JSON file swap inside that cycle.
// Lock ordering is strictly outer (reed.lock) then inner (reed.json.lock):
// an engine op reaches reed.json.lock only through LoadState and SaveState, while it holds reed.lock.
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
	// warnOut receives the operator-facing warning for a tmux config that failed to source.
	warnOut io.Writer
	// activityFailures guards the operator-activity read failure, which repeats on every watchdog tick.
	activityFailures logger.Episode
	// nameRepairFailures guards pane capture and rename failures of the name repair, one episode per strand and step.
	nameRepairFailures logger.EpisodeSet
	// calleeFailures guards tmux reads and writes in the watch and public-op callees, one per read; goroutines share it.
	calleeFailures logger.EpisodeSet
	// stateLoadNotices remembers the last binding clear a state load logged; a clear is never saved, so it repeats.
	stateLoadNotices stateLoadNotices
	// build is this binary's VCS identity, which the navigation bindings stamp.
	build buildvcs.Identity
	// scrub is the set of environment keys the tmux server spawn must not inherit.
	scrub EnvScrub
	// ensureServerGone is a test seam for the wait after kill-server; nil selects the production wait.
	ensureServerGone func(serverPID int) error
	// serverProcesses is a test seam for the socket scan that decides a failed session listing before a server teardown.
	// nil selects the OS process table.
	serverProcesses func() ([]int, error)
	// reapTimeout bounds how long a teardown waits for pane children and the server to exit before it force-kills them.
	// New sets it to reapExitTimeout, and a test of the force-kill sets a short one.
	reapTimeout time.Duration
	// bootPollInterval is how long the boot loop sleeps between checks that the new session answers.
	// New sets it to bootPoll, and a test of a real server sets a short one.
	bootPollInterval time.Duration
	// socketGonePoll is how long the capability probe sleeps between checks that its private server's socket is gone.
	// New sets it to processExitPoll, and a test of a real server sets a short one.
	socketGonePoll time.Duration
	// paneAge reports the elapsed time of a pane's first process; New sets it to PaneProcessAge and a test sets a stub.
	paneAge func(pid int) (time.Duration, bool)
	// capMemory moves a pane's shell into a memory-capped scope of the systemd user manager.
	capMemory func(pid int, unit string, limit int64) (cgroup string, err error)
	// newGUID mints the guid of each strand an add creates.
	newGUID func() (string, error)
	// executablePath resolves the running lym binary's path.
	// Under go test it refuses the test binary, so a test that wants a pinned line stubs it.
	executablePath func() (string, error)
	// reviveRewrite rewrites a stored command line of a strand before a resume or a relaunch replays it; nil keeps the line.
	// It also answers whether the strand's pane must run in a scope of its own.
	reviveRewrite func(strandGUID, line string) (string, bool, error)
	// recordPanes is set by TakePanesFromRecords.
	// Every kill and replaced pane of the engine then comes from identity records.
	// The zero value leaves reed.json's bindings in charge.
	recordPanes bool
}

// SetRevival installs the rewrite of each stored command line a resume or an absent-pane relaunch replays.
// rewrite is told the guid of the strand the line revives, so it can read what that strand's own records name.
// An error from rewrite launches nothing.
// The state file that stores the line lies within reach of the sessions it starts.
// A caller therefore uses rewrite to rebuild around the line what the stored line cannot be trusted to hold.
// The rewrite also drops from the line what the current configuration no longer allows.
// Its second answer is whether the revived strand's pane must run in a scope of its own, under the current configuration.
// The strand takes that answer as its ScopeRequired mark before the launch, replacing the stored one.
// A nil rewrite replays the line as stored and keeps the stored mark.
// It runs on the line chosen for replay, the resume command or its fallback command, and never on a fresh launch.
func (e *Engine) SetRevival(rewrite func(strandGUID, line string) (string, bool, error)) {
	e.reviveRewrite = rewrite
}

// revivalCmd returns the line a resume or relaunch of strand replays:
// its resume command, else its command, rewritten.
// It also returns whether the strand's pane must run in a scope of its own.
// With no rewrite installed the mark is the strand's stored one.
func (e *Engine) revivalCmd(strand Strand) (string, bool, error) {
	line := strand.ResumeCmd
	if line == "" {
		line = strand.Cmd
	}
	if e.reviveRewrite == nil {
		return line, strand.ScopeRequired, nil
	}
	rewritten, scopeRequired, err := e.reviveRewrite(strand.GUID, line)
	if err != nil {
		return "", false, fmt.Errorf("rebuild the replayed line of strand %s: %w", strand.GUID, err)
	}
	return rewritten, scopeRequired, nil
}

// launchRevivedLocked launches a pane for strand in st running the line revivalCmd answers for it.
// The strand takes the scope mark revivalCmd answers before the launch, so the launch's refusal follows it.
// A line that cannot be rebuilt launches nothing and leaves the strand's mark as stored.
func (e *Engine) launchRevivedLocked(st *ReedState, strand *Strand) error {
	line, scopeRequired, err := e.revivalCmd(*strand)
	if err != nil {
		return err
	}
	strand.ScopeRequired = scopeRequired
	return e.launchStrandLocked(st, strand, line)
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
	// TmuxVersion is the `tmux -V` line the version floor reads while Tmux is set; empty admits any version.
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
// New panics when scrub holds no name and no prefix.
// An engine registry always declares keys, so an empty set is a wiring defect.
func New(cfg Config, geom Geometry, scrub EnvScrub) *Engine {
	return NewOver(cfg, geom, scrub, Outside{})
}

// NewOver builds an Engine as New does, reaching what outside sets in place of the real thing.
// NewOver panics when scrub holds no name and no prefix.
func NewOver(cfg Config, geom Geometry, scrub EnvScrub, outside Outside) *Engine {
	if len(scrub.Names) == 0 && len(scrub.Prefixes) == 0 {
		panic("reedengine: New and NewOver need a non-empty EnvScrub")
	}
	e := &Engine{
		cfg:   cfg,
		geom:  geom,
		scrub: scrub,
		tmux:  NewTmuxCmd(cfg.Tmux, geom.SocketKey),

		warnOut:          os.Stderr,
		reapTimeout:      reapExitTimeout,
		bootPollInterval: bootPoll,
		socketGonePoll:   processExitPoll,
		build:            buildvcs.Running(),
		paneAge:          PaneProcessAge,
		capMemory:        proc.CapProcessMemory,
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

// ShellPath returns the configured shell this engine's descendant-closure walk spawns on Windows.
// It validates and defaults nothing: an empty cfg.Shell is returned as the empty string.
// The shell is never validated on this path.
func (e *Engine) ShellPath() string {
	return e.cfg.Shell
}

// withOpLock acquires the operation lock, runs fn while holding it, and releases the lock before returning.
// It is the only acquisition point for reed.lock in the package, and it is non-reentrant.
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
// Under the lock and before fn, it re-pins the status bar and the navigation bindings an older build pinned.
// A deployed binary thus reaches a running server at its first op.
func (e *Engine) withOpLock(fn func() error) error {
	if err := validateToldTmuxIdentity(e.geom); err != nil {
		return err
	}
	if err := validateToldAnchorPath(e.geom); err != nil {
		return err
	}
	if err := validateToldWorktreeRootLive(e.geom); err != nil {
		return err
	}

	dotLym := e.stateDir()
	// gofrs/flock opens the lock file with O_CREATE but never creates missing parent directories,
	// so a brand-new worktree's first reed operation, before .lym exists, must create the directory here first.
	if err := os.MkdirAll(dotLym, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", dotLym, err)
	}

	lockPath := filepath.Join(dotLym, reedLockFileName)
	l, err := lock.AcquireWriteLock(lockPath)
	if err != nil {
		return fmt.Errorf("acquire reed op lock: %w", err)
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

	e.repinStaleBindingsLocked()
	opErr := fn()
	if heldErr != nil {
		return opErr
	}
	if lockErr := opLockCompromisedError(lockPath, heldLockFile); lockErr != nil {
		if opErr != nil {
			return fmt.Errorf("%w — and the operation itself failed: %w", lockErr, opErr)
		}
		return lockErr
	}
	return opErr
}

// withTryOpLock acquires the operation lock without blocking, runs fn while holding it if acquired,
// and releases it before returning.
//
// A lock held by someone else is a deferral, not a failure: it is reported as (false, nil) and fn is never called.
// The watcher needs non-blocking acquisition:
// lock.AcquireWriteLock blocks with no timeout, and a per-event retry cannot describe a long wait.
// Deferring is also correct: whatever holds the lock is another reed op, and every reed op re-applies the layout.
// The watcher's own re-apply would be redundant even if it could wait for its turn.
//
// It runs the three told-geometry pre-flight validations and the post-op lock-compromise check.
// Skipping them would let an unusable identity, a vanished worktree root, or a compromised lock pass unchecked.
// The resize watch loop is the caller most likely to run unattended.
func (e *Engine) withTryOpLock(fn func() error) (acquired bool, err error) {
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
	if err := os.MkdirAll(dotLym, 0o755); err != nil {
		return false, fmt.Errorf("create %s: %w", dotLym, err)
	}

	lockPath := filepath.Join(dotLym, reedLockFileName)
	l, locked, err := lock.TryAcquireWriteLock(lockPath)
	if err != nil {
		return false, fmt.Errorf("try acquire reed op lock: %w", err)
	}
	if !locked {
		return false, nil
	}
	defer l.Release()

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
// The check detects this and does not prevent it.
// Once the inode is unlinked it is unreachable by name.
// No name-based lock can therefore make the second op wait for the first.
// What is achievable is that such an operation says so, instead of returning ok:true over possibly interleaved state.
// The same reasoning applies to reed.json.lock in internal/state, which this check leaves alone:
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
