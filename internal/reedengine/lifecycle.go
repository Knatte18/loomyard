// lifecycle.go implements the lifecycle engine ops Up, Down and Status.

package reedengine

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
)

// stateDir returns the path of this worktree's ephemeral tree, which holds reed.json and reed.lock.
// The tree is a directory sibling of the durable, synced _lym tree.
func (e *Engine) stateDir() string {
	return filepath.Join(e.geom.AnchorPath, lymdirs.DotLymDirName)
}

// UpResult reports the outcome of Up.
type UpResult struct {
	Session string
	Socket  string
	Strands int
}

// DownResult reports the outcome of Down: the session name that was torn down, plus the name of a
// live session Down knowingly walked away from.
type DownResult struct {
	Session string
	// AbandonedSession names a tmux session this worktree's state file was recorded against.
	// That session is still running on the shared per-hub socket under a different name.
	// Down did not kill it, and it deleted the state file that named it, so it can no longer track it.
	// Empty in an ordinary teardown.
	AbandonedSession string
	// EndedServer is true when Down ran the server teardown:
	// no session was left, no server answered the session listing,
	// or the listing failed while no process held the server's socket.
	EndedServer bool
}

// StrandStatus is one strand's status in StatusResult.
type StrandStatus struct {
	GUID   string
	Name   string
	PaneID string
	// PanePID is the pane's process id from the session listing.
	// It is 0 when the strand's pane is in no listing or is dead.
	PanePID int
	Live    bool
	// Present reports that the strand's binding names a present pane, alive or dead.
	// A dead strand with Present set still has a pane to remove.
	Present bool
	// OwnWindow reports that the strand lives in a window of its own, own-window or overview.
	// Such a window goes with its strand when the strand is stopped.
	OwnWindow bool
	// Elsewhere is the session:window placement of the strand's bound pane.
	// It is set only when that pane sits in another session of the reed server, and empty otherwise.
	Elsewhere string
	// Down names why the strand is not live, and is empty for a live strand.
	Down DownCause
	// Retiring reports that a caller asked for this strand's removal.
	// It grants nothing by itself: a caller that finds it set only completes the request.
	Retiring bool
	// Held reports that a caller ended the strand's process on purpose and means to relaunch it.
	// Resume leaves a held strand down.
	Held bool
	// Color is the palette color the strand's segment resolves to, empty when it has none.
	Color segmentcolor.Color
	// LymBin is the absolute lym path the strand's pane prelude exported as LYM_BIN at its latest launch.
	// It is empty when no prelude was composed.
	LymBin string
	// Provider is the strand's opaque tag, set at spawn.
	// It selects the session namer, and reed never reads what it means.
	Provider string
}

// StatusResult reports this session's tracked strands and their live/dead state.
type StatusResult struct {
	Session string
	Socket  string
	Strands []StrandStatus
}

// Boot-loop tuning for bringing up the tmux server and session.
// maxBootAttempts caps the attempt count against fast-failure spirals.
// A fork can fail near-instantly under resource pressure, which otherwise spawns boots in a tight loop.
// staleSocketGrace is the grace window before a socket with no session counts as stale.
// A sibling worktree may be booting a fresh session in that window.
const (
	bootAttemptTimeout = 20 * time.Second
	bootPoll           = 100 * time.Millisecond
	bootOverallTimeout = 90 * time.Second
	maxBootAttempts    = 8
	staleSocketGrace   = 5 * time.Second
)

// ErrNoSession is the sentinel a no-session refusal wraps.
// Check it with `errors.Is` to use Status as a liveness probe:
// an absent session means not live, not a read failure.
var ErrNoSession = errors.New("reed: no session")

// noSessionError carries its message as its visible text and unwraps to ErrNoSession.
type noSessionError struct{ msg string }

// Error implements error.
func (e noSessionError) Error() string { return e.msg }

// Unwrap returns ErrNoSession.
func (e noSessionError) Unwrap() error { return ErrNoSession }

// serverLogPruneKeep is how many pre-existing server logs a prune keeps.
// The fresh boot's log is added on top of them.
const serverLogPruneKeep = 2

// The tmux log files written at -v and -vv share these name prefixes and suffix.
// At -vv the server also writes tmux-out-<pid>.log, and all three kinds are pruned.
const (
	serverLogNamePrefix = "tmux-server-"
	clientLogNamePrefix = "tmux-client-"
	outLogNamePrefix    = "tmux-out-"
	serverLogNameSuffix = ".log"
)

// pruneServerLogsLocked removes the files in logsDir named prefix+*+suffix, keeping the newest keep by mtime.
// A file already gone when it is removed is not an error, since another worktree may have pruned it first.
func pruneServerLogsLocked(logsDir, prefix string, keep int) error {
	entries, err := os.ReadDir(logsDir)
	if err != nil {
		return fmt.Errorf("read %s: %w", logsDir, err)
	}

	var names []string
	var mtimes []time.Time
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, serverLogNameSuffix) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			// The file vanished between ReadDir and Info, for example to a concurrent prune by another worktree's boot.
			// It is already gone, which is what pruning wants.
			continue
		}
		names = append(names, name)
		mtimes = append(mtimes, info.ModTime())
	}

	for _, name := range planLogPrune(names, mtimes, keep) {
		if err := os.Remove(filepath.Join(logsDir, name)); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove stale server log %s: %w", name, err)
		}
	}
	return nil
}

