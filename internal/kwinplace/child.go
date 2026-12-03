// child.go starts the processes that arm a window's desktop before its launch and place the window.

package kwinplace

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
)

// ChildVerbName is the reed verb the placement child runs.
const ChildVerbName = "place-window"

// The flags of the placement child's verb.
const (
	ChildHubFlag      = "hub"
	ChildWorktreeFlag = "worktree"
	ChildTitleFlag    = "title"
	ChildPIDFlag      = "pid"
	ChildPrimeFlag    = "prime"
	// ChildArmedFlag names the plugin of the script loaded before the window's launch to put it on its desktop.
	ChildArmedFlag = "armed"
)

// ArmVerbName is the reed verb that plans a window's desktop before its launch.
// It takes the placement child's hub, worktree, title and prime flags.
const ArmVerbName = "arm-window"

// ArmedField is the field of the arm verb's envelope that names the plugin of the script it loaded, "" for none.
const ArmedField = "armed"

// armTimeout bounds the arm verb's run, so a window is launched at last whatever holds the verb up.
const armTimeout = 15 * time.Second

// ArmVerbBudget is the time the arm verb gives its plan and load.
// It leaves room before the verb is killed for one script unload, which the budget does not cut,
// so the verb names a script it left loaded rather than dying with it unnamed.
const ArmVerbBudget = 7 * time.Second

// Arm runs the arm verb for the window about to be opened, and waits for it.
// The window is titled title and opened for worktree of the hub at hubPath.
// prime reports that worktree is the hub's prime.
// It returns the plugin name of the script the verb loaded to put the window on its planned desktop, "" for none.
// A run that fails or passes its bound is logged and returns "", and the window is then placed once it shows.
func Arm(lymPath, hubPath, worktree, title string, prime bool) string {
	args := []string{
		"reed", ArmVerbName,
		"--" + ChildHubFlag, hubPath,
		"--" + ChildWorktreeFlag, worktree,
		"--" + ChildTitleFlag, title,
	}
	if prime {
		args = append(args, "--"+ChildPrimeFlag)
	}
	ctx, cancel := context.WithTimeout(context.Background(), armTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, lymPath, args...)
	cmd.Dir = hubPath
	logger.Info("kwinplace: spawning the arm verb", "worktree", worktree)
	envelope, err := cmd.Output()
	logger.Info("kwinplace: the arm verb ended", "worktree", worktree, "error", err)
	if err != nil {
		logger.Warn("kwinplace: the window's desktop was not set before its launch", "worktree", worktree, "error", err)
		return ""
	}
	var fields map[string]any
	if err := json.Unmarshal(envelope, &fields); err != nil {
		logger.Warn("kwinplace: the arm verb's envelope does not decode", "worktree", worktree, "error", err)
		return ""
	}
	armed, _ := fields[ArmedField].(string)
	return armed
}

// Spawn starts the detached process that places one window.
// The window is that of process pid, titled title and opened for worktree of the hub at hubPath.
// prime reports that worktree is the hub's prime.
// armed is the plugin name Arm returned for the window, "" for none.
// It returns once the process has started, before the window need have appeared.
// A process started for a task from inside a run is registered under the worktree's name,
// so that the end of its run ends it.
// A failed registration only warns.
func Spawn(lymPath, hubPath, worktree, title string, pid int, prime bool, armed string) error {
	args := []string{
		"reed", ChildVerbName,
		"--" + ChildHubFlag, hubPath,
		"--" + ChildWorktreeFlag, worktree,
		"--" + ChildTitleFlag, title,
		"--" + ChildPIDFlag, strconv.Itoa(pid),
	}
	if prime {
		args = append(args, "--"+ChildPrimeFlag)
	}
	if armed != "" {
		args = append(args, "--"+ChildArmedFlag, armed)
	}
	cmd := exec.Command(lymPath, args...)
	cmd.Dir = hubPath
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("kwinplace: start the placement child: %w", err)
	}
	childPID := cmd.Process.Pid
	logger.Info("kwinplace: spawned the placement child", "worktree", worktree, "window_pid", pid, "pid", childPID)
	// The record reads the child's start time, so it is built before the child can be reaped.
	record := runproc.ChildRecord(childPID, runproc.RolePlacement, cmd.Args)
	proc.Reap(cmd)

	if prime || os.Getenv(pauserecord.RunProcessEnv) == "" {
		return nil
	}
	if err := runproc.Register(fabriclayout.RunProcDir(hubPath), worktree, record); err != nil {
		logger.Warn("kwinplace: placement child not registered with its run", "worktree", worktree, "pid", childPID, "error", err)
	}
	return nil
}
