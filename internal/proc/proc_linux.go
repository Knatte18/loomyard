// proc_linux.go implements package proc's process control on Linux, reading process state from /proc.

package proc

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// HideWindow is a no-op on Linux (no console windows to suppress).
func HideWindow(cmd *exec.Cmd) {}

// IsAlive reports whether the process identified by pid is currently alive.
func IsAlive(pid int) bool {
	process, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return process.Signal(syscall.Signal(0)) == nil
}

// IsRunning reports whether the process identified by pid is alive and not a zombie.
// A process that exited but has not been reaped by its parent is a zombie:
// it still answers a signal, yet it is not running.
// A live pid whose stat cannot be parsed counts as running.
func IsRunning(pid int) bool {
	return IsAlive(pid) && !IsZombie(pid)
}

// IsZombie reports whether the process identified by pid has exited and awaits its parent's wait.
func IsZombie(pid int) bool {
	fields, ok := statFieldsAfterName(pid)
	return ok && fields[0] == "Z"
}

// execPollInterval is the wait between two reads of the program a process runs.
const execPollInterval = 5 * time.Millisecond

// AwaitExec waits, for at most timeout, until the process identified by pid runs another program than its parent does.
// A forked child runs its parent's program until it executes its own.
// It reports false when the process still runs its parent's program at the timeout.
// A process that has ended, or whose program cannot be read, counts as running its own.
func AwaitExec(pid int, timeout time.Duration) bool {
	for deadline := time.Now().Add(timeout); runsParentProgram(pid); time.Sleep(execPollInterval) {
		if time.Now().After(deadline) {
			return false
		}
	}
	return true
}

// runsParentProgram reports whether the process identified by pid runs the same program as its parent.
func runsParentProgram(pid int) bool {
	parent, ok := ParentPID(pid)
	if !ok {
		return false
	}
	program, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
	if err != nil {
		return false
	}
	parentProgram, err := os.Readlink("/proc/" + strconv.Itoa(parent) + "/exe")
	return err == nil && program == parentProgram
}

// StartTime returns the start time of the process identified by pid, in the form Claude's session registry uses.
// It is in clock ticks since boot, stored as procStart.
func StartTime(pid int) (string, bool) {
	fields, ok := statFieldsAfterName(pid)
	if !ok {
		return "", false
	}
	// The remainder starts at field 3, so field 22 is the 20th entry.
	return fields[19], true
}

// CreationTime returns when the process identified by pid started, by the current clock.
// Two reads of one process may differ by a fraction of a second, and by more when the clock was set between them.
func CreationTime(pid int) (time.Time, bool) {
	text, ok := StartTime(pid)
	if !ok {
		return time.Time{}, false
	}
	ticks, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	uptime, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return time.Time{}, false
	}
	first, _, _ := strings.Cut(string(uptime), " ")
	sinceBoot, err := time.ParseDuration(first + "s")
	if err != nil {
		return time.Time{}, false
	}
	return time.Now().Add(time.Duration(ticks)*(time.Second/userHZ) - sinceBoot), true
}

// bootIDPath is the kernel's file holding the random id it draws at each boot.
const bootIDPath = "/proc/sys/kernel/random/boot_id"

// BootID returns the id the kernel drew when the machine last booted, which changes at a boot and at no other time.
// A clock step does not move it.
func BootID() (string, bool) {
	data, err := os.ReadFile(bootIDPath)
	if err != nil {
		return "", false
	}
	id := strings.TrimSpace(string(data))
	return id, id != ""
}

// pidNamespacePath is the link whose text names the PID namespace of the process reading it.
const pidNamespacePath = "/proc/self/ns/pid"

// PIDNamespace returns the name of the calling process's PID namespace, in the form `pid:[<inode>]`.
// A pid recorded under another name cannot be looked up as it stands.
func PIDNamespace() (string, bool) {
	name, err := os.Readlink(pidNamespacePath)
	return name, err == nil
}

// PIDInNamespace returns the caller's pid for the process that has pid in the PID namespace named namespace.
// The name has the form `pid:[<inode>]`.
// It reports false when the caller sees no such process:
// the process is gone, its namespace is not below the caller's, or the caller may not read its namespace link.
func PIDInNamespace(namespace string, pid int) (int, bool, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0, false, fmt.Errorf("proc: list /proc: %w", err)
	}
	var unreadable error
	for _, entry := range entries {
		callerPID, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		name, err := os.Readlink("/proc/" + entry.Name() + "/ns/pid")
		if err != nil || name != namespace {
			continue
		}
		innermost, ok, err := innermostPID(callerPID)
		if err != nil {
			unreadable = err
			continue
		}
		if ok && innermost == pid {
			return callerPID, true, nil
		}
	}
	return 0, false, unreadable
}