// sessionSubstrateLocked reports whether the session is up and usable.
// up reports that the session exists; usable also requires at least one pane.
// A session with zero panes is broken substrate that a strand can never be split into.
// Up is true while usable is false, which tells it apart from a session that never came up.
func (e *Engine) sessionSubstrateLocked() (up bool, usable bool, err error) {
	session := e.SessionName()
	up, err = e.tmux.hasSession(session)
	if err != nil {
		return false, false, fmt.Errorf("check session: %w", err)
	}
	if !up {
		return false, false, nil
	}
	live, err := e.listStoredStrandPanes()
	if err != nil {
		return true, false, fmt.Errorf("list panes: %w", err)
	}
	return true, len(live) > 0, nil
}

// validateBootConfig refuses a boot-time config value that is wrong on its own, before any tmux round trip.
// It validates reed.debug_log, reed.mouse, reed.watchdog and the segment colors.
// It also validates reed.window_share_max and reed.window_split.
// It returns the tmux global flags reed.debug_log selects and the mouse option value.
func (e *Engine) validateBootConfig() (debugArgs []string, mouse string, err error) {
	// A misconfigured reed.debug_log is a pure config error, unrelated to server/session state,
	// so it must surface before anything else touches tmux, such as the capability probe or a spawn attempt.
	debugArgs, err = debugLogArgs(e.cfg.DebugLog)
	if err != nil {
		return nil, "", err
	}

	// A misconfigured reed.mouse is a pure config error too.
	// It must surface before the capability probe or any spawn attempt, not partway through a boot.
	mouse, err = mouseOption(e.cfg.Mouse)
	if err != nil {
		return nil, "", err
	}

	// Only the error matters: a typo in reed.watchdog must fail `lym reed up` loudly and by name.
	// Elsewhere a bad value of the key fails safe toward "no watchdog".
	if _, err = watchdogOption(e.cfg.Watchdog); err != nil {
		return nil, "", err
	}

	// A segment color outside the palette is a pure config error too.
	// This is the only refusal;
	// elsewhere such a color degrades to no color.
	if err = validateSegmentColors(e.cfg.SegmentColors); err != nil {
		return nil, "", err
	}
	if err = validateWindowConfig(e.cfg); err != nil {
		return nil, "", err
	}
	return debugArgs, mouse, nil
}

