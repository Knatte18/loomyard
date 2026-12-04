// memorycap_area_linux.go runs a command under a memory cap that the supervisor of a closed area sets.
// The command starts held, so the cap is in place before it runs.

package proc

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync/atomic"
	"syscall"

	"golang.org/x/sys/unix"
)

// shellPath names the shell that holds a command until its scope exists.
const shellPath = "/bin/sh"

// areaHoldScript is what the shell runs ahead of the command.
// It waits for one line on file descriptor 3, then becomes the command.
// Its first argument is the command and the rest are the command's arguments.
// A descriptor that closes without a line, which is a caller that gave up, ends the shell with 125.
// The command never runs then.
// It closes descriptor 3 first, so the command never sees the pipe.
const areaHoldScript = `read -r released <&3 || exit 125; exec 3<&-; exec "$@"`

// areaCapper returns the installed capper, nil when the process is not inside a closed area.
func areaCapper() AreaCapper {
	installed := installedAreaCapper.Load()
	if installed == nil {
		return nil
	}
	return *installed
}

// runAreaCapped runs cmd in a scope of the given kind that capper makes.
// The scope is capped at limit bytes of memory, none when limit is 0.
// It starts cmd through start as a shell held on a pipe and asks capper to cap that process.
// Only then does it release the shell to become the command, so no process of the command starts outside the scope.
// A cap capper refuses falls back to limiting the data segment as a host with no scope does, and the command still runs.
// After a kill of the command or a kill at the scope's own limit, it asks capper to kill what is left in the scope.
// killed reports a command the kernel ended with SIGKILL when no cancel of cmd sent one.
// treeKilled reports that the kernel killed a process of the scope at the scope's own limit.
// A fallback limit that could not be set returns an error wrapping ErrMemoryCap.
// The held start uses cmd.ExtraFiles, so cmd must carry none.
func runAreaCapped(capper AreaCapper, cmd *exec.Cmd, limit int64, kind string, start StartFunc) (killed, treeKilled bool, err error) {
	held, release, err := os.Pipe()
	if err != nil {
		return false, false, fmt.Errorf("%w: create the pipe that holds the command: %w", ErrMemoryCap, err)
	}
	defer release.Close()
	cmd.Args = append([]string{shellPath, "-c", areaHoldScript, "sh", cmd.Path}, cmd.Args[1:]...)
	cmd.Path = shellPath
	cmd.ExtraFiles = []*os.File{held}
	var cancelled atomic.Bool
	if cancel := cmd.Cancel; cancel != nil {
		cmd.Cancel = func() error {
			cancelled.Store(true)
			return cancel()
		}
	}
	wait, err := start(cmd)
	held.Close()
	if err != nil {
		return false, false, err
	}
	pid := cmd.Process.Pid
	cgroup, capErr := capper.CapMemory(pid, limit, kind)
	if capErr != nil {
		if err := limitDataSegment(pid, limit); err != nil {
			_ = cmd.Process.Kill()
			_ = wait()
			return false, false, fmt.Errorf("%w: limit the data segment of process %d: %w", ErrMemoryCap, pid, err)
		}
	}
	// A write that fails means the command is already gone, and the wait below reports how it ended.
	_, _ = release.Write([]byte("\n"))
	err = wait()
	if capErr != nil || cmd.ProcessState == nil || cancelled.Load() {
		return false, false, err
	}
	status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus)
	killed = ok && status.Signaled() && status.Signal() == syscall.SIGKILL
	oomKilled := scopeHadOOMKill(cgroup)
	if !killed && !oomKilled {
		return false, false, err
	}
	if killErr := capper.KillScope(cgroup); killErr != nil {
		err = errors.Join(err, killErr)
	}
	return killed, oomKilled, err
}

// limitDataSegment limits the data segment of process pid to limit bytes, and does nothing for a limit of 0.
// A process already gone is no error.
func limitDataSegment(pid int, limit int64) error {
	if limit <= 0 {
		return nil
	}
	bound := unix.Rlimit{Cur: uint64(limit), Max: uint64(limit)}
	if err := unix.Prlimit(pid, unix.RLIMIT_DATA, &bound, nil); err != nil && !errors.Is(err, unix.ESRCH) {
		return err
	}
	return nil
}
