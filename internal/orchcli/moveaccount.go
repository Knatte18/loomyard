// moveaccount.go implements the hidden `move-account` orch verb and its detached start.
// The orch's relaunch then outlives the process that asked for it, which may be the orch itself.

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
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/spf13/cobra"
)

// afterPIDFlag names the process the move waits to exit before it relaunches anything.
const afterPIDFlag = "after-pid"

// onFailedCheckFlag limits the move to an orch that fails its account check or whose last move never launched.
const onFailedCheckFlag = "on-failed-check"

// moveAccountWaitCap bounds the move's wait for the process that started it to exit.
const moveAccountWaitCap = 30 * time.Second

// moveAccountWaitTick is how often the move reads whether that process is gone.
const moveAccountWaitTick = 200 * time.Millisecond

// actionNotRunning is the move's report action when no live orch strand is listed, so nothing was relaunched.
const actionNotRunning = "not-running"

// StartAccountMove starts `<lym> orch move-account` detached in the worktree at location.
// The child waits for the process afterPID to exit.
// It then relaunches the orch with a resume when its setting resolves to another account than it runs on.
// The orch is moved only when the process afterPID exits within the child's wait.
// The child's output is appended to the orch's watch log.
// StartAccountMove returns once the child has started.
// It is a no-op under go test, since the running binary there is the test binary.
func StartAccountMove(location *lymcwd.Location, afterPID int) error {
	return startAccountMove(location, afterPID, false)
}

// startAccountMove starts `<lym> orch move-account` detached in the worktree at location.
// The child's output is appended to the orch's watch log.
// The child waits for the process afterPID to exit before it reads the orch.
// With onFailedCheck it relaunches only an orch that fails its account check or whose last move never launched.
// It is a no-op under `go test`, since the running binary there is the test binary.
func startAccountMove(location *lymcwd.Location, afterPID int, onFailedCheck bool) error {
	if testing.Testing() {
		return nil
	}
	paths := orchPaths(location)
	if err := os.MkdirAll(paths.Dir, 0o755); err != nil {
		return fmt.Errorf("orch: create %s: %w", paths.Dir, err)
	}
	args := []string{"orch", "move-account", "--" + afterPIDFlag, strconv.Itoa(afterPID)}
	if onFailedCheck {
		args = append(args, "--"+onFailedCheckFlag)
	}
	pid, err := startDetached(location.AnchorPath(), paths.WatchLogPath, args...)
	if err != nil {
		return fmt.Errorf("orch: start the orch's move to its account: %w", err)
	}
	logger.Info("orch: spawned the detached move of the orch to its account", "pid", pid, "onFailedCheck", onFailedCheck, "log", paths.WatchLogPath)
	return nil
}

// moveAccountCmd builds the hidden `move-account` subcommand, which is launched detached.
func (c *orchCLI) moveAccountCmd() *cobra.Command {
	var afterPID int
	var onFailedCheck bool
	cmd := &cobra.Command{
		Use:         "move-account",
		Short:       "relaunch the orch with a resume on the account its setting resolves to now",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `Can be used to have a running orch take up a changed account setting and keep its session.

It waits for the --after-pid process to exit, then relaunches the live orch with a
resume on the account its beam.account resolves to now, carrying the transcript there.
An orch already on that account, or with no live strand, is left alone, and so is one
whose --after-pid process still runs after the wait.
With --on-failed-check only an orch whose account
fails the check against its setting, or whose last move no launch followed, is
relaunched. lym claude account set starts it detached, and so does lym beam start run inside the orch's own pane.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			awaitExit(afterPID, c.sleep)
			// Removing the orch's strand reaps every process below its pane, this move included while its starter runs.
			if afterPID > 0 && proc.IsRunning(afterPID) {
				clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("orch: the orch was not moved: the process %d that started the move still runs; run `lym beam start` again once it has ended, from outside the orch's pane", afterPID)))
				return nil
			}
			report, err := c.moveAccount(!onFailedCheck)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			clihelp.SetExit(cmd.Context(), output.Ok(out, map[string]any{"action": report.Action, "strand": report.Strand, "warnings": report.Warnings}))
			return nil
		},
	}
	cmd.Flags().IntVar(&afterPID, afterPIDFlag, 0, "the process to wait for before relaunching, the verb that started the move")
	cmd.Flags().BoolVar(&onFailedCheck, onFailedCheckFlag, false, "relaunch only an orch whose account fails the check against its setting, or whose last move no launch followed")
	return cmd
}

// awaitExit waits until the process pid is gone, for at most the move's wait cap; a pid of 0 waits for nothing.
func awaitExit(pid int, sleep func(time.Duration)) {
	for waited := time.Duration(0); pid > 0 && waited < moveAccountWaitCap && proc.IsRunning(pid); waited += moveAccountWaitTick {
		sleep(moveAccountWaitTick)
	}
}

// moveAccount relaunches the live orch with a resume on the account its setting resolves to now.
// With always it relaunches whenever the setting resolves to another account;
// without it, only when the orch's account fails the check against the setting, or no launch followed its last move.
// It holds start.lock while it does.
// An orch on that account already is left alone.
// An orch with no live strand is left to its next bring-up.
func (c *orchCLI) moveAccount(always bool) (BeamUpReport, error) {
	report := BeamUpReport{Worktree: c.location.WorktreeName}
	if err := os.MkdirAll(c.paths.Dir, 0o755); err != nil {
		return report, fmt.Errorf("orch: create %s: %w", c.paths.Dir, err)
	}
	startLock, err := lock.AcquireWriteLock(c.paths.StartLockPath)
	if err != nil {
		return report, err
	}
	// The session's start may wait for a pause to lift or for room on an account.
	startLock.MarkLasting()
	defer func() { _ = startLock.Release() }()
	if err := c.refuseUnderStop(); err != nil {
		return report, err
	}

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
	source, err := c.renewOrchAccount(strand, always, &report)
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

// checkOrchAccount checks the account of the live orch strand, relaunching the orch when the check fails.
// A call from inside the strand's own pane checks nothing itself:
// removing the strand would end the calling process before the new orch launched, leaving no orch.
// It starts a detached move instead, which waits for this process to exit, then checks and relaunches,
// and it adds a warning to report that says so.
// The orch is moved only when this process exits within the move's wait, as the warning says.
// A move that does not start adds a warning naming the way forward, and the orch runs on.
// It returns the prompt source of a relaunch made here, empty when it relaunched nothing.
func (c *orchCLI) checkOrchAccount(strand reedengine.StrandStatus, report *BeamUpReport) (string, error) {
	if c.callerInPane == nil || !c.callerInPane(strand.PanePID) {
		return c.renewOrchAccount(strand, false, report)
	}
	if err := c.startAccountCheck(); err != nil {
		report.Warnings = append(report.Warnings, fmt.Sprintf("the orch's account was not checked against its setting: this command runs in the orch's own pane, and the detached check did not start (%v); way forward: run `lym beam start` from a terminal outside the orch's pane", err))
		return "", nil
	}
	report.Warnings = append(report.Warnings, "this command runs in the orch's own pane, so the orch's account is checked once it exits, by a detached process that relaunches the orch when the check fails; the check is dropped when this command still runs after the process's wait of 30s, so run `lym beam start` again from outside the orch's pane then; the outcome is in the orch's watch log")
	return "", nil
}