// preflightBootHost checks, without a tmux round trip, the socket path against the OS limit,
// the `reed.shell` shell and a non-empty `reed.tmux_conf` file.
// It returns the resolved shell path and the validated tmux config path, which is empty when none is configured.
// On Windows it checks nothing, `reed.tmux_conf` included, and returns empty strings.
func (e *Engine) preflightBootHost() (shellPath, tmuxConf string, err error) {
	if runtime.GOOS == "windows" {
		return "", "", nil
	}
	if err := checkSocketPathLength(resolvedSocketDir(), e.Socket(), unixSocketPathLimit(runtime.GOOS)); err != nil {
		return "", "", err
	}
	shellPath, err = ResolveShellPath(e.cfg.Shell)
	if err != nil {
		return "", "", err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	tmuxConf, err = tmuxConfPath(e.cfg.TmuxConf, home)
	if err != nil {
		return "", "", err
	}
	return shellPath, tmuxConf, nil
}

// ensureServerAndSessionLocked ensures this hub's tmux server and this worktree's session exist.
// It reports booted=true on a fresh spawn.
// It validates capability, reed.debug_log, reed.mouse, reed.watchdog, segment colors and reed.tmux_conf.
// It does so before any tmux round trip.
func (e *Engine) ensureServerAndSessionLocked() (booted bool, strippedKeys []string, err error) {
	debugArgs, mouse, err := e.validateBootConfig()
	if err != nil {
		return false, nil, err
	}

	shellPath, tmuxConf, err := e.preflightBootHost()
	if err != nil {
		return false, nil, err
	}

	// A configured multiplexer binary below the pinned version floor or missing a required subcommand
	// otherwise surfaces as a cryptic tmux error deep inside the boot loop.
	if err := e.probeCapabilityLocked(); err != nil {
		return false, nil, err
	}

	serverLock, err := e.acquireServerLock()
	if err != nil {
		return false, nil, err
	}
	defer serverLock.Release()

	// A recorded-session collision must be refused before anything is created:
	// a refusal must not leave a bare session on the shared per-hub server as its residue.
	// This check needs a tmux round trip, so it cannot join the pre-tmux checks above.
	if err := e.refuseRecordedForeignSessionBeforeBootLocked(); err != nil {
		return false, nil, err
	}

	session := e.SessionName()
	up, usable, err := e.sessionSubstrateLocked()
	if err != nil {
		return false, nil, err
	}
	if up {
		if usable {
			return false, nil, nil
		}
		// A session that exists but holds zero panes is broken substrate.
		// It cannot host a strand: there is no pane to split, and tmux offers no way to add a pane to an empty window.
		// Left in place, it would fail every strand add forever while up kept reporting success.
		// The state is reachable when an applied layout destroyed every pane.
		// Tmux reaps any pane absent from a select-layout string.
		// Its replacement counts as booted, so that every stale binding is cleared, as on a server rebirth.
		_ = e.tmux.run("kill-session", "-t", exactSessionTarget(session))
	}

	// This worktree's recorded session is gone with the server:
	// the earlier worktrees revive theirs first, so the session ids follow spawn order again.
	// Nothing is created yet.
	if !up && e.reviveDueLocked() {
		return false, nil, errReviveFirst
	}

	// A stale socket-holder wedges a fresh boot.
	// On Windows, psmux's internal "__warm__" helper can outlive a kill-server and sit on the -L socket
	// without ever hosting a session, so a new-session spawned against it never materializes.
	// A socket whose holder reports zero sessions across the grace window is stale.
	// Such a holder is a stale helper, a dying server, or an unreachable zombie.
	// It is never a healthy shared server: sibling worktrees' sessions would list.
	// Force-reaping it before spawning is therefore safe.
	if e.sessionlessSocketHolderPersists() {
		if err := e.reapSocketProcesses(); err != nil {
			logger.Warn("reed: failed to reap stale tmux socket-holder", "socket", e.Socket(), "err", err)
			return false, nil, fmt.Errorf("stale tmux socket-holder: %w", err)
		}
	}

	// The server's tmux-server-<pid>.log belongs in the hub's deterministic forensic location.
	// tmux writes that log to the server process's own cwd with no redirect flag, so cmd.Dir below is the only lever.
	// This holds on every boot, regardless of reed.debug_log.
	// The directory must exist and be pruned before the boot loop, so a fresh server's log always lands in it.
	logsDir := e.geom.LogsDir
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		logger.Warn("reed: failed to create hub logs dir", "logsDir", logsDir, "err", err)
		return false, nil, fmt.Errorf("create %s: %w", logsDir, err)
	}
	// Pruning comes before this boot's own log is written,
	// so at most the kept logs and this boot's fresh one ever exist.
	// This keeps forensic history without unbounded growth across repeated boots.
	// Both filename shapes a debug-armed boot can leave (server and client, see clientLogNamePrefix)
	// have their own bound, so neither accumulates without limit.
	if err := pruneServerLogsLocked(logsDir, serverLogNamePrefix, serverLogPruneKeep); err != nil {
		logger.Warn("reed: failed to prune server logs", "logsDir", logsDir, "err", err)
		return false, nil, fmt.Errorf("prune server logs: %w", err)
	}
	if err := pruneServerLogsLocked(logsDir, clientLogNamePrefix, serverLogPruneKeep); err != nil {
		logger.Warn("reed: failed to prune client logs", "logsDir", logsDir, "err", err)
		return false, nil, fmt.Errorf("prune client logs: %w", err)
	}
	// The -vv-only tmux-out-<pid>.log protocol log is the third shape a debug-armed boot can leave.
	// The same budget keeps it from accumulating without limit across repeated boots with reed.debug_log: 2.
	if err := pruneServerLogsLocked(logsDir, outLogNamePrefix, serverLogPruneKeep); err != nil {
		logger.Warn("reed: failed to prune out logs", "logsDir", logsDir, "err", err)
		return false, nil, fmt.Errorf("prune out logs: %w", err)
	}

	// Env hygiene: a spawned server must never inherit this process's own agent session identity.
	// EnvScrub is the single chokepoint for that decision.
	clean, stripped := e.scrub.Apply(os.Environ())
	// The tmux server is a long-lived singleton that later invocations reattach to,
	// so it must not inherit the trace ID, which belongs to a single invocation.
	// A one-shot child belongs to one invocation too, and keeps inheriting it.
	// Do not fold the filtering of LYM_TRACE_ID into the scrub:
	// the scrub's stripped-keys return value is persisted verbatim into ReedState.StrippedEnv;
	// it is an engine-injected-variable diagnostic.
	// LYM_TRACE_ID is neither engine-injected nor meant to be recorded there.
	clean = StripSpawnIdentity(clean)
	spawnSession := func() error {
		if e.toldTmux {
			// A told tmux addresses its server itself, so it is handed the spawn's subcommands without the server flags.
			argv := e.serverSpawnArgv(runtime.GOOS, debugArgs)
			if err := e.tmux.run(argv[slices.Index(argv, "new-session"):]...); err != nil {
				return fmt.Errorf("start tmux: %w", err)
			}
			return nil
		}
		if err := CheckTmuxFloor(e.cfg.Tmux); err != nil {
			return fmt.Errorf("start tmux: %w", err)
		}
		cmd := exec.Command(e.cfg.Tmux, e.serverSpawnArgv(runtime.GOOS, debugArgs)...)
		cmd.Dir = logsDir
		cmd.Env = clean
		proc.Detach(cmd)
		if err := cmd.Start(); err != nil {
			logger.Warn("reed: failed to start tmux server", "socket", e.Socket(), "session", session, "err", err)
			return fmt.Errorf("start tmux: %w", err)
		}
		proc.Reap(cmd)
		logger.Info("reed: spawned tmux server", "socket", e.Socket(), "session", session, "pid", cmd.Process.Pid)
		return nil
	}

	// Boot retries against an overall deadline, because "the session is not answering yet" hides two slow paths.
	// (a) A slow boot on a loaded machine can outlast a whole attempt window,
	// so one window passing does not mean the boot failed.
	// (b) A zombie boot: tmux has a race under concurrent server startups.
	// The spawned server process runs but never becomes reachable on its socket;
	// list-sessions stays empty and has-session exits 1, forever, so no amount of waiting fixes it.
	// kill-server cannot reach such a zombie, so it must be force-reaped by pid before a retry.
	// A server whose socket lists sessions is healthy and shared, so it must never be reaped.
	identityBefore := ""
	if runtime.GOOS != "windows" {
		identityBefore = e.serverIdentityLocked()
	}
	bootStart := time.Now()
	bootDeadline := bootStart.Add(bootOverallTimeout)
	attempt := 0
	for {
		attempt++
		logger.Info("reed: boot attempt", "socket", e.Socket(), "session", session, "attempt", attempt)
		if err := spawnSession(); err != nil {
			return false, nil, err
		}

		attemptDeadline := time.Now().Add(bootAttemptTimeout)
		sessionUp := false
		for time.Now().Before(attemptDeadline) {
			up, err := e.tmux.hasSession(session)
			if err != nil {
				// The check returns its error at once, so this Warn fires at most once per boot.
				logger.Warn("reed: boot poll has-session check failed", "socket", e.Socket(), "session", session, "attempt", attempt, "err", err)
				return false, nil, fmt.Errorf("check session: %w", err)
			}
			if up {
				sessionUp = true
				break
			}
			time.Sleep(e.bootPollInterval)
		}
		if sessionUp {
			break
		}

		if out, err := e.tmux.output(listSessionsArgv(runtime.GOOS, "#{session_name}")...); err == nil && strings.TrimSpace(out) != "" {
			logger.Warn("reed: tmux server up but session did not materialize", "socket", e.Socket(), "session", session, "attempt", attempt)
			return false, nil, fmt.Errorf("tmux server is up but session %q did not materialize within %s", session, bootAttemptTimeout)
		}
		logger.Warn("reed: zombie boot, reaping socket before retry", "socket", e.Socket(), "session", session, "attempt", attempt)
		if err := e.reapSocketProcesses(); err != nil {
			return false, nil, fmt.Errorf("reap zombie tmux boot: %w", err)
		}
		if attempt >= maxBootAttempts {
			logger.Warn("reed: boot gave up after fast-failure spiral guard", "socket", e.Socket(), "session", session, "attempts", attempt, "elapsed", time.Since(bootStart))
			return false, nil, fmt.Errorf("tmux session did not start after %d attempts (fast-failure spiral guard; see maxBootAttempts)", attempt)
		}
		if time.Now().After(bootDeadline) {
			logger.Warn("reed: boot gave up after overall timeout", "socket", e.Socket(), "session", session, "attempts", attempt, "elapsed", time.Since(bootStart))
			return false, nil, fmt.Errorf("tmux session did not start within %s", bootOverallTimeout)
		}
	}

	e.touchDiscoverSignal()
	e.logBootWindowLocked()

	if runtime.GOOS != "windows" {
		if err := e.guardBootSessionLocked(identityBefore, tmuxConf); err != nil {
			return false, nil, err
		}
	}

	if err := e.pinBootOptionsLocked(mouse, shellPath); err != nil {
		return false, nil, err
	}

	return true, stripped, nil
}

