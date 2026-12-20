// remotecontrol.go holds remote control for the orch and for every agent reed's RC button serves.
// It forms the session name a launch of the orch passes,
// and it marks the launched pane for the button once the session records its remote control connecting.
// It also holds the verb `rc-on`, which a click on the RC button runs and an agent runs for a strand it names.

package orchcli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchroute"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

const (
	// remoteControlOnVerb is the name of the verb a click on reed's RC button runs.
	remoteControlOnVerb = reedengine.RemoteControlOnVerb
	// remoteControlProgram is the program name the remote-control command is signed with when no strand signs it.
	remoteControlProgram = "REMOTECONTROL"
	// remoteControlWaitDefault bounds how long `rc-on --strand` waits for another strand to take the command.
	remoteControlWaitDefault = 3 * time.Minute
	// remoteControlQueued is the outcome `rc-on --strand` reports for a command not yet typed.
	remoteControlQueued = "queued"
	// ancestryPlatform is the GOOS on which a process is placed in a pane by its process ancestry;
	// elsewhere creel places it by environment.
	ancestryPlatform = "linux"
)

// orchEngine is the engine the orch session runs on, whatever shuttle.engine is:
// the orch role is worded for it.
const orchEngine = "claude"

// orchModelChoice returns the engine, model and effort the orch session runs on.
func (c *orchCLI) orchModelChoice() shuttleengine.ModelChoice {
	return shuttleengine.ModelChoice{Engine: orchEngine, Model: c.cfg.Model, Effort: c.cfg.Effort}
}

// orchHasRemoteControl reports whether the engine the orch session runs on has the provider's remote control.
func (c *orchCLI) orchHasRemoteControl() bool {
	engine, err := c.engines.Lookup(c.orchModelChoice().Engine)
	if err != nil {
		return false
	}
	_, ok := engine.(shuttleengine.RemoteController)
	return ok
}

// remoteControlSessionName returns the remote session's name of the strand strandName on this machine.
// It fills orch.remote_control_name.
func (c *orchCLI) remoteControlSessionName(strandName string) (string, error) {
	parsed, err := agentname.Parse(strandName)
	if err != nil {
		return "", fmt.Errorf("orch: the strand name %q does not parse: %w", strandName, err)
	}
	machine, err := c.machineName()
	if err != nil {
		return "", fmt.Errorf("orch: read this machine's name for the remote session's name: %w", err)
	}
	return c.cfg.RemoteControlSessionName(machine, parsed), nil
}

// launchRemoteControlName returns the remote session name a launch of the orch strand passes.
// The name is empty when orch.yaml switches remote control off or the orch's engine has none.
// The strand is listed when hasStrand holds; otherwise it takes the fixed name of this worktree's orch.
// A name that cannot be formed is logged at Warn and the session launches without remote control,
// so the switch never stops a bring-up.
func (c *orchCLI) launchRemoteControlName(listed reedengine.StrandStatus, hasStrand bool) string {
	facts := remoteStrandFacts{enabled: c.cfg.RemoteControl && c.orchHasRemoteControl(), listed: hasStrand, listedName: listed.Name}
	if facts.enabled && !facts.listed {
		facts.fixedName, facts.fixedErr = orchroute.FixedStrandName(c.location)
	}
	strandName, ok := remoteControlStrand(facts)
	if !ok {
		if facts.fixedErr != nil {
			logger.Warn("orch: launching the orch session without remote control, since its strand name is unknown", "err", facts.fixedErr)
		}
		return ""
	}
	name, err := c.remoteControlSessionName(strandName)
	if err != nil {
		logger.Warn("orch: launching the orch session without remote control", "err", err)
		return ""
	}
	return name
}

// launchRemoteControlCheckpoint returns how far the orch session sessionID's record reaches before a launch resumes it.
// A launch without remote control, or one with no session to resume, starts from zero.
// read is false when the record cannot be read; the launch then leaves its pane unmarked, logged at Warn.
func (c *orchCLI) launchRemoteControlCheckpoint(sessionID, remoteControlName string) (checkpoint int64, read bool) {
	if remoteControlName == "" || sessionID == "" {
		return 0, true
	}
	checkpoint, err := c.remoteControlCheckpoint(sessionID)
	if err != nil {
		logger.Warn("orch: could not read where the orch session's record ends, so the RC button stays dim after the launch", "sessionID", sessionID, "err", err)
		return 0, false
	}
	return checkpoint, true
}