// innermostPID returns the pid that the process identified by pid has in its own PID namespace.
// It reports false, without an error, for a process that does not exist.
func innermostPID(pid int) (int, bool, error) {
	status, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("proc: read the status of process %d: %w", pid, err)
	}
	for line := range strings.Lines(string(status)) {
		values, isNSpid := strings.CutPrefix(line, "NSpid:")
		if !isNSpid {
			continue
		}
		pids := strings.Fields(values)
		if len(pids) == 0 {
			return 0, false, nil
		}
		innermost, err := strconv.Atoi(pids[len(pids)-1])
		return innermost, err == nil, nil
	}
	return 0, false, nil
}

// ParentPID returns the parent process id of the process identified by pid.
func ParentPID(pid int) (int, bool) {
	if pid <= 0 {
		return 0, false
	}
	fields, ok := statFieldsAfterName(pid)
	if !ok {
		return 0, false
	}
	// The remainder starts at field 3, so field 4 is the second entry.
	parent, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0, false
	}
	return parent, true
}

// HasRunnableThread reports whether a thread of the process identified by pid runs or waits for a CPU.
func HasRunnableThread(pid int) bool {
	tasks := "/proc/" + strconv.Itoa(pid) + "/task"
	threads, err := os.ReadDir(tasks)
	if err != nil {
		return false
	}
	for _, thread := range threads {
		if fields, ok := readStatFields(tasks + "/" + thread.Name() + "/stat"); ok && fields[0] == "R" {
			return true
		}
	}
	return false
}

// statFieldsAfterName returns the fields of /proc/<pid>/stat that follow the command name, starting at field 3.
func statFieldsAfterName(pid int) ([]string, bool) {
	return readStatFields("/proc/" + strconv.Itoa(pid) + "/stat")
}

// readStatFields returns the fields that follow the command name in the stat file at path, starting at field 3.
// The file is that of a process or of a thread.
func readStatFields(path string) ([]string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	// The command name in field 2 may hold spaces or parentheses, so count fields after the last ')'.
	stat := string(data)
	end := strings.LastIndexByte(stat, ')')
	if end < 0 {
		return nil, false
	}
	fields := strings.Fields(stat[end+1:])
	if len(fields) < 20 {
		return nil, false
	}
	return fields, true
}

// userHZ is the kernel's fixed tick rate for the CPU times in /proc/<pid>/stat, in ticks per second.
const userHZ = 100

// TreeSample returns root and every descendant of it.
// Each entry carries the parent and the executable path.
// It also carries the user plus system CPU time the process has used and the memory it holds resident.
// A process that ends before it can be read is skipped.
func TreeSample(root int) ([]ProcessSample, error) {
	return new(TreeSampler).Sample(root)
}

// wholeTreeSample is how many samples of a TreeSampler pass from one that reads every process to the next.
// It bounds how long a tree process stays unseen that got the pid of an outside process that ended since the last sample.
const wholeTreeSample = 30

// TreeSampler samples one process tree again and again, and mostly leaves the processes outside the tree unread.
// The zero value has sampled nothing yet.
// It is not safe for concurrent use.
type TreeSampler struct {
	root int
	// outside holds the live processes the samples so far found outside the tree.
	outside map[int]bool
	// taken counts the samples since the last one that read every process.
	taken int
}

