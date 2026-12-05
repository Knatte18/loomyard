// moveaccount.go implements the hidden `move-account` orch verb and its detached start.
// A change of the account setting of the prime or a beam starts it.
// So does a bring-up run inside the orch's own pane that checks the orch's account.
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

// onFailedCheckFlag makes the move relaunch only an orch whose account fails the check against its setting.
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
// A process afterPID that still runs after the wait leaves the orch unmoved, with the reason in the log.
// The child's output is appended to the orch's watch log.
// StartAccountMove returns once the child has started.
// It is a no-op under go test, since the running binary there is the test binary.
func StartAccountMove(location *lymcwd.Location, afterPID int) error {
	return startAccountMove(location, afterPID, false)
}

// startAccountMove starts `<lym> orch move-account` detached in the worktree at location.
// The child's output is appended to the orch's watch log.
// The child waits for the process afterPID to exit before it reads the orch.
// With onFailedCheck it relaunches only an orch whose account fails the check against its setting.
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

// moveAccountCmd builds the hidden `move-account` subcommand, which startAccountMove launches detached.
func (c *orchCLI) moveAccountCmd() *cobra.Command {
	var afterPID int
	var onFailedCheck bool
	cmd := &cobra.Command{
		Use:         "move-account",
		Short:       "relaunch the orch with a resume on the account its setting resolves to now",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `move-account waits for the --after-pid process to exit, then relaunches the live
orch strand with a resume on the account the orch's beam.account resolves to now,
carrying the session's transcript there. An orch already on that account, or with
no live strand, is left alone, and so is an orch when the --after-pid process still
runs after the wait, since removing the orch's strand from inside that process would
end it before the relaunch. With --on-failed-check only an orch whose account
fails the check against its setting is relaunched. lym claude account set starts
it detached, and so does lym beam start run inside the orch's own pane.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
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
	cmd.Flags().BoolVar(&onFailedCheck, onFailedCheckFlag, false, "relaunch only an orch whose account fails the check against its setting")
	return cmd
}

// awaitExit waits until the process pid is gone, for at most moveAccountWaitCap; a pid of 0 waits for nothing.
func awaitExit(pid int, sleep func(time.Duration)) {
	for waited := time.Duration(0); pid > 0 && waited < moveAccountWaitCap && proc.IsRunning(pid); waited += moveAccountWaitTick {
		sleep(moveAccountWaitTick)
	}
}

// moveAccount relaunches the live orch with a resume on the account its setting resolves to now.
// With always it relaunches whenever the setting resolves to another account;
// without it, only when the orch's account fails the check against the setting.
// It holds start.lock while it does.
// An orch on that account already is left alone.
// An orch with no live strand is left to its next bring-up.
// That bring-up checks the run of the strand the orch state records, when still listed, before it resumes it;
// with no strand listed it resumes on the recorded account, and the bring-up after it checks it.
// A renewal that fails is an error.
func (c *orchCLI) moveAccount(always bool) (BeamUpReport, error) {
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

// checkOrchAccount checks the account of the live orch strand for a bring-up, relaunching the orch when the check fails.
// A bring-up that runs inside the strand's own pane checks nothing itself:
// removing the strand would end the bring-up before the new orch launched, leaving no orch.
// It starts a detached move instead, which waits for this process to exit, then checks and relaunches,
// and it adds a warning to report that says so.
// A process still running after the move's wait leaves the orch unmoved, which the warning names.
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
