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
// The unload of one script is not counted in it.
// The room kept before `armTimeout` lets the verb name a script it left loaded.
const ArmVerbBudget = 7 * time.Second

// Arm returns the name of the plugin of the script loaded to put the window on its planned desktop,
// or "" when none was loaded.
// prime tells whether worktree is the hub's prime.
// The window is titled title and opened for worktree of the hub at hubPath.
// Arm waits for the arm verb, for no longer than `armTimeout`.
// A failure is only logged.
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

// Spawn starts a detached process that places one window.
// The window belongs to process pid, is titled title and is opened for worktree of the hub at hubPath.
// prime tells whether worktree is the hub's prime.
// armed is the name of the plugin of the script loaded for the window, "" for none.
// It returns once the process has started, without waiting for the window to appear.
// Inside a run, the child is registered with that run under the worktree's name, unless prime is set.
// A failed registration is only logged.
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
