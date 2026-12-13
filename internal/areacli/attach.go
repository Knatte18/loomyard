// attach.go attaches the operator's terminal to a session of an area hub.
// It holds the waiting side outside the area and the hidden verb that restricts itself and becomes the tmux client.

package areacli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Knatte18/tenter/tenter"
	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// The names of the hidden attach client verb and of the flags it alone takes.
const (
	attachClientVerb = "attach-client"
	worktreeFlag     = "worktree"
	socketFlag       = "socket"
	sessionFlag      = "session"
	tmuxFlag         = "tmux"
	stateDirFlag     = "state-dir"
)

// legacyTIOCSTIPath is the file that holds the kernel's `dev.tty.legacy_tiocsti` setting.
const legacyTIOCSTIPath = "/proc/sys/dev/tty/legacy_tiocsti"

// attachClientRole names the attach client among the processes an attach ends itself.
const attachClientRole = "attach client"

// unstoppedScopeWayForward is the way past an attach scope the attach could not stop.
const unstoppedScopeWayForward = "way forward: run `lym area stop` from a desktop terminal whose session reaches the user bus"

// attachTarget is what the attach client is told, since its environment places nothing.
type attachTarget struct {
	hubPath  string
	worktree string
	// socket is the file name of the area's tmux socket, which the supervisor's answer places in a directory.
	socket   string
	session  string
	tmux     string
	stateDir string
}

// Attach attaches the terminal of this process to the session of the worktree that holds canonicalCwd.
// The worktree lies in the area hub at hubPath.
// It answers the tmux client's exit code once the client's scope holds no process.
// It runs outside the area and reads no config or state of the hub.
// The area's supervisor boots the server, the session and the watchdog when they are missing.
// The client runs as a child under the area's restriction, with an environment built from an allow list.
// An error says why no client ran, or why the supervisor did not see the client's end; it names the way forward.
func Attach(hubPath, canonicalCwd string) (exitCode int, err error) {
	worktree, err := worktreeHolding(hubPath, canonicalCwd)
	if err != nil {
		return 1, err
	}
	p, err := placesOf(hubPath)
	if err != nil {
		return 1, err
	}
	file, err := loadAreaFile(p)
	if err != nil {
		return 1, err
	}
	if err := checkTerminalInput(); err != nil {
		return 1, err
	}
	tmux, err := areaTmux(file)
	if err != nil {
		return 1, err
	}
	client, err := areaengine.Dial(p.stateDir)
	if err != nil {
		return 1, err
	}
	if err := askBoot(client, worktree); err != nil {
		return 1, err
	}
	cmd, err := startAttachClient(attachTarget{
		hubPath:  hubPath,
		worktree: worktree,
		socket:   p.hubKey,
		session:  reedengine.SessionName(worktree),
		tmux:     tmux,
		stateDir: p.stateDir,
	})
	if err != nil {
		return 1, err
	}
	return awaitAttachClient(p, cmd)
}

// worktreeHolding answers the directory directly under the hub root at hubPath that holds canonicalCwd.
func worktreeHolding(hubPath, canonicalCwd string) (string, error) {
	relative, err := filepath.Rel(hubPath, canonicalCwd)
	name, _, _ := strings.Cut(filepath.ToSlash(relative), "/")
	if err != nil || name == "." || name == ".." {
		return "", fmt.Errorf("area: %s lies in no worktree of the hub %s; way forward: run it from a worktree directly under the hub root", canonicalCwd, hubPath)
	}
	return filepath.Join(hubPath, name), nil
}

// checkTerminalInput refuses a kernel that lets a process type into its controlling terminal.
func checkTerminalInput() error {
	data, err := os.ReadFile(legacyTIOCSTIPath)
	if err != nil {
		logger.Warn("area: the terminal input setting is not read", "path", legacyTIOCSTIPath, "err", err)
	}
	return areaengine.CheckLegacyTIOCSTI(strings.TrimSpace(string(data)))
}