// bootWindowFormat is the display-message format that names a freshly booted session's one window:
// the window id, the pane id, then the window name.
const bootWindowFormat = "#{window_id} #{pane_id} #{window_name}"

// logBootWindowLocked logs at Info the window a fresh boot's new-session opened, by window id, pane id and name,
// so every window in a session traces to the reed step that opened it.
// A failed or unparsable read logs at Debug and never fails the boot.
func (e *Engine) logBootWindowLocked() {
	out, err := e.tmux.output("display-message", "-p", "-t", exactSessionWindowTarget(e.SessionName()), bootWindowFormat)
	fields := strings.SplitN(strings.TrimSpace(out), " ", 3)
	if err != nil || len(fields) != 3 {
		logger.Debug("reed: could not read the booted session's first window", "socket", e.Socket(), "session", e.SessionName(), "answer", strings.TrimSpace(out), "err", err)
		return
	}
	logger.Info("reed: opened the session's first window", "socket", e.Socket(), "session", e.SessionName(), "window", fields[0], "pane", fields[1], "name", fields[2])
}

// pinBootOptionsLocked pins the options a fresh boot sets on the server and session it just spawned.
// The `remain-on-exit` and `mouse` pins are correctness dependencies;
// the geometry pins, which include the `window-resized` unpin, are non-fatal.
// Boot options never re-apply to an already-up session.
// It must run with the op lock held.
func (e *Engine) pinBootOptionsLocked(mouse, shellPath string) error {
	// remain-on-exit keeps a pane whose command exits around as pane_dead=1 instead of vanishing.
	// A vanished pane would also kill the session if it were the last pane.
	// Dead-pane detection depends on this option.
	if err := e.tmux.run("set-option", "-g", "remain-on-exit", "on"); err != nil {
		return fmt.Errorf("set remain-on-exit: %w", err)
	}
	// Even "off" must be set on every fresh boot,
	// so the live mouse state does not depend on the tmux backend's default.
	if err := e.tmux.run("set-option", "-g", "mouse", mouse); err != nil {
		return fmt.Errorf("set mouse: %w", err)
	}

	// The geometry pins are non-fatal.
	// The status and window-size options are geometry-quality settings.
	// When they are absent, tmux falls back to its own proportional rescale, and the session still works.
	// psmux's support for both is unverified in this repo,
	// so a capability reed cannot confirm must not take the boot down.
	e.pinGeometryOptionsLocked(exactSessionWindowTarget(e.SessionName()), shellPath)
	return nil
}