// Sample returns root and every descendant of it.
// Each entry carries the parent, the executable path, the CPU time the process has used and the memory it holds resident.
// A process is missed for at most 30 samples.
func (s *TreeSampler) Sample(root int) ([]ProcessSample, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, fmt.Errorf("proc: list /proc: %w", err)
	}
	if s.root != root || s.taken >= wholeTreeSample {
		s.root, s.outside, s.taken = root, nil, 0
	}
	s.taken++

	pageSize := int64(os.Getpagesize())
	children := map[int][]int{}
	samples := map[int]ProcessSample{}
	outside := make(map[int]bool, len(s.outside))
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		// A process joins a tree only by being started in it, so one found outside stays there until its pid is gone.
		// The exception is an orphan whose parent ended during a sample.
		// A process inside the tree may have adopted it, so such a process is not marked and is read again.
		if s.outside[pid] {
			outside[pid] = true
			continue
		}
		fields, ok := statFieldsAfterName(pid)
		if !ok || len(fields) < 22 {
			continue
		}
		// The remainder starts at field 3, so field 4 (parent pid) is entry 1.
		// Fields 14 and 15 (user and system ticks) are entries 11 and 12, and field 24 (resident pages) is entry 21.
		parent, parentErr := strconv.Atoi(fields[1])
		userTicks, userErr := strconv.ParseInt(fields[11], 10, 64)
		systemTicks, systemErr := strconv.ParseInt(fields[12], 10, 64)
		residentPages, residentErr := strconv.ParseInt(fields[21], 10, 64)
		if parentErr != nil || userErr != nil || systemErr != nil || residentErr != nil {
			continue
		}
		children[parent] = append(children[parent], pid)
		samples[pid] = ProcessSample{
			PID:    pid,
			Parent: parent,
			CPU:    time.Duration(userTicks+systemTicks) * (time.Second / userHZ),
			RSS:    residentPages * pageSize,
		}
	}

	var tree []ProcessSample
	pending := []int{root}
	for len(pending) > 0 {
		pid := pending[0]
		pending = pending[1:]
		sample, found := samples[pid]
		if !found {
			continue
		}
		sample.Path = executablePath(pid)
		tree = append(tree, sample)
		pending = append(pending, children[pid]...)
		delete(samples, pid)
	}
	for pid := range samples {
		if descendsFromOutside(pid, samples, outside) {
			outside[pid] = true
		}
	}
	s.outside = outside
	return tree, nil
}

// descendsFromOutside reports whether the chain of parents of pid ends at parent 0 or at a pid in outside.
// The chain is followed through samples, which holds pid.
func descendsFromOutside(pid int, samples map[int]ProcessSample, outside map[int]bool) bool {
	// A pid reused between two reads can close the chain into a loop, so the walk takes no more steps than there are samples.
	for range len(samples) {
		parent := samples[pid].Parent
		if parent == 0 || outside[parent] {
			return true
		}
		if _, read := samples[parent]; !read {
			return false
		}
		pid = parent
	}
	return false
}

// ResidentInCgroup returns every process whose cgroup v2 path is cgroup or lies below it.
// Each entry carries the parent, the executable path and the memory the process holds resident, but no CPU time.
// A process that ends before it can be read, or whose cgroup the caller may not read, is skipped.
func ResidentInCgroup(cgroup string) ([]ProcessSample, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, fmt.Errorf("proc: list /proc: %w", err)
	}

	pageSize := int64(os.Getpagesize())
	var held []ProcessSample
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		member, ok := readCgroupV2Path("/proc/" + entry.Name() + "/cgroup")
		if !ok || !withinCgroup(member, cgroup) {
			continue
		}
		fields, ok := statFieldsAfterName(pid)
		if !ok || len(fields) < 22 {
			continue
		}
		// The remainder starts at field 3, so field 4 (parent pid) is entry 1 and field 24 (resident pages) is entry 21.
		parent, parentErr := strconv.Atoi(fields[1])
		residentPages, residentErr := strconv.ParseInt(fields[21], 10, 64)
		if parentErr != nil || residentErr != nil {
			continue
		}
		held = append(held, ProcessSample{PID: pid, Parent: parent, Path: executablePath(pid), RSS: residentPages * pageSize})
	}
	return held, nil
}

// withinCgroup reports whether the cgroup v2 path member is cgroup or lies below it.
func withinCgroup(member, cgroup string) bool {
	return cgroup == "/" || member == cgroup || strings.HasPrefix(member, cgroup+"/")
}

// executablePath returns the executable path of pid.
// When that path cannot be read, it returns the first field of the command line instead.
// The 15-character command name in stat is never used, so a long test-binary name keeps its suffix.
func executablePath(pid int) string {
	base := "/proc/" + strconv.Itoa(pid)
	if path, err := os.Readlink(base + "/exe"); err == nil {
		return path
	}
	cmdline, err := os.ReadFile(base + "/cmdline")
	if err != nil {
		return ""
	}
	first, _, _ := strings.Cut(string(cmdline), "\x00")
	return first
}

// ListProcesses returns every process in /proc with its start time, exe link, cwd link and command line.
// A process that ends before it can be read, or whose links the caller may not read, is skipped.
func ListProcesses() ([]Process, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, fmt.Errorf("proc: list /proc: %w", err)
	}

	var processes []Process
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		if process, ok := ReadProcess(pid); ok {
			processes = append(processes, process)
		}
	}
	return processes, nil
}

