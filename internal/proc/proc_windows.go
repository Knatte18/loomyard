//go:build windows

// proc_windows.go — Windows process control primitives.

package proc

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const createNoWindow uint32 = 0x08000000
const createNewProcessGroup uint32 = 0x00000200
const createBreakawayFromJob uint32 = 0x01000000

// HideWindow configures the command to run without a console window.
func HideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
}

// Detach configures the command to run detached in a new process group and without a console window.
func Detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow | createNewProcessGroup,
	}
}

// DetachBreakaway configures the command to run detached in a new process group and without a console window.
// It also lets the process leave the job object of its parent.
func DetachBreakaway(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow | createNewProcessGroup | createBreakawayFromJob,
	}
}

// IsAlive reports whether the process identified by pid is currently alive.
func IsAlive(pid int) bool {
	_, err := os.FindProcess(pid)
	return err == nil
}

// IsRunning reports whether the process identified by pid is alive.
// Windows has no zombie state, so a live process counts as running.
func IsRunning(pid int) bool {
	return IsAlive(pid)
}

// IsZombie reports false on Windows, which has no zombie state.
func IsZombie(pid int) bool {
	return false
}

// AwaitExec reports true at once on Windows, where a process runs its own program from its start.
func AwaitExec(pid int, timeout time.Duration) bool {
	return true
}

// StartTime reports false on Windows, where no start time is readable.
func StartTime(pid int) (string, bool) {
	return "", false
}

// CreationTime reads the creation time of the process identified by pid.
// The creation time tells a live process from a reused pid, since Windows gives no readable start time.
func CreationTime(pid int) (time.Time, bool) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return time.Time{}, false
	}
	defer windows.CloseHandle(handle)
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &creation, &exit, &kernel, &user); err != nil {
		return time.Time{}, false
	}
	return time.Unix(0, creation.Nanoseconds()), true
}

// BootID reports false on Windows, where no id that changes only at a boot is readable.
func BootID() (string, bool) {
	return "", false
}

// PIDNamespace reports false on Windows, which has no PID namespaces.
func PIDNamespace() (string, bool) {
	return "", false
}

// PIDInNamespace reports false on Windows, which has no PID namespaces.
func PIDInNamespace(namespace string, pid int) (int, bool, error) {
	return 0, false, nil
}

// ParentPID reports false on Windows.
func ParentPID(pid int) (int, bool) {
	return 0, false
}

// TreeSample reports errors.ErrUnsupported on Windows.
func TreeSample(root int) ([]ProcessSample, error) {
	return nil, errors.ErrUnsupported
}

// TreeSampler samples no process tree on Windows.
type TreeSampler struct{}

// Sample reports errors.ErrUnsupported on Windows.
func (*TreeSampler) Sample(root int) ([]ProcessSample, error) {
	return nil, errors.ErrUnsupported
}

// ResidentInCgroup reports errors.ErrUnsupported on Windows, which has no cgroups.
func ResidentInCgroup(cgroup string) ([]ProcessSample, error) {
	return nil, errors.ErrUnsupported
}

// ReadProcess reports false on Windows, where process links do not exist.
func ReadProcess(pid int) (Process, bool) {
	return Process{}, false
}

// ListProcesses reports errors.ErrUnsupported on Windows, where process links do not exist.
func ListProcesses() ([]Process, error) {
	return nil, errors.ErrUnsupported
}

// ListStats reports errors.ErrUnsupported on Windows, where stat files do not exist.
func ListStats() ([]StatEntry, error) {
	return nil, errors.ErrUnsupported
}

// SignalProcess force-kills the process identified by pid when kill is set.
// Otherwise it reports errors.ErrUnsupported, since Windows has no SIGTERM.
func SignalProcess(pid int, kill bool) error {
	if kill {
		return KillPID(pid)
	}
	return errors.ErrUnsupported
}

// HasRunnableThread reports false on Windows, where no thread state is read.
func HasRunnableThread(pid int) bool {
	return false
}

// QuitProcess always reports errors.ErrUnsupported, since Windows has no SIGQUIT.
func QuitProcess(pid int) error {
	return errors.ErrUnsupported
}

// SignalGroup always reports ErrNoProcessGroup on Windows, where a process group cannot be signalled.
func SignalGroup(pgid int, kill bool) error {
	return ErrNoProcessGroup
}

// IsAncestor reports whether pid is a parent, grandparent or further ancestor of the calling process.
// The process itself, pid 0 and a pid that is not alive are never ancestors.
func IsAncestor(pid int) bool {
	return IsAncestorOf(pid, os.Getpid())
}

// IsAncestorOf reports whether ancestor is a parent, grandparent or further ancestor of the process pid.
// A process is never its own ancestor, and pid 0 and a pid that is not alive are never ancestors.
func IsAncestorOf(ancestor, pid int) bool {
	if ancestor <= 0 || pid <= 0 {
		return false
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(snapshot)
	parents := map[uint32]uint32{}
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err := windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		parents[entry.ProcessID] = entry.ParentProcessID
	}
	seen := map[uint32]bool{}
	for current := parents[uint32(pid)]; current != 0 && !seen[current]; current = parents[current] {
		if _, alive := parents[current]; !alive {
			return false
		}
		if current == uint32(ancestor) {
			return true
		}
		seen[current] = true
	}
	return false
}

// KillPID force-kills the process identified by pid.
func KillPID(pid int) error {
	process, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return process.Kill()
}