// touchDiscoverSignal creates or truncates the told discover signal file, waking the watchdog daemon's discovery.
// It does nothing when no path is told, and a failure is logged at Warn, never failing the boot.
func (e *Engine) touchDiscoverSignal() {
	path := e.geom.DiscoverSignalPath
	if path == "" {
		return
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		logger.Warn("reed: could not touch the discover signal", "socket", e.Socket(), "path", path, "err", err)
	}
}

// writeDiscoverStop writes DiscoverStopMarker as the whole content of the told discover signal file.
// That asks the hub's watchdog daemon to stop.
// The write is atomic,
// so the daemon's watch never sees the file created empty before the marker lands.
// It does nothing when no path is told, and a failure is logged at Warn, never failing Down.
func (e *Engine) writeDiscoverStop() {
	path := e.geom.DiscoverSignalPath
	if path == "" {
		return
	}
	if err := fsx.AtomicWriteBytes(path, []byte(DiscoverStopMarker)); err != nil {
		logger.Warn("reed: could not write the discover stop", "socket", e.Socket(), "path", path, "err", err)
	}
}

// upLocked ensures the server and session exist and reports whether this call booted them.
// It must run with the op lock held.
func (e *Engine) upLocked() (UpResult, bool, error) {
	var result UpResult
	booted, stripped, err := e.ensureServerAndSessionLocked()
	if err != nil {
		return result, booted, err
	}

	st, err := e.loadOrInitStateLocked()
	if err != nil {
		return result, booted, err
	}

	// On a server rebirth the reborn session reuses pane ids, since the initial pane is %1 again.
	// A persisted binding would then be mistaken for a live strand, so every binding is cleared:
	// a just-booted session hosts none of the prior strands.
	// They stay not-live until Resume relaunches them.
	// The stripped env keys are stamped for diagnosis: reed.json records what the server spawn removed.
	// The Selvage pane id is cleared for the same reason, since a reused id would look like the live Selvage pane.
	if booted {
		e.clearAllPaneBindingsLocked(st)
		st.StrippedEnv = stripped
		clearSelvagePaneBinding(st)
	}

	if err := e.ensureSelvagePaneLocked(st); err != nil {
		return result, booted, err
	}
	e.markResolvedStrandWindowLocked(st)

	if _, err := e.reconcileApplyPersistLocked(st); err != nil {
		return result, booted, err
	}

	// Selvage is not a strand and never appears in st.Strands, so len(st.Strands) excludes it.
	// Do not add Selvage to st.Strands: it must never be counted as a strand.
	result = UpResult{Session: e.SessionName(), Socket: e.Socket(), Strands: len(st.Strands)}
	return result, booted, nil
}

// withBootOpLock runs fn under the operation lock, for an op that always boots.
// Before fn's first tmux round trip, it refuses these inputs:
// a boot-time config error, an over-long socket path, an unresolvable shell, or an unusable `reed.tmux_conf`.
func (e *Engine) withBootOpLock(fn func() error) error {
	return e.withOpLock(func() error {
		if _, _, err := e.validateBootConfig(); err != nil {
			return err
		}
		if _, _, err := e.preflightBootHost(); err != nil {
			return err
		}
		return fn()
	})
}

// Up ensures the server and session exist.
// It never launches strands, and it does not rebuild content after a server restart.
func (e *Engine) Up() (UpResult, error) {
	var result UpResult
	err := e.withRevivalFirst(e.withBootOpLock, func() error {
		var err error
		result, _, err = e.upLocked()
		return err
	})
	return result, err
}

// ensureSessionLocked boots this worktree's session only when there is nothing usable to attach to.
// It reports whether it created a session.
// On an already usable session it validates no config, reconciles nothing and reads or writes no state.
func (e *Engine) ensureSessionLocked() (bool, error) {
	_, usable, err := e.sessionSubstrateLocked()
	if err != nil {
		return false, err
	}
	// This warm path must not reach the boot path, for two reasons.
	// The boot path's reconcile puts every live non-exempt pane on the kill list while the Selvage pane is alive.
	// The boot path also runs its config validation ahead of the already-up check.
	if usable {
		return false, nil
	}
	// After a boot attempt the result must not be a constant true:
	// the session can come up during the call, as when a sibling `lym reed up` runs in another terminal,
	// and true would claim a spawn that never happened.
	_, booted, err := e.upLocked()
	return booted, err
}

// EnsureSession boots this worktree's session only when there is nothing usable to attach to.
// It reports whether it created a session.
// On an already usable session it reads no state, so it raises none of reed's state-level refusals.
// A caller that needs those refusals must make its own Status call.
func (e *Engine) EnsureSession() (booted bool, err error) {
	err = e.withRevivalFirst(e.withOpLock, func() error {
		var innerErr error
		booted, innerErr = e.ensureSessionLocked()
		return innerErr
	})
	return booted, err
}

