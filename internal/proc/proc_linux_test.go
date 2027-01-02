package proc

import (
	"bufio"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStartTime(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		pid  int
		want bool
	}{
		{"own process has a start time", os.Getpid(), true},
		// Pids above the kernel's pid_max (at most 2^22) never exist.
		{"missing process has none", 1 << 30, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := StartTime(tt.pid)
			if ok != tt.want || (ok && got == "") {
				t.Errorf("StartTime(%d) = %q, %v; want ok=%v with a non-empty value when ok", tt.pid, got, ok, tt.want)
			}
		})
	}
}

func TestBootID(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	first, ok := BootID()
	if !ok || first == "" {
		t.Fatalf("BootID() = %q, %v; want a non-empty id and true", first, ok)
	}
	if second, ok := BootID(); !ok || second != first {
		t.Errorf("BootID() again = %q, %v; want %q, true", second, ok, first)
	}
}

func TestIsRunning(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	child := exec.Command("sleep", "30")
	if err := child.Start(); err != nil {
		t.Fatalf("start sleep: %v", err)
	}
	t.Cleanup(func() {
		_ = child.Process.Kill()
		_ = child.Wait()
	})
	childPID := child.Process.Pid

	if !IsRunning(childPID) {
		t.Errorf("IsRunning(live child %d) = false; want true", childPID)
	}
	// Pids above the kernel's pid_max (at most 2^22) never exist.
	if IsRunning(1 << 30) {
		t.Errorf("IsRunning(%d) = true; want false", 1<<30)
	}
	start, ok := StartReading(childPID)
	if !ok {
		t.Fatalf("StartReading(live child %d) reported false", childPID)
	}
	for _, record := range []struct {
		pid   int
		start string
		want  bool
	}{
		{childPID, start, true},
		{childPID, "", true},
		{childPID, start + "1", false},
		{1 << 30, start, false},
		{1 << 30, "", false},
	} {
		if got := RecordedProcessRuns(record.pid, record.start); got != record.want {
			t.Errorf("RecordedProcessRuns(%d, %q) = %v; want %v", record.pid, record.start, got, record.want)
		}
	}

	if err := SignalProcess(childPID, true); err != nil {
		t.Fatalf("SignalProcess(child pid, true): %v", err)
	}
	// The signal is delivered asynchronously, so poll until the unwaited child reads as gone.
	for deadline := time.Now().Add(5 * time.Second); IsRunning(childPID); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("IsRunning never read the killed, unreaped child %d as gone", childPID)
		}
	}
	if !IsAlive(childPID) {
		t.Errorf("IsAlive(unreaped child %d) = false; want true, as a zombie still answers a signal", childPID)
	}
	for _, recorded := range []string{start, ""} {
		if RecordedProcessRuns(childPID, recorded) {
			t.Errorf("RecordedProcessRuns(unreaped child %d, %q) = true; want false", childPID, recorded)
		}
	}
}

func TestAwaitExec_WaitsOutAForkThatStillRunsItsParentsProgram(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// The subshell is a fork of the shell, and runs the shell's program until a line releases it to execute cat.
	parent := exec.Command("sh", "-c", `exec 3<&0; ( read -r line <&3; exec cat <&3 ) & echo $!; wait`)
	stdin, err := parent.StdinPipe()
	if err != nil {
		t.Fatalf("StdinPipe: %v", err)
	}
	stdout, err := parent.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	if err := parent.Start(); err != nil {
		t.Fatalf("start sh: %v", err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = parent.Wait()
	})
	answer, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("read the fork's pid: %v", err)
	}
	fork, err := strconv.Atoi(strings.TrimSpace(answer))
	if err != nil {
		t.Fatalf("the shell printed %q; want the fork's pid", answer)
	}

	if AwaitExec(fork, 50*time.Millisecond) {
		t.Errorf("AwaitExec(held fork %d) = true; want false", fork)
	}
	if _, err := io.WriteString(stdin, "run\n"); err != nil {
		t.Fatalf("release the fork: %v", err)
	}
	if !AwaitExec(fork, time.Minute) {
		t.Errorf("AwaitExec(released fork %d) = false; want true", fork)
	}
}

