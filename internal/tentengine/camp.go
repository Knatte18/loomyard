// camp.go keeps a hub's camp up: it decides whether one must be started, and starts it out of reach of its starter.

package tentengine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

const (
	// upTimeout bounds one `tenter up`, which tries a tent and the proxy before it starts the camp.
	upTimeout = 3 * time.Minute
	// upNeedsYes is the exit code of a `tenter up` that needs a yes to a login and has no terminal to ask in.
	upNeedsYes = 3
	// upLockName and upLogName are the files of a camp's start in the hub's scratch directory.
	upLockName = "up.lock"
	upLogName  = "up.log"
	// scopeUnitPrefix starts the name of the scope a camp runs in; the pid of its start and ".scope" end it.
	scopeUnitPrefix = "lym-tent-camp-"
	// tenterConfigEnv is the variable that names another policy folder to tenter.
	tenterConfigEnv = "TENTER_CONFIG_DIR"
)

// paneEnv are the variables that name the tmux pane a process was started in.
var paneEnv = []string{"TMUX", "TMUX_PANE"}

// upScript waits for a line on its input and then becomes the command its arguments name.
// The end of the input with no line ends it, so a starter that died before it wrote starts nothing.
const upScript = `read -r go || exit 1; exec "$@"`

// EnsureCamp returns nil once the hub's camp runs, and starts the camp when it is missing or has crashed.
// It files the operator's step when tenter needs a yes, and closes that step once the camp runs.
// Every error names its way forward.
func EnsureCamp(ctx context.Context, geometry Geometry) error {
	tenter, err := tenterPath()
	if err != nil {
		return err
	}
	policy, err := policyDir(geometry)
	if err != nil {
		return err
	}
	_, state, err := readCamp(ctx, tenter, geometry.HubPath, policy)
	if err != nil {
		return err
	}
	if state != campRunning {
		if err := startCamp(ctx, geometry, tenter, policy); err != nil {
			return err
		}
	}
	if err := closeYesStep(geometry); err != nil {
		logger.Warn("tentengine: the operator's step for the tents' logins was not closed", "hub", geometry.HubPath, "error", err)
	}
	return nil
}

// startCamp starts the camp of the policy in the folder policy, unless another start brought it up meanwhile.
func startCamp(ctx context.Context, geometry Geometry, tenter, policy string) error {
	if os.Getenv(agentname.TentEnv) != "" {
		return errors.New("the hub's camp does not run, and a process inside a tent starts none; way forward: run the command from a shell outside a tent")
	}
	if err := os.MkdirAll(geometry.ScratchDir, 0o755); err != nil {
		return fmt.Errorf("the camp's scratch directory cannot be made: %w; way forward: fix the cause it names, then try again", err)
	}
	held, err := lock.AcquireWriteLockContext(ctx, filepath.Join(geometry.ScratchDir, upLockName))
	if err != nil {
		return fmt.Errorf("the lock on the camp's start was not taken: %w; way forward: try again", err)
	}
	defer held.Release()
	_, state, err := readCamp(ctx, tenter, geometry.HubPath, policy)
	if err != nil {
		return err
	}
	hub := fabriclayout.CommandPath(geometry.HubPath)
	switch state {
	case campRunning:
		return nil
	case campNone, campCrashed:
	case campStopping:
		return fmt.Errorf("the hub's camp was being stopped and is not gone; way forward: the operator runs `tenter down` in %s, which finishes it", hub)
	default:
		return fmt.Errorf("the hub's camp is %q, which this lym does not know; way forward: the operator updates lym", state)
	}

	logPath := filepath.Join(geometry.ScratchDir, upLogName)
	switch code, err := runUp(ctx, geometry, tenter, policy, logPath); {
	case err != nil:
		return fmt.Errorf("`tenter up %s` did not run to its end: %w; way forward: read %s, then run that command yourself or try again", hub, err, logPath)
	case code == 0:
		return nil
	case code == upNeedsYes:
		refusal := fmt.Errorf("the hub's camp does not start before the operator has agreed to a login its tents use; way forward: the operator runs `%s` in a terminal and answers it", upCommand(geometry))
		if err := fileYesStep(geometry); err != nil {
			logger.Warn("tentengine: the operator's step for the tents' logins was not filed", "hub", geometry.HubPath, "error", err)
		}
		return refusal
	default:
		return fmt.Errorf("the hub's camp did not start: `tenter up %s` ended with exit code %d and said: %s; way forward: the operator does what it says, then runs that command", hub, code, tailOf(logPath))
	}
}