// markLaunchedRemoteControl marks the pane of the strand started, which a launch asked to start with remote control on.
// It marks only once the session records its remote control connecting, so reed's RC button shows the orch lit only then.
// The record counts past checkpoint when started resumed the session resumed, and whole when it started another session.
// A connection the provider refuses, such as by an organization's policy, leaves the pane unmarked and the button dim.
// A failed read or mark is logged at Warn and never fails the caller, since the mark is display only.
func (c *orchCLI) markLaunchedRemoteControl(started startedSession, resumed string, checkpoint int64) {
	if c.markRemoteControl == nil {
		return
	}
	if started.SessionID != resumed {
		checkpoint = 0
	}
	connected, err := c.awaitRemoteControl(started.SessionID, checkpoint)
	if err != nil {
		logger.Warn("orch: could not read whether the orch session's remote control connected, so the RC button stays dim", "strandGUID", started.GUID, "err", err)
		return
	}
	if !connected {
		logger.Info("orch: the orch session recorded no remote-control connection, so the RC button stays dim", "strandGUID", started.GUID, "sessionID", started.SessionID)
		return
	}
	if err := c.markRemoteControl(started.GUID); err != nil {
		logger.Warn("orch: could not mark the orch pane's remote control for the RC button", "strandGUID", started.GUID, "err", err)
	}
}

// alreadyOnError is the refusal of a strand whose pane already carries the RC mark.
func alreadyOnError(strandName, retry string) error {
	return fmt.Errorf("orch: remote control is already on for %s, so nothing was sent; way forward: when you turned it off inside Claude Code, type `/remote-control` by hand in the agent's pane, then %s", strandName, retry)
}

// turnOnRemoteControl queues the remote-control command into the agent pane runs, through creel.
// The name is the one orch.remote_control_name forms for the agent, whatever orch.remote_control says.
// It marks nothing: creel marks the pane once the session records its remote control connecting.
// It refuses a pane that runs no agent, a pane whose mark already reads on and an agent whose command is still pending.
// Each sends nothing.
// An agent whose engine has no remote control gets nothing typed.
func (c *orchCLI) turnOnRemoteControl(pane reedengine.AgentPane) (map[string]any, error) {
	if pane.StrandName == "" {
		return nil, errors.New("orch: the active pane runs no agent; way forward: select an agent's pane and click RC again")
	}
	if pane.RemoteControlOn {
		return nil, alreadyOnError(pane.StrandName, "click RC again")
	}
	name, err := c.remoteControlSessionName(pane.StrandName)
	if err != nil {
		return nil, err
	}
	pending, err := c.pendingRemoteControl("", pane.StrandName)
	if err != nil {
		return nil, fmt.Errorf("orch: read the queued commands of %s: %w; way forward: repair what the error names and click RC again", pane.StrandName, err)
	}
	if pending != 0 {
		return nil, fmt.Errorf("orch: a remote-control command for %s is still pending, so nothing was sent; way forward: `lym creel log --id %d` shows its outcome", pane.StrandName, pending)
	}
	if _, err := c.injectRemoteControl("", pane.StrandName, name); err != nil {
		return nil, fmt.Errorf("orch: queue the remote-control command for %s: %w; way forward: repair what the error names and click RC again", pane.StrandName, err)
	}
	return map[string]any{"strand": pane.StrandName, "remote_control_name": name}, nil
}