// ReadProcess returns the process pid with its start time, exe link, cwd link and command line.
// It reports false for a process that is gone or whose links the caller may not read.
func ReadProcess(pid int) (Process, bool) {
	startTime, ok := StartTime(pid)
	if !ok {
		return Process{}, false
	}
	base := "/proc/" + strconv.Itoa(pid)
	exe, exeErr := os.Readlink(base + "/exe")
	cwd, cwdErr := os.Readlink(base + "/cwd")
	cmdline, cmdlineErr := os.ReadFile(base + "/cmdline")
	if exeErr != nil || cwdErr != nil || cmdlineErr != nil {
		return Process{}, false
	}
	var argv []string
	if len(cmdline) > 0 {
		argv = strings.Split(strings.TrimSuffix(string(cmdline), "\x00"), "\x00")
	}
	return Process{PID: pid, StartTime: startTime, Exe: exe, Cwd: cwd, Argv: argv}, true
}

// ListStats returns every process in /proc, each read from its stat alone.
// A process that ends before it can be read is skipped.
func ListStats() ([]StatEntry, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, fmt.Errorf("proc: list /proc: %w", err)
	}

	var stats []StatEntry
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		fields, ok := statFieldsAfterName(pid)
		if !ok {
			continue
		}
		// The remainder starts at field 3, so entry 0 is the state.
		// Entries 1, 2 and 3 are the parent, the group and the session.
		// The start time, field 22, is entry 19.
		parent, parentErr := strconv.Atoi(fields[1])
		group, groupErr := strconv.Atoi(fields[2])
		session, sessionErr := strconv.Atoi(fields[3])
		if parentErr != nil || groupErr != nil || sessionErr != nil {
			continue
		}
		stats = append(stats, StatEntry{PID: pid, PPID: parent, PGID: group, SessionID: session, StartTime: fields[19], Zombie: fields[0] == "Z"})
	}
	return stats, nil
}

// SignalProcess sends SIGTERM, or SIGKILL when kill is set, to the process identified by pid.
// It returns the raw syscall error, so a caller tells syscall.ESRCH (already gone) from a real failure.
func SignalProcess(pid int, kill bool) error {
	return syscall.Kill(pid, signalFor(kill))
}

// SignalGroup sends SIGTERM, or SIGKILL when kill is set, to every process of the group pgid.
// It returns the raw syscall error, so a caller tells syscall.ESRCH (no such group) from a real failure.
func SignalGroup(pgid int, kill bool) error {
	return syscall.Kill(-pgid, signalFor(kill))
}

// QuitProcess sends SIGQUIT to the process identified by pid.
// On SIGQUIT a Go program prints its goroutine stacks and exits.
// It returns the raw syscall error, so a caller tells syscall.ESRCH (already gone) from a real failure.
func QuitProcess(pid int) error {
	return syscall.Kill(pid, syscall.SIGQUIT)
}

// signalFor returns SIGKILL when kill is set and SIGTERM otherwise.
func signalFor(kill bool) syscall.Signal {
	if kill {
		return syscall.SIGKILL
	}
	return syscall.SIGTERM
}

// IsAncestor reports whether pid is a parent, grandparent or further ancestor of the calling process.
// The process itself, pid 0 and a pid that is not alive are never ancestors.
func IsAncestor(pid int) bool {
	return IsAncestorOf(pid, os.Getpid())
}

// IsAncestorOf reports whether ancestor is a parent, grandparent or further ancestor of the process pid.
// A process is never its own ancestor, and pid 0 and a pid that is not alive are never ancestors.
func IsAncestorOf(ancestor, pid int) bool {
	if ancestor <= 0 {
		return false
	}
	for current := pid; current > 0; {
		fields, ok := statFieldsAfterName(current)
		if !ok {
			return false
		}
		parent, err := strconv.Atoi(fields[1])
		if err != nil {
			return false
		}
		if parent == ancestor {
			return true
		}
		current = parent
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

// Detach configures the command to run in a new session and survive parent exit.
// The new session also leaves it unaffected by the parent's signal handling.
func Detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// DetachBreakaway configures the command to run in a new session and survive parent exit.
// Linux has no job object to break out of, so a new session is all it does.
func DetachBreakaway(cmd *exec.Cmd) {
	Detach(cmd)
}
