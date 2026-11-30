// child.go starts the detached processes that place one window and that watch it close.

package kwinplace

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"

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
)

// WatchVerbName is the reed verb the window watch runs.
const WatchVerbName = "watch-window"

// The flags the window watch's verb takes beside the hub, worktree and pid flags of the placement child.
const (
	// WatchPrimeFlag names the hub's prime worktree.
	// The verb reads the desktop config there, since the window's own worktree may be gone once the window closes.
	WatchPrimeFlag = "prime-worktree"
	// WatchDesktopFlag names the desktop the placement put the window on.
	WatchDesktopFlag = "desktop"
	// WatchForkFlag makes the verb the intermediate process, which starts the watch and exits.
	WatchForkFlag = "fork"
)

// WindowWatch is one placed terminal window whose close is to be watched.
type WindowWatch struct {
	// HubPath, PrimeWorktree and Worktree name the hub, its prime worktree and the worktree the window was opened for.
	HubPath       string
	PrimeWorktree string
	Worktree      string
	// PID is the window's process id.
	PID int
	// Desktop is the id of the desktop the placement put the window on.
	Desktop string
}

// command returns the run of the watch's verb for the window, with more appended to its flags.
func (w WindowWatch) command(lymPath string, more ...string) *exec.Cmd {
	args := append([]string{
		"reed", WatchVerbName,
		"--" + ChildHubFlag, w.HubPath,
		"--" + WatchPrimeFlag, w.PrimeWorktree,
		"--" + ChildWorktreeFlag, w.Worktree,
		"--" + ChildPIDFlag, strconv.Itoa(w.PID),
		"--" + WatchDesktopFlag, w.Desktop,
	}, more...)
	cmd := exec.Command(lymPath, args...)
	cmd.Dir = w.HubPath
	return cmd
}

// SpawnWatch starts the detached process that waits for the window of watch to close.
// That process then builds again the grid of the desktop the window left.
// It is started through an intermediate process that exits at once, so it stands in no process tree of the caller's,
// and the end of the caller's run leaves it to see the window close.
// It returns once the intermediate has exited.
func SpawnWatch(lymPath string, watch WindowWatch) error {
	logger.Info("kwinplace: starting the window watch", "worktree", watch.Worktree, "window_pid", watch.PID)
	intermediate := watch.command(lymPath, "--"+WatchForkFlag)
	if err := intermediate.Run(); err != nil {
		return fmt.Errorf("kwinplace: start the window watch: %w", err)
	}
	logger.Info("kwinplace: the window watch's intermediate ended", "worktree", watch.Worktree, "pid", intermediate.Process.Pid)
	return nil
}

// StartWatchFromIntermediate is the intermediate process's step of SpawnWatch:
// it starts the watch detached in a new session and returns without waiting on it.
// The watch is registered as the hub's own. A failed registration only warns.
func StartWatchFromIntermediate(lymPath string, watch WindowWatch) error {
	cmd := watch.command(lymPath)
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("kwinplace: start the window watch: %w", err)
	}
	childPID := cmd.Process.Pid
	logger.Info("kwinplace: spawned the window watch", "worktree", watch.Worktree, "window_pid", watch.PID, "pid", childPID)
	record := runproc.ChildRecord(childPID, runproc.RoleWindowWatch, cmd.Args)
	if err := runproc.Register(fabriclayout.RunProcDir(watch.HubPath), runproc.HubOwner, record); err != nil {
		logger.Warn("kwinplace: window watch not registered with its hub", "worktree", watch.Worktree, "pid", childPID, "error", err)
	}
	return nil
}

// Spawn starts the detached process that places one window.
// The window is that of process pid, titled title and opened for worktree of the hub at hubPath.
// prime reports that worktree is the hub's prime.
// It returns once the process has started, before the window need have appeared.
// A process started for a task from inside a run is registered under the worktree's name,
// so that the end of its run ends it.
// A failed registration only warns.
func Spawn(lymPath, hubPath, worktree, title string, pid int, prime bool) error {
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