// startAttachClient starts the hidden attach client of target on this process's terminal.
func startAttachClient(target attachTarget) (*exec.Cmd, error) {
	binary, err := selfexec.LymBinary()
	if err != nil {
		return nil, fmt.Errorf("area: find the running lym binary: %w", err)
	}
	cmd := exec.Command(binary, groupName, attachClientVerb,
		"--"+hubFlag, target.hubPath, "--"+worktreeFlag, target.worktree, "--"+socketFlag, target.socket,
		"--"+sessionFlag, target.session, "--"+tmuxFlag, target.tmux, "--"+stateDirFlag, target.stateDir)
	cmd.Dir = string(filepath.Separator)
	// A nil environment would hand the child this process's own.
	cmd.Env = append([]string{}, areaengine.ClientEnv(os.Environ())...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	logger.Info("area: start the attach client", "argv", cmd.Args)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("area: start the attach client %s: %w", binary, err)
	}
	return cmd, nil
}

// awaitAttachClient waits until the supervisor says the client of cmd has exited and its scope is ended.
// It answers the client's exit code.
// A supervisor that gives no such answer leaves the end to this process, which ends the scope before it returns.
func awaitAttachClient(p places, cmd *exec.Cmd) (int, error) {
	pid := cmd.Process.Pid
	// The child stays unreaped until the supervisor answers, so the supervisor can name it by its pid.
	startTime, _ := proc.StartTime(pid)
	waitErr := askAttachEnd(p.stateDir, pid)
	if waitErr == nil {
		return exitCodeOf(cmd.Wait())
	}
	unit := areaengine.AttachScopeName(p.hubKey, pid)
	logger.Warn("area: the supervisor did not see the attach client end, so this process ends its scope", "pid", pid, "scope", unit, "err", waitErr)
	if err := endAttachClient(unit, pid, startTime); err != nil {
		return 1, fmt.Errorf("area: the attach scope %s is not ended: %w; %s", unit, errors.Join(waitErr, err), unstoppedScopeWayForward)
	}
	logger.Info("area: the attach client ended", "pid", pid, "result", cmd.Wait())
	return 1, waitErr
}

// askAttachEnd asks the supervisor recorded in stateDir to answer once the attach client pid has ended.
func askAttachEnd(stateDir string, pid int) error {
	client, err := areaengine.Dial(stateDir)
	if err != nil {
		return err
	}
	defer client.Close()
	answer, err := client.Call(areaengine.Request{
		Verb: areaengine.VerbAttachScope, Action: areaengine.AttachWait, PID: pid, Timeout: areaengine.NoDeadline,
	})
	if err != nil {
		return err
	}
	if !answer.OK {
		return errors.New(answer.Refusal)
	}
	return nil
}

// endAttachClient stops the attach scope unit and waits until it holds no process.
// It also ends the client, whose pid and start time it is told, in case it never entered the scope.
// A scope that cannot be stopped has each process found in it ended, and the stop's failure is returned.
func endAttachClient(unit string, pid int, startTime string) error {
	stopErr := proc.StopScope(unit)
	if stopErr == nil {
		stopErr = areaengine.HostProc().AwaitEmptyScope(unit)
	}
	failures := []error{stopErr}
	_, err := runproc.EndProcess(pid, startTime, attachClientRole)
	failures = append(failures, err)
	if stopErr != nil {
		members, err := areaengine.HostProc().ScopeMembers(unit)
		failures = append(failures, err)
		for _, member := range members {
			if memberStart, running := proc.StartTime(member); running {
				_, err := runproc.EndProcess(member, memberStart, attachClientRole)
				failures = append(failures, err)
			}
		}
	}
	return errors.Join(failures...)
}

// exitCodeOf answers the exit code of a child from the result of waiting on it.
// A child a signal ended answers 1.
func exitCodeOf(waitErr error) (int, error) {
	var exit *exec.ExitError
	switch {
	case waitErr == nil:
		return 0, nil
	case errors.As(waitErr, &exit):
		if code := exit.ExitCode(); code > 0 {
			return code, nil
		}
		return 1, nil
	default:
		return 1, fmt.Errorf("area: wait for the child process: %w", waitErr)
	}
}