// turnOnRemoteControlForStrand turns on remote control for the strand strandName of any hub on this machine.
// An orch may name any strand; any other strand may name itself alone.
// A process in no strand's pane is refused.
// So is a strand of another hub than the caller's, unless that hub trusts the caller's.
// The command is signed as the program, or as the calling strand when that strand is no orch.
// A caller that names itself gets the command queued for its next idle, since its own turn runs the verb;
// any other caller waits up to timeout for the strand to take it and reports whether it connected.
func (c *orchCLI) turnOnRemoteControlForStrand(strandName string, timeout time.Duration) (map[string]any, error) {
	parsed, err := agentname.Parse(strandName)
	if err != nil {
		return nil, fmt.Errorf("orch: the strand name %q does not parse: %w; way forward: name the strand in full, as `lym reed list` shows it", strandName, err)
	}
	caller, unreadable := c.callerStrand()
	if unreadable != "" {
		return nil, fmt.Errorf("orch: this runs in no known strand pane and %s, so it cannot be told from a strand's process; way forward: wait until it is known or that strand ends, then run the verb again", unreadable)
	}
	if caller == "" {
		return nil, fmt.Errorf("orch: this runs in no strand's pane, so it may not turn on remote control for %s; way forward: run it from an orch's pane, or from that strand's own pane", strandName)
	}
	signer := ""
	if !creelengine.IsOrchStrand(caller) {
		if caller != strandName {
			return nil, fmt.Errorf("orch: %s may turn on remote control only for itself, not for %s; way forward: ask your orch with `lym creel post --parent`", caller, strandName)
		}
		signer = caller
	}
	from, err := agentname.Parse(caller)
	if err != nil {
		return nil, fmt.Errorf("orch: the calling strand's name %q does not parse: %w", caller, err)
	}
	if from.Shortname != parsed.Shortname {
		// Authority across hubs goes to the exact orch name alone, never to a numbered orch.
		if from.Role != agentname.RoleOrch {
			return nil, fmt.Errorf("orch: only the strand whose role is %s acts on another hub, not %s; way forward: run this from that orch's pane", agentname.RoleOrch, caller)
		}
		trusted, repository, err := c.hubTrusts(parsed.Shortname, from.Shortname)
		if err != nil {
			return nil, fmt.Errorf("orch: tell whether the hub of %s trusts the hub of %s: %w; way forward: repair what the error names and run this again", strandName, caller, err)
		}
		if !trusted {
			return nil, fmt.Errorf("orch: the hub of %s does not trust the repository %s, so nothing was sent; way forward: on Linux, add %s to creel.trusted_hubs of that hub", strandName, repository, repository)
		}
	}
	hub, err := c.hubOf(parsed.Shortname)
	if err != nil {
		return nil, fmt.Errorf("orch: reach the hub of %s: %w", strandName, err)
	}
	return hub.queueRemoteControl(strandName, signer, caller == strandName, timeout)
}

// queueRemoteControl queues the remote-control command for strandName in this receiver's hub, signed as signer.
// An empty signer signs as the program.
// It refuses a strand no pane runs and a strand whose pane already carries the RC mark; both send nothing.
// With self, a marked pane is no refusal but reports the strand connected.
// A command to the strand that has no outcome yet is reported queued, and no second one is sent.
// With self it returns once the command is queued.
// Otherwise it waits up to timeout for the command's outcome.
// It then reads whether the strand's pane carries the mark, which creel sets once the session records its connection.
// A strand still busy at the timeout reports the command queued.
func (c *orchCLI) queueRemoteControl(strandName, signer string, self bool, timeout time.Duration) (map[string]any, error) {
	running, marked, err := c.strandRemoteControl(strandName)
	if err != nil {
		return nil, err
	}
	if !running {
		return nil, fmt.Errorf("orch: no pane runs %s, so nothing was sent; way forward: `lym reed list` in its worktree names the strands it runs; name a running one", strandName)
	}
	if marked && !self {
		return nil, alreadyOnError(strandName, "run this again")
	}
	name, err := c.remoteControlSessionName(strandName)
	if err != nil {
		return nil, err
	}
	if marked {
		return map[string]any{"strand": strandName, "remote_control_name": name, "connected": true}, nil
	}
	pending, err := c.pendingRemoteControl(signer, strandName)
	if err != nil {
		return nil, fmt.Errorf("orch: read the queued commands of %s: %w; way forward: repair what the error names and run this again", strandName, err)
	}
	if pending != 0 {
		return map[string]any{
			"strand": strandName, "remote_control_name": name, "inject": pending, "outcome": remoteControlQueued,
			"note": fmt.Sprintf("an earlier remote-control command is still pending, so no second one was sent; `lym creel log --id %d` shows its outcome", pending),
		}, nil
	}
	id, err := c.injectRemoteControl(signer, strandName, name)
	if err != nil {
		return nil, fmt.Errorf("orch: queue the remote-control command for %s: %w; way forward: repair what the error names and run this again", strandName, err)
	}
	fields := map[string]any{"strand": strandName, "remote_control_name": name, "inject": id, "outcome": remoteControlQueued}
	if self {
		fields["note"] = "the command is typed once this turn ends; in a later turn this verb reports connected true once the session connected"
		return fields, nil
	}
	outcome, err := c.awaitInject(signer, id, timeout)
	if errors.Is(err, creelengine.ErrWaitTimeout) {
		fields["note"] = fmt.Sprintf("%s was not idle within %s; the command is typed at its next idle, and `lym creel log --id %d` shows its outcome", strandName, timeout, id)
		return fields, nil
	}
	if err != nil {
		return nil, fmt.Errorf("orch: wait for the remote-control command #%d for %s: %w; way forward: `lym creel log --id %d` shows its outcome", id, strandName, err, id)
	}
	fields["outcome"] = string(outcome)
	if outcome == creelengine.OutcomeExpired {
		return nil, fmt.Errorf("orch: the remote-control command #%d expired before %s was idle; way forward: run this again once it is idle", id, strandName)
	}
	_, connected, err := c.strandRemoteControl(strandName)
	if err != nil {
		return nil, err
	}
	fields["connected"] = connected
	return fields, nil
}

