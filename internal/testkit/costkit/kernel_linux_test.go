// kernel_linux_test.go checks the kernel counts on Linux: an orphan the binary adopts is reaped and its I/O counted.
// A child a test started is left for its own Wait.
// It spawns a shell, its orphan and a child it waits for late.

package costkit_test

import (
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testcost"
	"github.com/Knatte18/loomyard/internal/testkit/costkit"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
)

// orphanMebibytes is how many MiB the orphan copies;
// it lies far above what the shell and the late child read or write.
const orphanMebibytes = 8

// checkKernelCounts checks that the kernel counts take in an orphan the binary adopts, while it measures.
// A handle on the orphan, such as a liveness probe opens, does not keep it from its reap.
// A child the test started and waits for late is left for its own Wait.
func checkKernelCounts(t *testing.T) {
	t.Helper()
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not found on PATH")
	}
	if _, err := exec.LookPath("dd"); err != nil {
		t.Skip("dd not found on PATH")
	}
	before := costkit.Snapshot()
	if before.Kernel == nil {
		t.Fatalf("Snapshot() = %+v; want kernel counts on Linux", before)
	}

	// The late child exits at once and stays unreaped until its Wait below,
	// so the pass that reaps the orphan sees it exited and must leave it.
	late := execkit.Command(shell, "-c", "exit 0")
	if err := late.Start(); err != nil {
		t.Fatalf("start %v: %v", late.Args, err)
	}
	awaitZombie(t, late.Process.Pid)

	// The shell exits at once and leaves the orphan running, which the binary adopts and reaps once it exits.
	// The orphan waits for a line on descriptor 3 before it copies, so the handle below is open before it exits.
	// A background job's stdin is /dev/null, so the pipe comes on a descriptor of its own.
	// dd copies through plain read and write calls, which the kernel's I/O counters count.
	copied := int64(orphanMebibytes << 20)
	script := "(read go <&3; dd if=/dev/zero of=/dev/null bs=1048576 count=" + strconv.Itoa(orphanMebibytes) + ") >/dev/null 2>&1 & echo $!"
	orphaning := execkit.Command(shell, "-c", script)
	gate, release, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	t.Cleanup(func() { release.Close() })
	orphaning.ExtraFiles = []*os.File{gate}
	printed, err := orphaning.Output()
	gate.Close()
	if err != nil {
		t.Fatalf("%v: %v", orphaning.Args, err)
	}
	orphanPID, err := strconv.Atoi(strings.TrimSpace(string(printed)))
	if err != nil {
		t.Fatalf("%v printed %q; want the orphan's pid", orphaning.Args, printed)
	}
	handle, err := os.FindProcess(orphanPID)
	if err != nil {
		t.Fatalf("FindProcess(%d): %v", orphanPID, err)
	}
	if _, err := release.Write([]byte("go\n")); err != nil {
		t.Fatalf("release the orphan: %v", err)
	}
	release.Close()

	got := awaitCost(t, func(cost testcost.Cost) bool {
		return cost.Kernel != nil && cost.Kernel.ReadBytes >= before.Kernel.ReadBytes+copied
	})
	runtime.KeepAlive(handle)
	if got.Kernel.WriteBytes < before.Kernel.WriteBytes+copied || got.Kernel.MinorFaults <= before.Kernel.MinorFaults {
		t.Errorf("Snapshot() kernel counts %+v after %+v; want the orphan's %d written bytes and its page faults added",
			*got.Kernel, *before.Kernel, copied)
	}

	if err := late.Wait(); err != nil {
		t.Errorf("Wait() of a child the test started = %v; want nil, since the kit reaps only adopted orphans", err)
	}
}

// awaitZombie waits until pid has exited unreaped, and fails the test when the wait passes its deadline.
func awaitZombie(t *testing.T, pid int) {
	t.Helper()
	for deadline := time.Now().Add(countDeadline); !proc.IsZombie(pid); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("process %d did not exit unreaped within %s", pid, countDeadline)
		}
	}
}