// Down tears this worktree's session down and waits for the server and pane-child processes to release their resources.
// It also ends the server, which every worktree of the hub shares, but only once no session is left on it.
//
// Down is never refused over a foreign session, and an unreadable state file never fails it.
// That makes it the only way out of such a refusal for an operator who can run lym but not raw tmux.
//
// It deletes the state file, but never kills a live session recorded there under another name:
// that is either this worktree's former session after a rename,
// or a sibling worktree's session after a hand-copied .lym, and the two cannot be told apart.
// The result and a warning name the session left running.
func (e *Engine) Down() (DownResult, error) {
	var result DownResult
	err := e.withOpLock(func() error {
		start := time.Now()
		defer func() {
			logger.Info("reed: down complete", "socket", e.Socket(), "session", e.SessionName(), "duration", time.Since(start))
		}()
		// The server's OS pid must be read while the session can still be queried.
		// It is the only reliable death signal, because tmux's CLI cannot report "no server":
		// list-sessions exits 0 with empty output, and kill-server exits 0 whether or not a server holds the socket.
		serverPID := e.serverPIDLocked()

		// Capture this session's pane process subtrees before kill-session, while the panes still exist to be listed.
		// The whole subtree matters:
		// on Windows the process holding the worktree directory is a deeper descendant of the pane pid.
		// Reaping them keeps Down's "no stray state" guarantee at the pane level.
		// A dead pane's recorded #{pane_pid} must never be a root, since it names a process that already exited.
		// Expanding a recycled pid would make the reap wait on, and then SIGKILL, an unrelated process tree.
		panePIDs := e.paneProcessTreePIDsLocked()

		serverLock, err := e.acquireServerLock()
		if err != nil {
			return err
		}
		ended, serverErr := e.endSessionAndEmptyServerLocked(serverPID)
		serverLock.Release()
		result.EndedServer = ended

		// A slow or failed server death must never skip the pane reap:
		// a skipped reap leaks pane children that keep the worktree directory busy.
		// The server does not keep it busy, since its own cwd is not this worktree.
		// kill-session and kill-server terminate pane children asynchronously, so they can outlive the teardown.
		reapPaneChildren(panePIDs, e.reapTimeout)

		if serverErr != nil {
			return serverErr
		}

		// The abandonment report must read the state file before the delete:
		// after it there is nothing left that names the orphan.
		// A corrupt or absent file reports nothing —
		// Down must stay idempotent and must never fail over a file it is about to remove.
		abandoned := ""
		if st, loadErr := LoadState(e.stateDir()); loadErr == nil && st != nil {
			if verdict, _ := e.classifyRecordedSessionLocked(st.PaneGeneration); verdict == recordedSessionLive {
				abandoned = st.PaneGeneration.SessionName
				logger.Warn("reed: down left a recorded session running on the shared socket and deleted the state naming it",
					"socket", e.Socket(), "session", e.SessionName(), "abandonedSession", abandoned,
					"remedy", fmt.Sprintf("%s -L %s kill-session -t '=%s'", e.TmuxPath(), e.Socket(), abandoned))
			}
		}

		path := filepath.Join(e.stateDir(), reedStateFileName)
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("delete state: %w", err)
		}

		// With reed.json gone nothing can relaunch a strand, so no launch script or identity record has a strand left.
		// Best-effort: Down stays idempotent.
		if err := errors.Join(RemoveLaunchScriptDir(e.geom.AnchorPath), RemoveStrandIdentityDir(e.geom.AnchorPath)); err != nil {
			logger.Warn("reed: could not delete the launch script or strand identity directory", "err", err)
		}

		result.Session = e.SessionName()
		result.AbandonedSession = abandoned
		return nil
	})
	return result, err
}