// remoteControlClient returns a creel client of the hub at location that signs as signer.
// An empty signer signs as the program.
func remoteControlClient(location *lymcwd.Location, signer string) (*creelcli.GoClient, error) {
	if signer != "" {
		return creelcli.NewStrandClient(location, signer)
	}
	return creelcli.NewProgramClient(location, remoteControlProgram)
}

// injectRemoteControlCommand queues creel's remote-control command with name into the strand receiver.
// It signs the command as signer, or as the program when signer is empty, and returns the inject's id.
func injectRemoteControlCommand(location *lymcwd.Location, signer, receiver, name string) (int64, error) {
	client, err := remoteControlClient(location, signer)
	if err != nil {
		return 0, err
	}
	return client.InjectCommand(receiver, creelengine.Command{Name: creelengine.CommandRemoteControl, Argument: name}, 0)
}

// awaitRemoteControlCommand waits up to timeout for the outcome of the remote-control command id that signer queued.
func awaitRemoteControlCommand(location *lymcwd.Location, signer string, id int64, timeout time.Duration) (creelengine.OutcomeKind, error) {
	client, err := remoteControlClient(location, signer)
	if err != nil {
		return "", err
	}
	return client.WaitInject(id, timeout)
}

// pendingRemoteControlCommand returns the id of the remote-control command to receiver that has no outcome yet.
// It returns 0 for none, and asks as signer, or as the program when signer is empty.
func pendingRemoteControlCommand(location *lymcwd.Location, signer, receiver string) (int64, error) {
	client, err := remoteControlClient(location, signer)
	if err != nil {
		return 0, err
	}
	return client.PendingCommand(receiver, creelengine.CommandRemoteControl)
}

// callerStrand returns the strand whose pane runs this process, empty when none does.
// It also returns what keeps a process in no known pane from being told from a strand's.
// On Linux the strand comes from the process ancestry, as creel decides a sender.
// It is sought among the strands of the hub at hubPath and of the hub $LYM_STRAND_NAME names.
// Elsewhere it is the strand of the hub at hubPath that $LYM_STRAND_NAME names.
func callerStrand(hubPath string) (strand, unreadable string) {
	claimed := os.Getenv(agentname.StrandNameEnv)
	if runtime.GOOS == ancestryPlatform {
		hubs := []string{hubPath}
		lookupFailure := ""
		if parsed, err := agentname.Parse(claimed); err == nil {
			claimedHub, err := creelcli.HubPathOf(parsed.Shortname)
			if err != nil {
				lookupFailure = fmt.Sprintf("the hub of %s could not be found (%v)", claimed, err)
			} else if claimedHub != hubPath {
				hubs = append(hubs, claimedHub)
			}
		}
		strand, unreadable = paneStrandAmong(os.Getpid(), hubs, creelcli.HubStrands, proc.ParentPID)
		if strand == "" && unreadable == "" {
			unreadable = lookupFailure
		}
		return strand, unreadable
	}
	strands, _ := creelcli.HubStrands(hubPath)
	for _, listed := range strands {
		if claimed != "" && listed.Name == claimed {
			return claimed, ""
		}
	}
	return "", ""
}

// paneStrandAmong returns the strand of any of hubs whose pane runs the process pid.
// With none found it returns what kept the first unreadable hub's strands from being told apart, if any did.
func paneStrandAmong(pid int, hubs []string, hubStrands func(string) ([]creelengine.Strand, error), parentPID func(int) (int, bool)) (strand, unreadable string) {
	for _, hubPath := range hubs {
		strands, err := hubStrands(hubPath)
		pane, failure := creelengine.PaneOf(pid, strands, err, parentPID)
		if pane != nil {
			return pane.Name, ""
		}
		if unreadable == "" {
			unreadable = failure
		}
	}
	return "", unreadable
}

