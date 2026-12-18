// kernel_linux.go reads the counts Linux keeps of the test binary's I/O and its children's faults and switches.
// It also makes the binary a child subreaper and reaps the orphans it adopts, so their figures join the binary's.

package costkit

import (
	"bytes"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testcost"
)

const (
	// selfIOPath holds the I/O counters of this process and of every child it reaped.
	selfIOPath = "/proc/self/io"
	// procDir holds one directory per process.
	procDir = "/proc"
	// taskDir and childrenFile name, under a process's /proc directory, the file that lists one thread's children.
	taskDir      = "task"
	childrenFile = "children"
)

// The names /proc/self/io gives the counters of KernelCounts.
const (
	readBytesField  = "rchar"
	writeBytesField = "wchar"
	readCallsField  = "syscr"
	writeCallsField = "syscw"
)

var (
	// The page faults and context switches of the discounted builds.
	buildMinorFaults         atomic.Int64
	buildMajorFaults         atomic.Int64
	buildVoluntarySwitches   atomic.Int64
	buildInvoluntarySwitches atomic.Int64

	// adoptOnce makes the binary a subreaper at most once, and subreaper is set once it is one.
	adoptOnce sync.Once
	subreaper atomic.Bool
	// reapMu guards reaping, which is set while a measurement runs, and keeps two passes from reaping at once.
	reapMu  sync.Mutex
	reaping bool
)

// init keeps the main goroutine on the main thread, which then runs no other goroutine.
// The kernel hands an orphan to the subreaper's first live thread, the main thread,
// so every other child of the main thread is one the main goroutine forked.
// A test runs on a goroutine of its own, so no child a test starts is the main thread's.
func init() {
	runtime.LockOSThread()
}

// kernelCounts returns the binary's I/O counters and its reaped children's page faults and context switches.
// The faults and switches of the discounted builds are taken off.
// It returns nil when /proc/self/io cannot be read.
func kernelCounts() *testcost.KernelCounts {
	data, err := os.ReadFile(selfIOPath)
	if err != nil {
		return nil
	}
	counters := map[string]int64{}
	for line := range bytes.Lines(data) {
		name, value, found := bytes.Cut(line, []byte(":"))
		if !found {
			continue
		}
		if number, err := strconv.ParseInt(string(bytes.TrimSpace(value)), 10, 64); err == nil {
			counters[string(name)] = number
		}
	}
	var children syscall.Rusage
	// getrusage fails only for an unknown who or a bad address, neither of which this call can pass.
	_ = syscall.Getrusage(syscall.RUSAGE_CHILDREN, &children)
	return &testcost.KernelCounts{
		ReadBytes:           counters[readBytesField],
		WriteBytes:          counters[writeBytesField],
		ReadCalls:           counters[readCallsField],
		WriteCalls:          counters[writeCallsField],
		MinorFaults:         max(0, int64(children.Minflt)-buildMinorFaults.Load()),
		MajorFaults:         max(0, int64(children.Majflt)-buildMajorFaults.Load()),
		VoluntarySwitches:   max(0, int64(children.Nvcsw)-buildVoluntarySwitches.Load()),
		InvoluntarySwitches: max(0, int64(children.Nivcsw)-buildInvoluntarySwitches.Load()),
	}
}

// discountBuildKernel takes the page faults and context switches of build, and of its waited children, off the run's.
func discountBuildKernel(build *os.ProcessState) {
	usage, ok := build.SysUsage().(*syscall.Rusage)
	if !ok {
		return
	}
	buildMinorFaults.Add(int64(usage.Minflt))
	buildMajorFaults.Add(int64(usage.Majflt))
	buildVoluntarySwitches.Add(int64(usage.Nvcsw))
	buildInvoluntarySwitches.Add(int64(usage.Nivcsw))
}

// startReaping reaps the orphans the binary adopts on every child's exit until stopReaping.
// The first call makes the binary a child subreaper.
// Where the kernel lists no thread's children, a pass cannot find the exited orphans,
// so the binary stays no subreaper and an orphan goes to whichever process adopts it.
// A prctl that fails says so on stderr.
func startReaping() {
	adoptOnce.Do(func() {
		if _, err := os.Stat(mainThreadChildren()); err != nil {
			return
		}
		exits := make(chan os.Signal, 1)
		signal.Notify(exits, syscall.SIGCHLD)
		if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
			signal.Stop(exits)
			fmt.Fprintf(os.Stderr, "costkit: orphans go uncounted, since the binary could not become a child subreaper: %v\n", err)
			return
		}
		subreaper.Store(true)
		go func() {
			for range exits {
				reapAdoptedOrphans()
			}
		}()
	})
	reapMu.Lock()
	reaping = subreaper.Load()
	reapMu.Unlock()
}

// stopReaping reaps the orphans that have exited and stops reaping.
// The main goroutine may then start children of the main thread, which only their own Wait reaps.
// The binary stays a subreaper, so an orphan that exits later stays unreaped until the binary exits.
func stopReaping() {
	reapAdoptedOrphans()
	reapMu.Lock()
	reaping = false
	reapMu.Unlock()
}

// reapAdoptedOrphans reaps every exited child of the main thread, each an orphan the binary adopted.
// It does nothing while no measurement runs, and reads no child list while no child has exited.
func reapAdoptedOrphans() {
	reapMu.Lock()
	defer reapMu.Unlock()
	if !reaping {
		return
	}
	var exited unix.Siginfo
	err := unix.Waitid(unix.P_ALL, 0, &exited, unix.WEXITED|unix.WNOHANG|unix.WNOWAIT, nil)
	if err != nil || exited.Signo != int32(syscall.SIGCHLD) {
		return
	}
	listed, err := os.ReadFile(mainThreadChildren())
	if err != nil {
		return
	}
	for _, field := range bytes.Fields(listed) {
		pid, err := strconv.Atoi(string(field))
		if err != nil || !proc.IsZombie(pid) {
			continue
		}
		var status unix.WaitStatus
		_, _ = unix.Wait4(pid, &status, unix.WNOHANG, nil)
	}
}

// mainThreadChildren returns the path of the file that lists the main thread's children.
func mainThreadChildren() string {
	pid := strconv.Itoa(os.Getpid())
	return filepath.Join(procDir, pid, taskDir, pid, childrenFile)
}
