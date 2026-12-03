// moveaccount.go implements the hidden `move-account` orch verb and its detached start.
// A change of the account setting of the prime or a beam starts it,
// so the orch's relaunch outlives the session that changed the setting, which may be the orch itself.

package orchcli

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/spf13/cobra"
)

// afterPIDFlag names the process the move waits to exit before it relaunches anything.
const afterPIDFlag = "after-pid"

// moveAccountWaitCap bounds the move's wait for the process that started it to exit.
const moveAccountWaitCap = 30 * time.Second

// moveAccountWaitTick is how often the move reads whether that process is gone.
const moveAccountWaitTick = 200 * time.Millisecond

// actionNotRunning is the move's report action when no live orch strand is listed, so nothing was relaunched.
const actionNotRunning = "not-running"

// StartAccountMove starts `<lym> orch move-account` detached in the worktree at location.
// The child's output is appended to the orch's watch log.
// The child waits for the process afterPID to exit.
// It then relaunches the orch with a resume when its setting resolves to another account than it runs on.
// StartAccountMove returns once the child has started.
// It is a no-op under `go test`, since the running binary there is the test binary.
func StartAccountMove(location *lymcwd.Location, afterPID int) error {
	if testing.Testing() {
		return nil
	}
	paths := orchPaths(location)
	if err := os.MkdirAll(paths.Dir, 0o755); err != nil {
		return fmt.Errorf("orch: create %s: %w", paths.Dir, err)
	}
	pid, err := startDetached(location.AnchorPath(), paths.WatchLogPath, "orch", "move-account", "--"+afterPIDFlag, strconv.Itoa(afterPID))
	if err != nil {
		return fmt.Errorf("orch: start the orch's move to its new account: %w", err)
	}
	logger.Info("orch: spawned the detached move of the orch to its new account", "pid", pid, "log", paths.WatchLogPath)
	return nil
}

// moveAccountCmd builds the hidden `move-account` subcommand, which StartAccountMove launches detached.
func (c *orchCLI) moveAccountCmd() *cobra.Command {
	var afterPID int
	cmd := &cobra.Command{
		Use:         "move-account",
		Short:       "relaunch the orch with a resume on the account its setting resolves to now",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `move-account waits for the --after-pid process to exit, then relaunches the live
orch strand with a resume on the account the orch's beam.account resolves to now,
carrying the session's transcript there. An orch already on that account, or with
no live strand, is left alone. lym claude account set starts it detached.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			out := cmd.OutOrStdout()
			awaitExit(afterPID, c.sleep)
			report, err := c.moveAccount()
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			clihelp.SetExit(cmd.Context(), output.Ok(out, map[string]any{"action": report.Action, "strand": report.Strand, "warnings": report.Warnings}))
			return nil
		},
	}
	cmd.Flags().IntVar(&afterPID, afterPIDFlag, 0, "the process to wait for before relaunching, the verb that started the move")
	return cmd
}

// awaitExit waits until the process pid is gone, for at most moveAccountWaitCap; a pid of 0 waits for nothing.
func awaitExit(pid int, sleep func(time.Duration)) {
	for waited := time.Duration(0); pid > 0 && waited < moveAccountWaitCap && proc.IsAlive(pid); waited += moveAccountWaitTick {
		sleep(moveAccountWaitTick)
	}
}

// moveAccount relaunches the live orch with a resume on the account its setting resolves to now.
// It holds start.lock while it does.
// An orch on that account already is left alone.
// An orch with no live strand is left to its next bring-up.
// That bring-up checks the run of the strand the orch state records, when still listed, before it resumes it;
// with no strand listed it resumes on the recorded account, and the bring-up after it checks it.
// A renewal that fails is an error.
func (c *orchCLI) moveAccount() (BeamUpReport, error) {
	report := BeamUpReport{Worktree: c.location.WorktreeName}
	if err := os.MkdirAll(c.paths.Dir, 0o755); err != nil {
		return report, fmt.Errorf("orch: create %s: %w", c.paths.Dir, err)
	}
	startLock, err := lock.AcquireWriteLock(c.paths.StartLockPath)
	if err != nil {
		return report, err
	}
	defer func() { _ = startLock.Release() }()

	strands, err := c.strands.Strands()
	if err != nil {
		return report, err
	}
	strand, listed, err := soleOrchStrand(strands)
	if err != nil {
		return report, err
	}
	if !listed || !strand.Live {
		report.Action = actionNotRunning
		return report, nil
	}
	report.Strand = strand.GUID
	source, err := c.renewOrchAccount(strand, true, &report)
	if err != nil {
		return report, err
	}
	if source == "" {
		// With nothing relaunched, a warning can only be the renewal's failure.
		if len(report.Warnings) > 0 {
			return report, fmt.Errorf("orch: the orch was not moved: %s", strings.Join(report.Warnings, "; "))
		}
		report.Action = actionAlreadyRunning
		return report, nil
	}
	if err := c.spawnWatcher(); err != nil {
		return report, err
	}
	report.Action, report.PromptSource = actionRelaunched, source
	return report, nil
}
