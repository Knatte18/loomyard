// launch.go starts the detached runner of a run and moves a running one into a scope of its own.
// It also lists the actions whose runners live.

package actioncli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"

	"github.com/Knatte18/loomyard/internal/actionengine"
	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

// scopeUnitPrefix starts the name of the scope a runner runs in;
// the runner's pid and ".scope" end it.
const scopeUnitPrefix = "lym-action-"

// launchRunner starts the detached runner of the run runID of the action slug in the prime.
// The runner's output goes to the run's directory.
// A test binary starts none, since it would run itself again.
func launchRunner(prime *lymcwd.Location, slug, runID string) error {
	if testing.Testing() {
		return errors.New("an action's runner is not started under go test")
	}
	lym, err := selfexec.LymBinary()
	if err != nil {
		return fmt.Errorf("locate the lym executable: %w", err)
	}
	run := runOf(prime, slug, runID)
	if err := os.MkdirAll(run.Dir, 0o755); err != nil {
		return err
	}
	log, err := os.OpenFile(run.RunnerLog(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer log.Close()

	command := exec.Command(lym, runnerArgs(slug, runID)...)
	command.Dir = prime.AnchorPath()
	command.Env = battencli.CommandEnv(os.Environ())
	command.Stdout, command.Stderr = log, log
	proc.Detach(command)
	if err := command.Start(); err != nil {
		return err
	}
	proc.Reap(command)
	logger.Info("actioncli: started an action's runner", "exe", lym, "action", slug, "run", runID, "dir", command.Dir, "pid", command.Process.Pid, "log", run.RunnerLog())
	return nil
}

// runnerArgs returns the arguments a runner of the run runID of the action slug is started with.
func runnerArgs(slug, runID string) []string {
	return []string{groupName, runnerVerb, slug, runID}
}

// RunningActions returns the slug of each action with a live runner in the hub of prime.
// A runner that still waits to start its script counts.
func RunningActions(prime *lymcwd.Location) ([]string, error) {
	records, err := runproc.List(fabriclayout.RunProcDir(prime.HubPath), runproc.HubOwner)
	if err != nil {
		return nil, err
	}
	var slugs []string
	for _, record := range records {
		if record.Role != runproc.RoleActionRunner {
			continue
		}
		// The executable comes before the arguments.
		if len(record.Argv) != 1+len(runnerArgs("", "")) {
			return nil, fmt.Errorf("the record of the action runner %d names no action: %q", record.PID, record.Argv)
		}
		slugs = append(slugs, record.Argv[3])
	}
	return slugs, nil
}

// runOf returns the run runID of the action slug in the hub of prime.
func runOf(prime *lymcwd.Location, slug, runID string) actionengine.Run {
	return actionengine.RunOf(runsDir(prime), slug, runID)
}

// leaveStarterScope moves this process into a scope of its own with no memory cap.
// A scope that does not start leaves the process where it runs, with the cause in the log.
// A test binary stays in the scope that caps its test run.
func leaveStarterScope(slug string) {
	if testing.Testing() {
		return
	}
	pid := os.Getpid()
	unit := fmt.Sprintf("%s%d.scope", scopeUnitPrefix, pid)
	logger.Info("actioncli: moving an action's runner into a scope of its own through busctl", "action", slug, "pid", pid, "scope", unit)
	cgroup, err := proc.CapProcessMemory(pid, unit, 0)
	switch {
	case err == nil:
		logger.Info("actioncli: the runner runs in a scope of its own", "action", slug, "cgroup", cgroup)
	case errors.Is(err, proc.ErrNoUserBus) || errors.Is(err, errors.ErrUnsupported):
		logger.Info("actioncli: the runner runs where it was started, since this host starts no scope", "action", slug, "cause", err)
	default:
		logger.Warn("actioncli: the runner runs where it was started, since its scope did not start", "action", slug, "error", err)
	}
}
