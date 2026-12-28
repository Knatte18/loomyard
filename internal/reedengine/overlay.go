// overlay.go holds the tmux subprocess layer: TmuxCmd runs tmux on one server and exposes typed helpers.
// Each invocation is traced with logger.Debug, so -vv shows the exact tmux command line.
// The file is domain-free: it knows only tmux session and pane primitives, not any caller's vocabulary.

package reedengine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// TmuxCmd runs tmux for one binary and one server, addressed by -L socket name or by -S socket path.
type TmuxCmd struct {
	tmuxPath string
	socket   string
	// socketPath, when non-empty, addresses the server by `-S <path>` instead of `-L <socket>`.
	socketPath string
	// configFile, when non-empty, leads the server flags with `-f <configFile>`.
	// A server this command starts reads that config, not the operator's; a running server ignores the flag.
	configFile string
	// execHook, when non-nil, replaces the subprocess exec in both run and output.
	// It is a test-only override that scripts tmux's response, so no live server is needed.
	// It is the only way to reproduce the psmux-only failure shape:
	// tmux exits 0 and prints the id of an existing pane, which native tmux cannot produce.
	// capture is true for a call that captures stdout and false for one that discards it.
	// args is the tmux subcommand argv without the leading -L socket.
	// A hook therefore matches on args[0].
	// stdin is the bytes written to the command's standard input, passed beside args rather than inside them.
	// It is nil except for a call that writes stdin.
	execHook func(capture bool, stdin []byte, args ...string) (string, error)
	// floorLine is the `tmux -V` line that the floor check reads for a hook-driven command.
	// It is read only when execHook is set; empty admits any version.
	floorLine string
	// pause, when non-nil, replaces time.Sleep between EAGAIN retries, so a test retries without waiting.
	pause func(time.Duration)
	// answerTimeout bounds how long one call waits for the server's answer; zero waits without end.
	answerTimeout time.Duration
	// waitDelay bounds the wait for a client's output once the client has ended or was killed; zero waits without end.
	waitDelay time.Duration
}

const (
	// tmuxAnswerTimeout is the answerTimeout of a command built by a constructor.
	tmuxAnswerTimeout = 30 * time.Second
	// tmuxWaitDelay is the waitDelay of a command built by a constructor.
	tmuxWaitDelay = 5 * time.Second

	// execAgainAttempts is the total number of tries for a tmux exec that fails with EAGAIN.
	execAgainAttempts = 4
	// execAgainFirstDelay is the wait before the first retry of such an exec; each later wait doubles it.
	execAgainFirstDelay = 250 * time.Millisecond
)

// retryExecAgain returns the result of attempt, retrying after a doubling wait while it fails with EAGAIN.
// The number of tries is limited, and the last one's result is returned when the limit is reached.
// Each EAGAIN failure is noted in the process's spawn-refusal record, and each retry is logged at Warn with args.
// A tmux that started and exited nonzero is never retried, so a retry never repeats a tmux command that ran.
func retryExecAgain[T any](p TmuxCmd, args []string, attempt func() (T, error)) (T, error) {
	delay := execAgainFirstDelay
	for try := 1; ; try++ {
		value, err := attempt()
		if !proc.NoteSpawnAgain(err) || try == execAgainAttempts {
			return value, err
		}
		logger.Warn("reed: tmux could not be started, retrying", "args", args, "attempt", try, "delay", delay, "err", err)
		if p.pause != nil {
			p.pause(delay)
		} else {
			time.Sleep(delay)
		}
		delay *= 2
	}
}

// NewTmuxCmd builds a TmuxCmd bound to the given binary and -L socket.
func NewTmuxCmd(tmuxPath, socket string) TmuxCmd {
	return TmuxCmd{tmuxPath: tmuxPath, socket: socket, answerTimeout: tmuxAnswerTimeout, waitDelay: tmuxWaitDelay}
}

// newTmuxCmdForSocketPath builds a TmuxCmd bound to the given binary and the server listening on socketPath (-S).
func newTmuxCmdForSocketPath(tmuxPath, socketPath string) TmuxCmd {
	return TmuxCmd{tmuxPath: tmuxPath, socketPath: socketPath, answerTimeout: tmuxAnswerTimeout, waitDelay: tmuxWaitDelay}
}

// withoutDeadline returns this command with no bound on the wait for an answer.
// It is for a call that ends only when the operator acts, and must not be used while holding a lock.
func (p TmuxCmd) withoutDeadline() TmuxCmd {
	p.answerTimeout = 0
	return p
}