func TestProcessTreeReads(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	child := exec.Command("sleep", "30")
	if err := child.Start(); err != nil {
		t.Fatalf("start sleep: %v", err)
	}
	t.Cleanup(func() {
		_ = child.Process.Kill()
		_ = child.Wait()
	})
	childPID := child.Process.Pid

	// Burn about 100 ms of CPU, so the test process's own sample is above zero.
	for deadline := time.Now().Add(100 * time.Millisecond); time.Now().Before(deadline); {
	}

	executable, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	find := func(tree []ProcessSample, pid int) (ProcessSample, bool) {
		for _, process := range tree {
			if process.PID == pid {
				return process, true
			}
		}
		return ProcessSample{}, false
	}

	// The first sample knows every process that runs now, so the late child is one only a later sample can find.
	var sampler TreeSampler
	if _, err := sampler.Sample(os.Getpid()); err != nil {
		t.Fatalf("Sample(own pid): %v", err)
	}
	late := exec.Command("sleep", "30")
	if err := late.Start(); err != nil {
		t.Fatalf("start sleep: %v", err)
	}
	t.Cleanup(func() {
		_ = late.Process.Kill()
		_ = late.Wait()
	})
	again, err := sampler.Sample(os.Getpid())
	if err != nil {
		t.Fatalf("second Sample(own pid): %v", err)
	}
	for _, pid := range []int{os.Getpid(), childPID, late.Process.Pid} {
		if _, found := find(again, pid); !found {
			t.Errorf("second Sample(own pid) = %+v; want it to hold pid %d", again, pid)
		}
	}

	tree, err := TreeSample(os.Getpid())
	if err != nil {
		t.Fatalf("TreeSample(own pid): %v", err)
	}
	self, found := find(tree, os.Getpid())
	if !found || self.Path != executable || self.CPU <= 0 || self.RSS <= 0 || self.Parent != os.Getppid() {
		t.Errorf("TreeSample(own pid) test process = %+v, found %v; want Path %q, CPU and RSS above zero and Parent %d", self, found, executable, os.Getppid())
	}
	if sleeper, found := find(tree, childPID); !found || sleeper.Path == "" || sleeper.Parent != os.Getpid() {
		t.Errorf("TreeSample(own pid) child = %+v, found %v; want the child with a non-empty Path and Parent %d", sleeper, found, os.Getpid())
	}

	// The threads are read one after another, so an unlocked goroutine could move to a thread already read as asleep.
	// Locked, it reads its own thread while that thread runs.
	runtime.LockOSThread()
	if !HasRunnableThread(os.Getpid()) {
		t.Error("HasRunnableThread(own pid) = false; want true, as the calling thread runs")
	}
	runtime.UnlockOSThread()
	// A loaded machine may start the child late, so poll until it sleeps.
	for deadline := time.Now().Add(time.Minute); HasRunnableThread(childPID); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("HasRunnableThread(sleeping child %d) stayed true; want false", childPID)
		}
	}

	childTree, err := TreeSample(childPID)
	if err != nil {
		t.Fatalf("TreeSample(child pid): %v", err)
	}
	if _, found := find(childTree, childPID); !found {
		t.Errorf("TreeSample(child pid) = %+v; want it to hold the child", childTree)
	}
	if _, found := find(childTree, os.Getpid()); found {
		t.Errorf("TreeSample(child pid) = %+v; want it not to hold the test process", childTree)
	}

	listed, err := ListProcesses()
	if err != nil {
		t.Fatalf("ListProcesses: %v", err)
	}
	findListed := func(pid int) (Process, bool) {
		for _, process := range listed {
			if process.PID == pid {
				return process, true
			}
		}
		return Process{}, false
	}
	wantStart, ok := StartTime(childPID)
	if !ok {
		t.Fatalf("StartTime(child pid) unreadable")
	}
	workingDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("os.Getwd: %v", err)
	}
	if workingDir, err = filepath.EvalSymlinks(workingDir); err != nil {
		t.Fatalf("EvalSymlinks(working directory): %v", err)
	}
	sleeper, found := findListed(childPID)
	if !found || sleeper.StartTime != wantStart || filepath.Base(sleeper.Exe) != "sleep" || sleeper.Cwd != workingDir || !slices.Equal(sleeper.Argv, []string{"sleep", "30"}) {
		t.Errorf("ListProcesses child = %+v, found %v; want start time %q, an Exe based sleep, Cwd %q and Argv [sleep 30]", sleeper, found, wantStart, workingDir)
	}
	if selfListed, found := findListed(os.Getpid()); !found || selfListed.Exe != executable {
		t.Errorf("ListProcesses test process = %+v, found %v; want Exe %q", selfListed, found, executable)
	}

	ownCgroup, ok := readCgroupV2Path(selfCgroupFile)
	if !ok {
		t.Fatalf("readCgroupV2Path(%s) unreadable; want the test process's cgroup v2 path", selfCgroupFile)
	}
	for _, cgroup := range []string{ownCgroup, path.Dir(ownCgroup)} {
		held, err := ResidentInCgroup(cgroup)
		if err != nil {
			t.Fatalf("ResidentInCgroup(%q): %v", cgroup, err)
		}
		if self, found := find(held, os.Getpid()); !found || self.Path != executable || self.RSS <= 0 || self.Parent != os.Getppid() {
			t.Errorf("ResidentInCgroup(%q) test process = %+v, found %v; want Path %q, RSS above zero and Parent %d", cgroup, self, found, executable, os.Getppid())
		}
		if sleeper, found := find(held, childPID); !found || sleeper.Parent != os.Getpid() {
			t.Errorf("ResidentInCgroup(%q) child = %+v, found %v; want the child with Parent %d", cgroup, sleeper, found, os.Getpid())
		}
	}
	if held, err := ResidentInCgroup(ownCgroup + "/lym-no-such-child"); err != nil || len(held) != 0 {
		t.Errorf("ResidentInCgroup(a cgroup no process is in) = %+v, %v; want no process and no error", held, err)
	}
	held, err := ResidentInCgroup("/")
	if err != nil {
		t.Fatalf("ResidentInCgroup(/): %v", err)
	}
	if _, found := find(held, os.Getpid()); !found {
		t.Errorf("ResidentInCgroup(/) lists %d processes without the test process; want it listed below the root", len(held))
	}
	// A cgroup whose path is a bare prefix of the test process's own is a sibling, which holds none of it.
	if len(path.Base(ownCgroup)) > 1 {
		sibling := ownCgroup[:len(ownCgroup)-1]
		held, err := ResidentInCgroup(sibling)
		if err != nil {
			t.Fatalf("ResidentInCgroup(%q): %v", sibling, err)
		}
		if _, found := find(held, os.Getpid()); found {
			t.Errorf("ResidentInCgroup(%q) lists the test process of %q; want a shared name prefix not to count", sibling, ownCgroup)
		}
	}

	if parent, ok := ParentPID(childPID); !ok || parent != os.Getpid() {
		t.Errorf("ParentPID(child pid) = %d, %v; want %d, true", parent, ok, os.Getpid())
	}
	if parent, ok := ParentPID(os.Getpid()); !ok || parent != os.Getppid() {
		t.Errorf("ParentPID(own pid) = %d, %v; want %d, true", parent, ok, os.Getppid())
	}
	if parent, ok := ParentPID(0); ok {
		t.Errorf("ParentPID(0) = %d, true; want false", parent)
	}

	tests := []struct {
		name string
		pid  int
		want bool
	}{
		{"parent is an ancestor", os.Getppid(), true},
		{"the process itself is not", os.Getpid(), false},
		{"a child is not", childPID, false},
		// Pids above the kernel's pid_max (at most 2^22) never exist.
		{"a pid past the kernel maximum is not", 1 << 30, false},
	}
	for _, tt := range tests {
		if got := IsAncestor(tt.pid); got != tt.want {
			t.Errorf("IsAncestor(%d) (%s) = %v; want %v", tt.pid, tt.name, got, tt.want)
		}
	}

	findStat := func(pid int) (StatEntry, bool) {
		stats, err := ListStats()
		if err != nil {
			t.Fatalf("ListStats: %v", err)
		}
		for _, entry := range stats {
			if entry.PID == pid {
				return entry, true
			}
		}
		return StatEntry{}, false
	}
	ownSession, err := unix.Getsid(0)
	if err != nil {
		t.Fatalf("Getsid(0): %v", err)
	}
	stat, found := findStat(childPID)
	if !found || stat.PPID != os.Getpid() || stat.SessionID != ownSession || stat.StartTime == "" || stat.StartTime != wantStart || stat.Zombie {
		t.Errorf("ListStats child = %+v, found %v; want PPID %d, session %d, start time %q and no zombie", stat, found, os.Getpid(), ownSession, wantStart)
	}

	// The kernel names a process after the file it was started from, so this one's stat line holds a space and parentheses.
	link := filepath.Join(t.TempDir(), "sl) e(ep")
	if err := os.Symlink("/bin/sh", link); err != nil {
		t.Fatalf("Symlink(%s): %v", link, err)
	}
	named := exec.Command(link, "-c", "read line")
	// The open pipe keeps the shell reading.
	if _, err := named.StdinPipe(); err != nil {
		t.Fatalf("StdinPipe: %v", err)
	}
	if err := named.Start(); err != nil {
		t.Fatalf("start %s: %v", link, err)
	}
	t.Cleanup(func() {
		_ = named.Process.Kill()
		_ = named.Wait()
	})
	if stat, found := findStat(named.Process.Pid); !found || stat.PPID != os.Getpid() || stat.SessionID != ownSession {
		t.Errorf("ListStats child named %q = %+v, found %v; want PPID %d and session %d", filepath.Base(link), stat, found, os.Getpid(), ownSession)
	}

	if err := SignalProcess(childPID, false); err != nil {
		t.Fatalf("SignalProcess(child pid, false): %v", err)
	}
	// The signal is delivered asynchronously, so poll until the unwaited child reads as a zombie.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if stat, found := findStat(childPID); found && stat.Zombie {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("ListStats never read the signalled child %d as a zombie", childPID)
		}
	}

	_ = child.Process.Kill()
	_ = child.Wait()
	if parent, ok := ParentPID(childPID); ok {
		t.Errorf("ParentPID(waited-on child pid) = %d, true; want false", parent)
	}
	if err := SignalProcess(childPID, true); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("SignalProcess(reaped pid, true) = %v; want ESRCH", err)
	}
	if err := SignalGroup(childPID, false); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("SignalGroup(reaped pid, false) = %v; want ESRCH", err)
	}
}

