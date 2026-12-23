// up.go implements the `up` and `down` reed verbs: up boots this worktree's substrate, and down tears it down.
// down also clears the persisted strand state; the shared per-hub server stops only when this was its last session.
// Neither verb touches a strand's command: up never launches one.
// It also gives a paused worktree its session back.

package reedcli

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/spf13/cobra"
)

func (c *reedCLI) upCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "up",
		Short:       "boot the reed substrate (server + session) for this worktree",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `up ensures this hub's named tmux server and this worktree's session
exist (booting them if absent, a no-op if already up), then reconciles dead
panes and re-applies the current strand layout.

Before booting, up verifies the configured multiplexer binary meets the
pinned minimum version and exposes the required command surface, failing
loud with a JSON error ({"ok":false,"error":...}) if it does not.

up refuses a directory that is no worktree of the hub, such as the hub's
Bolt checkout or a pair's records sibling, and names the hub to run it from
instead.

up is substrate-only: it never launches or relaunches a strand command.
Bringing strand content back after a server restart is "lym reed resume"'s
job, not up's.

Setting ` + reedKeyName("debug_log") + ` (or LYM_REED_DEBUG=1) enables server verbose
logging to <hub>/` + fabriclayout.BoltDirName + `/.lym/logs/, as forensics for unexplained server deaths; it
applies only when this up actually boots the shared per-hub server, and
an existing reed.yaml lacking the key takes the default until "lym config reconcile" writes it.

Example:
  lym reed up`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			out := cmd.OutOrStdout()

			result, err := c.eng.Up()
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}

			// ensureWatchdogSpawned runs after Up returns without error and before the envelope is written:
			// the daemon needs a live session to discover, and up is the op that ensures one exists.
			c.ensureWatchdogSpawned()

			clihelp.SetExit(cmd.Context(), output.Ok(out, map[string]any{
				"session": result.Session,
				"socket":  result.Socket,
				"strands": result.Strands,
			}))
			return nil
		},
	}
}

// endPairProcesses ends the registered processes of the invoking worktree's pair.
// It runs before `down` kills the session, and it returns what it ended.
// The prime is not a pair, so it ends nothing and returns an empty list.
// It returns an error when the worktree or the prime cannot be resolved, or the prime's teardown cannot be built.
// It reads local state only and makes no network call.
func (c *reedCLI) endPairProcesses(ctx context.Context) ([]runproc.Ended, error) {
	location, err := lymcwd.Resolve(c.anchorPath)
	if err != nil {
		return nil, err
	}
	primeName, err := fabricengine.PrimeName(location)
	if err != nil {
		return nil, fmt.Errorf("resolve the hub's prime: %w", err)
	}
	if primeName == location.WorktreeName {
		return nil, nil
	}
	prime, err := lymcwd.ResolveWorktree(filepath.Join(location.HubPath, primeName))
	if err != nil {
		return nil, fmt.Errorf("locate the hub's prime %q: %w", primeName, err)
	}
	teardown, err := pairteardown.New(prime)
	if err != nil {
		return nil, err
	}
	return teardown.EndBeforeSessionDown(ctx, location.WorktreeName)
}

// DownReport is what one down of a worktree's reed session did.
type DownReport struct {
	// Session is the session the down killed.
	Session string `json:"session"`
	// Ended holds the pair's registered processes the down ended before the session, empty in the prime.
	Ended []runproc.Ended `json:"ended_processes"`
	// AbandonedSession is a different live session the worktree's state recorded, which the down left running.
	AbandonedSession string `json:"abandoned_session,omitempty"`
}

// DownWorktree takes down the reed session of the worktree at location, as `lym reed down` run there does.
// In a pair it first ends the pair's registered processes, and it refuses a run that is running and unpaused.
// It then kills the session, clears its strand state, and ends the hub's server when that was its last session.
// It serves a caller that takes down the sessions of several worktrees from one process.
func DownWorktree(ctx context.Context, location *lymcwd.Location) (DownReport, error) {
	c := &reedCLI{}
	if err := c.wireLocation(location); err != nil {
		return DownReport{}, err
	}
	return c.down(ctx)
}