// serverArgs returns the leading flags that address this command's server.
func (p TmuxCmd) serverArgs() []string {
	var args []string
	if p.configFile != "" {
		args = append(args, "-f", p.configFile)
	}
	if p.socketPath != "" {
		return append(args, "-S", p.socketPath)
	}
	return append(args, "-L", p.socket)
}

// run runs a command with the server flags prepended and folds stderr into the returned error.
// A tmux that could not be started for EAGAIN is retried.
func (p TmuxCmd) run(args ...string) error {
	return p.runStdin(nil, args...)
}

// runStdin runs a command with stdin written to its standard input.
// A nil stdin leaves the standard input empty.
// The bytes are never logged.
func (p TmuxCmd) runStdin(stdin []byte, args ...string) error {
	if err := p.checkFloor(); err != nil {
		return err
	}
	_, err := retryExecAgain(p, args, func() (struct{}, error) {
		if p.execHook != nil {
			_, err := p.execHook(false, stdin, args...)
			return struct{}{}, err
		}
		return struct{}{}, p.runClient(stdin, io.Discard, args)
	})
	return err
}

// output runs a command with the server flags prepended and captures its stdout, folding stderr into the error.
// A tmux that could not be started for EAGAIN is retried.
func (p TmuxCmd) output(args ...string) (string, error) {
	if err := p.checkFloor(); err != nil {
		return "", err
	}
	return retryExecAgain(p, args, func() (string, error) {
		if p.execHook != nil {
			return p.execHook(true, nil, args...)
		}
		var stdout bytes.Buffer
		err := p.runClient(nil, &stdout, args)
		return stdout.String(), err
	})
}

// runClient runs one tmux client with the server flags prepended to args and waits for it to end.
// A nil stdin leaves the standard input empty.
// A client whose server gives no answer within answerTimeout is killed.
// The error then names the server and wraps context.DeadlineExceeded, never an *exec.ExitError,
// so it does not read as an answer from tmux.
// The server may still carry out such a command once it answers again.
func (p TmuxCmd) runClient(stdin []byte, stdout io.Writer, args []string) error {
	fullArgs := append(p.serverArgs(), args...)
	logger.Debug("tmux", "args", fullArgs)
	ctx := context.Background()
	if p.answerTimeout > 0 {
		bounded, cancel := context.WithTimeout(ctx, p.answerTimeout)
		defer cancel()
		ctx = bounded
	}
	cmd := exec.CommandContext(ctx, p.tmuxPath, fullArgs...)
	cmd.WaitDelay = p.waitDelay
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stderr bytes.Buffer
	cmd.Stdout = stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil && ctx.Err() != nil {
		return fmt.Errorf("tmux server %s did not answer %s within %s: %w", p.serverAddress(), args[0], p.answerTimeout, ctx.Err())
	}
	return wrapTmuxError(err, stderr.Bytes())
}

// isUnanswered reports whether err says that a tmux call got no answer in time,
// so it tells nothing about the server's sessions, panes or options.
func isUnanswered(err error) bool {
	return errors.Is(err, context.DeadlineExceeded)
}

// serverAddress returns the socket path or socket name that addresses this command's server.
func (p TmuxCmd) serverAddress() string {
	if p.socketPath != "" {
		return p.socketPath
	}
	return p.socket
}

// wrapTmuxError attaches tmux's stderr to err, so a failure carries tmux's own diagnosis.
// The result wraps err, so errors.As can unwrap it.
func wrapTmuxError(err error, stderr []byte) error {
	if err == nil {
		return nil
	}
	msg := strings.TrimSpace(string(stderr))
	if msg == "" {
		return err
	}
	return fmt.Errorf("%w: %s", err, msg)
}

// exactSessionTarget returns session as an exact-match target ("=<name>").
// Without the "=" prefix, tmux may prefix-match another session, such as a sibling worktree's.
func exactSessionTarget(session string) string {
	return "=" + session
}

// exactSessionWindowTarget returns session as an exact-match window or pane target ("=<name>:").
// tmux's window and pane parsing rejects a bare "=<name>", which needs the trailing ":".
func exactSessionWindowTarget(session string) string {
	return "=" + session + ":"
}