// awaitReaped returns once pid no longer answers a signal.
// An exited child answers signals only until its parent has waited on it.
func awaitReaped(t *testing.T, pid int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); IsAlive(pid); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("child %d was never reaped", pid)
		}
	}
}

func TestReap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	child := exec.Command("true")
	if err := child.Start(); err != nil {
		t.Fatalf("start true: %v", err)
	}
	Reap(child)
	awaitReaped(t, child.Process.Pid)
}

// TestReapInheritedChildren is not parallel.
// It waits on every child of the test process, and a parallel test's own child would race that wait.
func TestReapInheritedChildren(t *testing.T) {
	tiergate.Require(t, 0)

	exited := exec.Command("true")
	running := exec.Command("sleep", "30")
	for _, child := range []*exec.Cmd{exited, running} {
		if err := child.Start(); err != nil {
			t.Fatalf("start %v: %v", child.Args, err)
		}
	}
	t.Cleanup(func() { _ = running.Process.Kill() })
	for deadline := time.Now().Add(5 * time.Second); IsRunning(exited.Process.Pid); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("child %d never exited", exited.Process.Pid)
		}
	}

	pids, err := ReapInheritedChildren()
	if err != nil {
		t.Fatalf("ReapInheritedChildren() error = %v", err)
	}
	for _, child := range []*exec.Cmd{exited, running} {
		if !slices.Contains(pids, child.Process.Pid) {
			t.Errorf("ReapInheritedChildren() = %v; want it to hold child %d", pids, child.Process.Pid)
		}
	}
	awaitReaped(t, exited.Process.Pid)
	if err := SignalProcess(running.Process.Pid, true); err != nil {
		t.Fatalf("SignalProcess(running child, true): %v", err)
	}
	awaitReaped(t, running.Process.Pid)
}

func TestHideWindowIsNoop(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cmd := exec.Command("true")
	HideWindow(cmd)

	if cmd.SysProcAttr != nil {
		t.Errorf("HideWindow(cmd) set SysProcAttr; want nil")
	}
}

func TestDetachSetsSetsid(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cmd := exec.Command("true")
	Detach(cmd)

	if cmd.SysProcAttr == nil {
		t.Fatal("cmd.SysProcAttr is nil")
	}
	if cmd.SysProcAttr.Setsid != true {
		t.Errorf("Detach(cmd) Setsid = %v; want true", cmd.SysProcAttr.Setsid)
	}
}