// sessionlessSocketHolderPersists reports whether a socket holder with no session outlives the stale-socket grace window.
// The window protects a sibling worktree's just-spawned server.
// A holder whose global user option @lym_test_server answers "on" is never stale.
// That option is for test servers kept alive with no session, and reed's own boots must never set it.
// Bound: an operator config that sets the option disables the stale reap for its own servers.
func (e *Engine) sessionlessSocketHolderPersists() bool {
	if out, err := e.tmux.output("show-options", "-gqv", "@lym_test_server"); err == nil && strings.TrimSpace(out) == "on" {
		return false
	}
	deadline := time.Now().Add(staleSocketGrace)
	for {
		// A socket that lists sessions hosts a healthy shared server — never
		// in scope for reaping, no matter what else is pending.
		if out, err := e.tmux.output(listSessionsArgv(runtime.GOOS, "#{session_name}")...); err == nil && strings.TrimSpace(out) != "" {
			return false
		}
		if len(e.serverProcessesOnSocket()) == 0 {
			return false
		}
		if time.Now().After(deadline) {
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// serverPIDLocked returns the pid of the tmux server holding this engine's socket, or 0 when no server answers.
// It must run before kill-session when the caller intends to wait on the server.
//
// The result is the server's pid, not this session's:
// on a socket shared with a sibling worktree, it is returned even when this session is absent.
// Wait on it only once the session list comes back empty.
func (e *Engine) serverPIDLocked() int {
	out, err := e.tmux.output("display-message", "-p", "-t", exactSessionWindowTarget(e.SessionName()), "#{pid}")
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return 0
	}
	return pid
}

// sessionReapRootsLocked returns the reap roots of this session:
// the #{pane_pid} of every pane, in any window, that is present and still running.
// A dead pane's recorded pid may name a recycled process, so it is left out.
// It reads no reed state, so a corrupt state file does not stop it.
// It returns nil on failure and must run before kill-session while panes exist.
func (e *Engine) sessionReapRootsLocked() []int {
	live, err := reapSessionPanes(e.tmux, e.SessionName())
	if err != nil {
		return nil
	}
	return sessionReapRoots(live)
}

// paneProcessTreePIDsLocked returns this session's safe reap roots and their descendants.
// It must run before kill-session while panes exist.
func (e *Engine) paneProcessTreePIDsLocked() []int {
	return e.descendantClosurePIDs(e.sessionReapRootsLocked())
}

// forceKillExitGrace bounds how long to wait for force-kill to land
// (TerminateProcess is asynchronous on Windows; generous for CPU saturation).
const forceKillExitGrace = 5 * time.Second

// reapExitTimeout is the production bound on pane-child and server reaps before force-killing.
// Generous for CPU saturation.
const reapExitTimeout = 15 * time.Second

// processExitPoll is how often a pid's liveness is re-probed while waiting for it to exit.
// It polls rather than blocking on the kernel, because every pid reed waits on belongs to another process's child tree.
const processExitPoll = 50 * time.Millisecond

// ensureServerGoneLocked guarantees no tmux process remains on this engine's socket after kill-server,
// force-reaping any that outlives the asynchronous teardown.
// Once no process remains, it removes that server's socket file.
func (e *Engine) ensureServerGoneLocked(serverPID int) error {
	_ = waitProcessExit(serverPID, e.reapTimeout)
	if len(e.serverProcessesOnSocket()) == 0 {
		e.removeSocketFile()
		return nil
	}
	if err := e.reapSocketProcesses(); err != nil {
		return err
	}
	e.removeSocketFile()
	return nil
}

// removeSocketFile removes the socket file the just-killed server left behind.
// A failure is logged and never fails the teardown.
func (e *Engine) removeSocketFile() {
	if err := removeStaleSocket(socketDirFromEnv(), e.Socket()); err != nil {
		logger.Debug("reed: could not remove the torn-down server's socket file", "socket", e.Socket(), "err", err)
	}
}

// reapPaneChildren waits up to timeout for pane child processes to exit, force-killing stragglers.
// Pane-destroying ops must reap children to avoid worktree dir locks.
// pids is the descendant closure snapshotted before the kill.
// Every other process still in a session one of them led is reaped too, such as a command forked after the snapshot.
func reapPaneChildren(pids []int, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	reapPIDsBy(pids, deadline)

	snapshotted := make(map[int]bool, len(pids))
	for _, pid := range pids {
		snapshotted[pid] = true
	}
	var late []int
	for _, pid := range sessionMemberPIDs(pids) {
		if !snapshotted[pid] {
			late = append(late, pid)
		}
	}
	reapPIDsBy(late, deadline)
}

// reapPIDsBy waits until deadline for each of pids to exit, force-killing and confirming each one still up when it passes.
func reapPIDsBy(pids []int, deadline time.Time) {
	for _, pid := range pids {
		if pid <= 0 {
			continue
		}
		if err := waitProcessExit(pid, time.Until(deadline)); err == nil {
			continue
		}
		// The graceful window elapsed with the process still up:
		// a pane child that ignores or is out of reach of tmux's own SIGHUP cascade (a trapped SIGHUP, a detached session).
		if err := proc.KillPID(pid); err != nil {
			logger.Warn("reed: failed to force-kill straggling pane child", "pid", pid, "err", err)
			continue
		}
		if err := waitProcessExit(pid, forceKillExitGrace); err != nil {
			logger.Warn("reed: pane child survived force-kill", "pid", pid, "err", err)
		}
	}
}

// waitServerProcessesGone waits up to timeout until no tmux process names this socket,
// the main server and any "__warm__" helper included.
func (e *Engine) waitServerProcessesGone(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		pids := e.serverProcessesOnSocket()
		if len(pids) == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("tmux processes %v still on socket %s after %s", pids, e.Socket(), timeout)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// reapSocketProcesses force-terminates every tmux process on this engine's socket and confirms they're gone.
// Zombie servers and helpers that ignore socket-routed kill-server need this.
func (e *Engine) reapSocketProcesses() error {
	_ = e.tmux.run("kill-server")
	for _, pid := range e.serverProcessesOnSocket() {
		// Best-effort per pid: a socket holder that exited between the scan and this kill is what the reap wants.
		// waitServerProcessesGone decides the outcome.
		if err := proc.KillPID(pid); err != nil {
			logger.Debug("reed: best-effort kill of socket holder failed", "socket", e.Socket(), "pid", pid, "err", err)
		}
	}
	return e.waitServerProcessesGone(e.reapTimeout)
}

// waitProcessExit blocks until the process named by pid is no longer running, or errors after timeout.
// A pid of zero or less returns nil at once, and pid need not be a child of this process.
//
// A pid recycled after the caller's snapshot reads as running and burns the full timeout,
// and a force-kill then hits an unrelated process.
// Snapshot only live processes: a dead pane's #{pane_pid} is still reported after its process exits.
//
// A not-yet-reaped zombie reads as running for a short while.
// A nil result is no proof that the process's resources are released; it shows only that the pid no longer answers.
func waitProcessExit(pid int, timeout time.Duration) error {
	if pid <= 0 {
		return nil
	}
	// Do not replace this wait with os.Process.Wait: on a non-child it returns ECHILD at once,
	// so the process would be reported as already exited.
	deadline := time.Now().Add(timeout)
	for {
		if !proc.IsAlive(pid) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("process %d still up %s after teardown", pid, timeout)
		}
		time.Sleep(processExitPoll)
	}
}

// noSessionMessage builds operator-facing text for an absent session,
// pointing at resume (if strands exist) or up (if empty).
//
// stateReadable is false when reed could not read its persisted state at all, and strandCount then means nothing.
// The text then claims neither that strands are persisted nor that none are, and names `lym reed down` and `lym reed up`.
// Do not treat an unreadable state as an empty one: `up` then fails with the corrupt-file error.
func noSessionMessage(strandCount int, stateReadable bool) string {
	if !stateReadable {
		return `no reed session, and reed's persisted state could not be read; run "lym reed down" to clear it, or "lym reed up" for the full diagnosis`
	}
	if strandCount <= 0 {
		return `no reed session; run "lym reed up"`
	}
	return fmt.Sprintf(`no reed session (%d strands persisted); run "lym reed resume" to rebuild, or "lym reed up" for a bare substrate`, strandCount)
}

// requireSessionLocked returns an actionable error when this worktree's session does not exist.
// The error also says whether resume would have content to rebuild, and wraps ErrNoSession.
//
// When the state records a live session under another name,
// the foreign-session refusal is returned instead, since `lym reed resume` and `lym reed up` both refuse there.
// That covers a worktree renamed while its session was up, and a .lym copied between worktrees of one hub.
// For a state that names this worktree's own session, looking for a foreign one costs no tmux round trip.
func (e *Engine) requireSessionLocked() error {
	up, err := e.tmux.hasSession(e.SessionName())
	if err != nil {
		return fmt.Errorf("check session: %w", err)
	}
	if up {
		return nil
	}

	// st.SelvagePaneID is a separate field and never part of Strands, so len(st.Strands) excludes Selvage.
	strandCount := 0
	st, loadErr := LoadState(e.stateDir())
	if st != nil {
		strandCount = len(st.Strands)
		if err := e.refuseLiveForeignSessionLocked(st.PaneGeneration); err != nil {
			return err
		}
	}
	// A missing file is readable and empty, not unreadable: a new worktree has no reed.json
	// and still gets the plain "run lym reed up" text.
	return noSessionError{msg: noSessionMessage(strandCount, loadErr == nil)}
}

// Status reports the live/dead state of this session's tracked strands.
// It is read-only.
func (e *Engine) Status() (StatusResult, error) {
	var result StatusResult
	err := e.withOpLock(func() error {
		if err := e.requireSessionLocked(); err != nil {
			return err
		}
		session := e.SessionName()

		st, err := e.loadOrInitStateLocked()
		if err != nil {
			return err
		}

		live, windows, err := e.listStrandAndWindowPanes(st)
		if err != nil {
			return fmt.Errorf("list panes: %w", err)
		}
		present := presentPanes(st.Strands, live, windows)

		// Strand liveness comes from engineAliveIDSet, not liveIDSet:
		// a strand whose pane is dead, or shows only its start shell past the launch grace, is not live.
		// The operator asks status whether the strand's engine is running, not whether tmux still lists a pane for it.
		// Present, OwnWindow and PanePID stay pane-level.
		aliveIDs := e.engineAliveIDSet(present)
		presentIDs := liveIDSet(present)
		runningIDs := aliveIDSet(present)
		alivePIDs := make(map[string]int, len(present))
		for _, p := range present {
			if !p.Dead {
				alivePIDs[p.ID] = p.PID
			}
		}
		// Selvage is not a strand and is never reported here (see ReedState.SelvagePaneID).
		// Status still succeeds when st.Strands is empty but Selvage is alive, because the session is up.
		// Appending a Selvage row here would be wrong.
		elsewhere, unread := e.strandsElsewhereLocked(st.Strands, windows)
		strands := make([]StrandStatus, len(st.Strands))
		for i, s := range st.Strands {
			strands[i] = StrandStatus{GUID: s.GUID, Name: s.Name, PaneID: s.PaneID, PanePID: alivePIDs[s.PaneID], Live: aliveIDs[s.PaneID], Present: presentIDs[s.PaneID], OwnWindow: isOwnWindow(s.Display), Elsewhere: elsewhere[s.PaneID], Down: downCause(s.PaneID, aliveIDs, runningIDs, presentIDs, elsewhere[s.PaneID], unread[s.PaneID]), Retiring: s.Retiring, Held: s.Held, Color: e.withColor(s).Color, LymBin: s.LymBin, Provider: s.Provider}
		}

		result = StatusResult{Session: session, Socket: e.Socket(), Strands: strands}
		return nil
	})
	return result, err
}