// upCommand returns the command with which the operator starts the hub's camp.
func upCommand(geometry Geometry) string {
	return "tenter up " + fabriclayout.CommandPath(geometry.HubPath)
}

// runUp runs `tenter up` on the folder policy and returns its exit code; what it says goes to the file at logPath.
// The command runs in a session and, where the host has one to give, a scope of its own.
// It has no terminal, so it never asks.
func runUp(ctx context.Context, geometry Geometry, tenter, policy, logPath string) (int, error) {
	said, err := os.Create(logPath)
	if err != nil {
		return 0, err
	}
	defer said.Close()
	bounded, cancel := context.WithTimeout(ctx, upTimeout)
	defer cancel()
	cmd := exec.CommandContext(bounded, "/bin/sh", "-c", upScript, "sh", tenter, "up", policy)
	cmd.Dir = geometry.HubPath
	cmd.Env = campEnv(os.Environ())
	cmd.Stdout, cmd.Stderr = said, said
	proc.Detach(cmd)
	start, err := cmd.StdinPipe()
	if err != nil {
		return 0, err
	}
	logger.Info("tentengine: starting the hub's camp", "exe", tenter, "policy", policy, "log", logPath)
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	// The camp's daemon stays in the cgroup its start runs in, so the move comes before tenter does.
	leaveStarterScope(cmd.Process.Pid)
	_, writeErr := start.Write([]byte("\n"))
	closeErr := start.Close()
	err = cmd.Wait()
	code := cmd.ProcessState.ExitCode()
	logger.Info("tentengine: the start of the hub's camp ended", "policy", policy, "status", code, "error", err)
	var ended *exec.ExitError
	switch {
	case bounded.Err() != nil:
		return 0, bounded.Err()
	case writeErr != nil || closeErr != nil:
		return 0, errors.Join(writeErr, closeErr)
	case err != nil && !(errors.As(err, &ended) && ended.Exited()):
		return 0, err
	}
	return code, nil
}

// leaveStarterScope moves the process pid into a scope of its own with no memory cap.
// A scope that does not start leaves the process in the cgroup of its starter, with the cause in the log.
func leaveStarterScope(pid int) {
	unit := fmt.Sprintf("%s%d.scope", scopeUnitPrefix, pid)
	logger.Info("tentengine: moving the camp's start into a scope of its own through busctl", "pid", pid, "scope", unit)
	cgroup, err := proc.CapProcessMemory(pid, unit, 0)
	switch {
	case err == nil:
		logger.Info("tentengine: the camp starts in a scope of its own", "cgroup", cgroup)
	case errors.Is(err, proc.ErrNoUserBus) || errors.Is(err, errors.ErrUnsupported):
		logger.Info("tentengine: the camp starts in its starter's cgroup, since this host starts no scope", "cause", err)
	default:
		logger.Warn("tentengine: the camp starts in its starter's cgroup, since its scope did not start", "error", err)
	}
}

// campEnv returns env without what belongs to the calling process alone:
// the variables of lym, of an agent's session and of its pane, and the one that names tenter another policy.
func campEnv(env []string) []string {
	scrub := shuttleengines.EnvScrub()
	scrub.Names = slices.Concat(scrub.Names, paneEnv, []string{tenterConfigEnv})
	scrub.Prefixes = slices.Concat(scrub.Prefixes, []string{envconfig.ReservedPrefix})
	clean, _ := scrub.Apply(shuttleengines.WithoutSessionPath(env))
	return clean
}

// tailOf returns the last lines of the file at path as one line, or the reason they cannot be read.
func tailOf(path string) string {
	const maxLines = 5
	data, err := os.ReadFile(path)
	if err != nil {
		return err.Error()
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	return strings.Join(lines[max(0, len(lines)-maxLines):], " / ")
}