// ListSessions returns the name of every session live on the -L socket socketKey, using the binary tmuxPath,
// which every session on one hub socket shares.
//
// An empty slice with a nil error means tmux exited 0 with no sessions, a normal empty hub.
// A non-nil error means the round trip itself failed.
// The error carries tmux's stderr, and nothing more.
func ListSessions(tmuxPath, socketKey string) ([]string, error) {
	return listSessionsVia(NewTmuxCmd(tmuxPath, socketKey))
}

// IsNoServer reports whether err is a tmux error saying that nothing answers at the socket path.
// That covers `no server running on`, which a socket file that refuses connections reports.
// It also covers `error connecting to` followed by `(No such file or directory)`, which means the socket is absent.
// The error does not prove that no server runs.
// An absent socket occurs after a reboot or on a hub whose server never started.
// It also occurs when a live server's socket file was removed or lies under another TMUX_TMPDIR.
func IsNoServer(err error) bool {
	if err == nil {
		return false
	}
	message := err.Error()
	if strings.Contains(message, "no server running on") {
		return true
	}
	return strings.Contains(message, "error connecting to") && strings.Contains(message, "(No such file or directory)")
}

// listSessionsVia lists the sessions of the server that cmd addresses, and returns their names.
func listSessionsVia(cmd TmuxCmd) ([]string, error) {
	out, err := cmd.output("list-sessions", "-F", "#{session_name}")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		names = append(names, line)
	}
	return names, nil
}

// reapSessionPanes lists the panes of every window of session.
// A kill-session ends all of those panes, so a session reap covers the process trees of every window.
func reapSessionPanes(cmd TmuxCmd, session string) ([]LivePane, error) {
	return cmd.listSessionPanes(session)
}

// reapSessionKill kills session by exact-match target.
// Never pass a bare "-t session": it prefix-matches a sibling worktree's session.
func reapSessionKill(cmd TmuxCmd, session string) error {
	return cmd.run("kill-session", "-t", exactSessionTarget(session))
}

// ReapSession reaps a session whose worktree no longer exists, along with the processes its panes run.
// It builds no Engine, because a gone worktree has no live Geometry to build one from.
// It acquires no lock and touches no state directory, which is what makes it legal for a gone worktree.
// It reads no geometry beyond socketKey and sessionName, both passed as plain strings.
//
// The pane-derived descendant closure must never be computed after the kill:
// kill-session reparents the pane children, so a closure computed then collapses to the root pids alone;
// it silently loses the detached agent descendants the reap exists to kill.
//
// timeout bounds the wait for the pane children to exit before they are force-killed.
// Zero selects a default.
// It returns the error of the session kill.
func ReapSession(tmuxPath, shellPath, socketKey, sessionName string, timeout time.Duration) error {
	if timeout == 0 {
		timeout = reapExitTimeout
	}
	targets, killErr := killSessionForReap(NewTmuxCmd(tmuxPath, socketKey), shellPath, socketKey, sessionName)
	waitForReapedPanes(targets, killErr, socketKey, sessionName, timeout)
	return killErr
}

// killSessionForReap snapshots the process trees of the session's panes and then kills the session.
// It returns the snapshotted processes, which the caller must still wait on, and the kill's error.
func killSessionForReap(cmd TmuxCmd, shellPath, socketKey, sessionName string) (targets []reapTarget, killErr error) {
	live, err := reapSessionPanes(cmd, sessionName)
	if err != nil {
		// A session whose panes cannot be listed is the one most worth killing, so a
		// listing failure never skips the kill — it only loses the descendant closure.
		logger.Warn("reed: could not list panes before reaping session", "socket", socketKey, "session", sessionName, "err", err)
		live = nil
	}

	// eng carries only the one field that descendantClosurePIDs' Windows body reads (it spawns e.cfg.Shell);
	// its Linux body reads no Engine field, and neither body reads geometry.
	// This Engine is a throwaway that exists only to reach one method.
	eng := &Engine{cfg: Config{Shell: shellPath}}
	targets = eng.reapTargetsBelow(sessionReapRoots(live))

	logger.Info("reed: reaping orphaned session", "socket", socketKey, "session", sessionName, "pids", len(targets))
	return targets, reapSessionKill(cmd, sessionName)
}

// waitForReapedPanes waits up to timeout for a killed session's pane processes to exit, force-killing stragglers.
// It logs the reap as done, with the error of the session kill.
func waitForReapedPanes(targets []reapTarget, killErr error, socketKey, sessionName string, timeout time.Duration) {
	reapPaneChildren(targets, timeout)
	logger.Info("reed: reaped orphaned session", "socket", socketKey, "session", sessionName, "err", killErr)
}