// RestorePausedWorktree gives the paused worktree at location its reed session back and starts no agent.
// The session gets a window named paused, which shows the pause and its reason until the pause lifts.
// It reports whether it opened that window.
// A session with a live strand or an open paused window is left as it is.
func RestorePausedWorktree(location *lymcwd.Location) (bool, error) {
	c := &reedCLI{suppressWatchdogSpawn: testing.Testing()}
	if err := c.wireLocation(location); err != nil {
		return false, err
	}
	opened, err := c.eng.OpenPausedWindow([]string{"tender", "held"})
	if err != nil {
		return false, err
	}
	c.ensureWatchdogSpawned()
	return opened, nil
}

// down ends the pair's registered processes, kills the session and clears its strand state.
// When it ended the hub's server it waits for the watchdog daemon to leave its loop.
func (c *reedCLI) down(ctx context.Context) (DownReport, error) {
	endProcesses := c.endProcesses
	if endProcesses == nil {
		endProcesses = c.endPairProcesses
	}
	ended, err := endProcesses(ctx)
	if err != nil {
		return DownReport{}, err
	}

	result, err := c.strandEngine().Down()
	if err != nil {
		return DownReport{Ended: ended}, err
	}
	if result.EndedServer {
		// The wait sends nothing to the watchdog: Down already wrote the stop.
		// It only holds the verb until the daemon has left its loop.
		wait, poll, probe, sleep := c.downLockWait, c.downLockPoll, c.downLockProbe, c.downLockSleep
		if wait == 0 {
			wait = watchdogDownWait
		}
		if poll == 0 {
			poll = watchdogDownPoll
		}
		if probe == nil {
			probe = probeWatchdogLock
		}
		if sleep == nil {
			sleep = time.Sleep
		}
		waitWatchdogLockFree(c.hubPath, wait, poll, probe, sleep)
	}
	return DownReport{Session: result.Session, Ended: ended, AbandonedSession: result.AbandonedSession}, nil
}

// endedProcessesField renders the ended processes as the envelope's list of {pid, role}, empty when none.
func endedProcessesField(ended []runproc.Ended) []map[string]any {
	list := make([]map[string]any, len(ended))
	for i, process := range ended {
		list[i] = map[string]any{"pid": process.PID, "role": process.Role}
	}
	return list
}

func (c *reedCLI) downCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "down",
		Short:       "kill this worktree's reed session and clear its strand state",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `down kills this worktree's tmux session and deletes its persisted
strand state. Sibling worktrees sharing the hub's server are untouched;
when this was the server's last session, the now-empty server is shut down
too (down waits until the server process has actually exited). When down
ends the hub's server it also asks the watchdog daemon to stop and waits up
to ten seconds for the daemon to leave, warning and still succeeding on
timeout. down is idempotent: calling it again with no session up still
succeeds.

In a task pair, down first ends the pair's registered processes, its loom
driver, step loop and batten among them, and lists each {pid, role} in
ended_processes. It reads local state only and makes no network call. It does
so when a pause covers the pair, when its board entry reads done, when it
finished its Finalize and batten is no longer running, when the run is not
running, or when it is parked at a dependency wait row. Parked is read from the
committed park mark, and then no batten process, Go driver, step loop or
unparked loom driver of the pair may be live. A run that is running and not
paused is refused with the way forward "lym tender pause <slug>", then "lym
reed down" again, and its session is left alone. The prime is no pair and is
brought down as before.

When this worktree's state was recorded against a DIFFERENT session that is
still running on the hub's server — after the worktree directory was renamed,
or a .lym directory was copied here from another worktree — down does not kill
that session (it may be a sibling worktree's live work) but reports it as
"abandonedSession", because deleting the state file removes the only record
naming it. Tear it down by hand if it is not one you need.

Example:
  lym reed down`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			out := cmd.OutOrStdout()

			report, err := c.down(cmd.Context())
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}

			payload := map[string]any{"session": report.Session, "ended_processes": endedProcessesField(report.Ended)}
			// The key appears only when there is an abandoned session, so the ordinary teardown envelope stays unchanged.
			// Its presence alone tells the caller that a session was abandoned.
			if report.AbandonedSession != "" {
				payload["abandonedSession"] = report.AbandonedSession
			}
			clihelp.SetExit(cmd.Context(), output.Ok(out, payload))
			return nil
		},
	}
}