// wireOtherHub wires an orch receiver at the prime worktree of the hub on this machine that recorded shortname.
func wireOtherHub(shortname string) (*orchCLI, error) {
	hubPath, err := creelcli.HubPathOf(shortname)
	if err != nil {
		return nil, err
	}
	named, err := lymcwd.NamedWorktree(hubPath, strings.TrimSuffix(filepath.Base(hubPath), fabriclayout.HubSuffix))
	if err != nil {
		return nil, err
	}
	prime, err := resolvePrime(named)
	if err != nil {
		return nil, fmt.Errorf("orch: resolve the prime worktree of the hub %s: %w", hubPath, err)
	}
	other := &orchCLI{}
	if err := wireCLI(other, prime); err != nil {
		return nil, err
	}
	return other, nil
}

// remoteControlOnCmd returns the `orch rc-on` verb.
func (c *orchCLI) remoteControlOnCmd() *cobra.Command {
	var tmuxPath, socketPath, client, strandName string
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:         remoteControlOnVerb,
		Short:       "turn on Remote Control for an agent, under the name " + orchKeyName("remote_control_name") + " forms",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `rc-on --strand <name> turns on Remote Control for the agent of the strand
<name>, given in full as ` + "`lym reed list`" + ` shows it. It queues creel's
remote-control command into that agent under the name ` + orchKeyName("remote_control_name") + `
forms, whether or not ` + orchKeyName("remote_control") + ` is on, and the pane is marked so the RC
button shows lit once the session records its remote control connecting.

An orch may name any strand of its hub. The orch whose role is exactly orch may
also name a strand of another hub on this machine whose creel.trusted_hubs
lists its repository, on Linux. Any other agent may name only its own strand. A process in no strand's pane, a strand no pane runs,
and another strand whose pane is already marked, refuse and send nothing. A
command still waiting for its outcome is reported queued and not sent again.

An agent that names its own strand gets the command typed once its turn ends,
and a later call reports "connected" true once the session connected.
For any other strand the verb waits up to --timeout for the command to be typed
and reports in "connected" whether the session recorded its remote control
connecting; a connection the provider refuses, such as by an organization's
policy, reports false. A strand still busy at the timeout reports the command
queued. A session whose remote control was turned off inside Claude Code takes
/remote-control typed by hand in its pane.

A click on reed's RC button runs the verb with the hidden --socket, --tmux and
--client flags, from the clicked session's run directory, for the agent of the
clicking client's active pane. It returns once the command is queued, then
redraws the clicking client's status bar, showing the refusal there first when
the click failed.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			out := cmd.OutOrStdout()
			if cmd.Flags().Changed("strand") {
				fields, err := c.turnOnRemoteControlForStrand(strandName, timeout)
				if err != nil {
					clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
					return nil
				}
				clihelp.SetExit(cmd.Context(), output.Ok(out, fields))
				return nil
			}
			var fields map[string]any
			pane, err := reedengine.ClientAgentPane(tmuxPath, socketPath, client)
			if err == nil {
				fields, err = c.turnOnRemoteControl(pane)
			}
			message := ""
			if err != nil {
				message = "lym: " + err.Error()
			}
			reedengine.ShowToggleOutcome(tmuxPath, socketPath, client, message)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			clihelp.SetExit(cmd.Context(), output.Ok(out, fields))
			return nil
		},
	}
	cmd.Flags().StringVar(&strandName, "strand", "", "the full name of the strand to turn Remote Control on for")
	cmd.Flags().DurationVar(&timeout, "timeout", remoteControlWaitDefault, "how long to wait for another strand to take the command")
	cmd.Flags().StringVar(&socketPath, "socket", "", "socket path of the tmux server whose bar was clicked")
	cmd.Flags().StringVar(&tmuxPath, "tmux", "", "path of the tmux binary")
	cmd.Flags().StringVar(&client, "client", "", "the clicking tmux client")
	clickFlags := []string{"socket", "tmux", "client"}
	for _, flag := range clickFlags {
		_ = cmd.Flags().MarkHidden(flag)
	}
	cmd.MarkFlagsRequiredTogether(clickFlags...)
	cmd.MarkFlagsOneRequired("strand", "client")
	cmd.MarkFlagsMutuallyExclusive("strand", "client")
	return cmd
}