// EndSessionByName ends the named session of a worktree that is already gone.
// It writes no state and takes no lock of the gone worktree, since recreating its .lym directory would be wrong.
// It holds the hub-wide server lock filed in serverLockDir, the hub's logs directory.
// It holds that lock from its session check through the server teardown,
// so a sibling worktree's session boot never lands between them.
// It waits for the ended session's pane processes only after releasing the lock, so no boot waits on them.
// It reads no geometry.
// It reaches only the exact-match session it is named, on the socket it is given.
// It ends that socket's server only once the server is proven to host no session.
// A failed listing leaves the server up while one of the key lives or the process table cannot be read.
// After that kill it removes the server's socket file as a best effort:
// a socket file that still answers after a bounded wait stays, with no error.
// It must never be called for a session whose worktree is still present.
//
// It reports whether a session existed and was reaped.
// An absent session returns (false, nil) and kills nothing.
func EndSessionByName(tmuxPath, shellPath, socketKey, sessionName, serverLockDir string) (bool, error) {
	// The throwaway Engine carries only the fields the socket scan reads.
	scanner := &Engine{
		cfg: Config{Tmux: tmuxPath, Shell: shellPath}, geom: Geometry{SocketKey: socketKey},
		tmux: NewTmuxCmd(tmuxPath, socketKey), serverGrace: staleSocketGrace,
	}
	return endSessionByNameVia(scanner.serverProbe(), shellPath, socketKey, sessionName, serverLockDir)
}

// endSessionByNameVia ends a session on the server that probe reads.
func endSessionByNameVia(probe serverProbe, shellPath, socketKey, sessionName, serverLockDir string) (bool, error) {
	cmd := probe.cmd
	serverLock, err := acquireServerLockIn(serverLockDir)
	if err != nil {
		return false, err
	}

	present, err := cmd.hasSession(sessionName)
	if err != nil || !present {
		serverLock.Release()
		return false, err
	}

	targets, killErr := killSessionForReap(cmd, shellPath, socketKey, sessionName)

	// kill-server leaves the socket file behind, so it is removed once the server stops answering.
	if _, none := noReedSessionLeftLocked(probe, socketKey, sessionName); none {
		logger.Info("reed: tearing down tmux server after ending session by name", "socket", socketKey, "session", sessionName)
		if err := cmd.run("kill-server"); err != nil {
			logger.Debug("reed: best-effort kill-server failed", "socket", socketKey, "err", err)
		}
		if err := removeSocketFileOnceGone(filepath.Dir(resolvedSocketPath(socketKey)), socketKey, socketGoneWait); err != nil {
			logger.Debug("reed: could not remove the torn-down server's socket file", "socket", socketKey, "err", err)
		}
	}
	serverLock.Release()

	waitForReapedPanes(targets, killErr, socketKey, sessionName, reapExitTimeout)
	return true, killErr
}

// hasSession reports whether the named session exists (by exact match, not prefix).
func (p TmuxCmd) hasSession(name string) (bool, error) {
	err := p.run("has-session", "-t", exactSessionTarget(name))
	if err == nil {
		return true, nil
	}

	// The interface, rather than *exec.ExitError, lets a test script tmux's exit-1 answer through the exec seam.
	// The test then spawns no process.
	var exitErr interface{ ExitCode() int }
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return false, nil
	}

	return false, err
}

// paneListFormat is the list-panes format of one pane.
// The last field joins the title, the current command and the start command with tabs.
const paneListFormat = "#{pane_id} #{pane_dead} #{pane_top} #{pane_pid} #{pane_title}\t#{pane_current_command}\t#{pane_start_command}"

// listPanes returns the panes of the window that windowTarget names.
func (p TmuxCmd) listPanes(windowTarget string) ([]LivePane, error) {
	out, err := p.output("list-panes", "-t", windowTarget, "-F", paneListFormat)
	if err != nil {
		return nil, err
	}
	return parsePaneList(out)
}

// listSessionPanes returns the panes of every window of session.
func (p TmuxCmd) listSessionPanes(session string) ([]LivePane, error) {
	out, err := p.output("list-panes", "-s", "-t", exactSessionTarget(session), "-F", paneListFormat)
	if err != nil {
		return nil, err
	}
	return parsePaneList(out)
}