// attachClientCmd returns the hidden `lym area attach-client`.
func attachClientCmd() *cobra.Command {
	var target attachTarget
	var cmd *cobra.Command
	cmd = verb(&cobra.Command{
		Use:   attachClientVerb,
		Short: "become the tmux client of a session inside an area",
		Long: `Moves itself into an attach scope its supervisor makes, restricts itself to the
rules the supervisor answers and becomes the tmux client of the session.
` + "`lym reed attach`" + ` starts it on its own terminal. A refusal is written to stderr, and no client runs.`,
		Args: cobra.NoArgs,
	}, clihelp.AudienceInternal, func(_ context.Context, _ io.Writer, _ []string) int {
		if tenting.Inside() {
			err := shuttleengine.NoBrokerRequest("lym area " + attachClientVerb + " becomes a tmux client")
			fmt.Fprintln(cmd.ErrOrStderr(), err)
			return 1
		}
		err := becomeAttachClient(target)
		logger.Error("area: no attach client runs", "err", err)
		fmt.Fprintln(cmd.ErrOrStderr(), err)
		return 1
	})
	flags := []struct {
		name  string
		value *string
		usage string
	}{
		{hubFlag, &target.hubPath, "the hub's canonical root directory"},
		{worktreeFlag, &target.worktree, "the worktree directly under the hub root"},
		{socketFlag, &target.socket, "the file name of the area's tmux socket, in the directory the supervisor names"},
		{sessionFlag, &target.session, "the session to attach to"},
		{tmuxFlag, &target.tmux, "the tmux binary"},
		{stateDirFlag, &target.stateDir, "the area state directory"},
	}
	for _, flag := range flags {
		cmd.Flags().StringVar(flag.value, flag.name, "", flag.usage)
		_ = cmd.MarkFlagRequired(flag.name)
	}
	return cmd
}

// becomeAttachClient replaces this process with the tmux client of target, under the area's restriction.
// It returns only when no client runs, with the reason.
// The order is the launcher's: the scope, the restriction, and only then tmux, its floor check included.
func becomeAttachClient(target attachTarget) error {
	answer, err := enterAttachScope(target.stateDir)
	if err != nil {
		return err
	}
	if err := tenter.Restrict(answer.Rules); err != nil {
		return fmt.Errorf("area: the attach client cannot restrict itself: %w", err)
	}
	relative, err := filepath.Rel(target.hubPath, target.worktree)
	if err != nil {
		return fmt.Errorf("area: name the worktree %s under the hub: %w", target.worktree, err)
	}
	if err := areaengine.ChdirBeneath(target.hubPath, relative); err != nil {
		return err
	}
	if err := reedengine.CheckTmuxFloor(target.tmux); err != nil {
		return err
	}
	socket := filepath.Join(answer.TmuxSocketDir, target.socket)
	argv := []string{target.tmux, "-S", socket, "attach-session", "-t", "=" + target.session}
	logger.Info("area: exec the tmux client", "argv", argv)
	if err := execProgram(argv, areaengine.ClientEnv(os.Environ())); err != nil {
		return fmt.Errorf("area: run %s: %w", target.tmux, err)
	}
	return nil
}

// enterAttachScope asks the supervisor recorded in stateDir to move this process into an attach scope.
func enterAttachScope(stateDir string) (areaengine.Answer, error) {
	client, err := areaengine.Dial(stateDir)
	if err != nil {
		return areaengine.Answer{}, err
	}
	defer client.Close()
	answer, err := client.Call(areaengine.Request{Verb: areaengine.VerbAttachScope, Action: areaengine.AttachEnter})
	if err != nil {
		return areaengine.Answer{}, err
	}
	if !answer.OK {
		return areaengine.Answer{}, errors.New(answer.Refusal)
	}
	return answer, nil
}
