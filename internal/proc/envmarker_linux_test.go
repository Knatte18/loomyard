// envmarker_linux_test.go pins that PIDsWithEnv finds a process by a whole entry of its environment.
// It must do so even while the process starts a program.

package proc

import (
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestPIDsWithEnv_FindsTheProcessCarryingTheEntry(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	entry := "PROC_ENVMARKER_TEST=" + strconv.Itoa(os.Getpid())
	startWithEnv(t, exec.Command("sleep", "60"), entry+"0")
	// Each shell replaces itself without end, keeping its pid and environment,
	// so every scan is likely to meet some of them in the middle of an exec.
	const loop = `exec sh -c "$PROC_ENVMARKER_LOOP"`
	var want []int
	for range 8 {
		want = append(want, startWithEnv(t, exec.Command("sh", "-c", loop), entry, "PROC_ENVMARKER_LOOP="+loop))
	}
	slices.Sort(want)

	for scan := range 40 {
		pids, err := PIDsWithEnv(entry)

		if err != nil {
			t.Fatalf("PIDsWithEnv(%q) error = %v", entry, err)
		}
		slices.Sort(pids)
		if !slices.Equal(pids, want) {
			t.Fatalf("PIDsWithEnv(%q) in scan %d = %v; want %v, the processes whose entry matches whole", entry, scan, pids, want)
		}
	}

	name, value, _ := strings.Cut(entry, "=")
	byName, err := PIDsByEnv(name)
	if err != nil || len(byName) != len(want)+1 {
		t.Fatalf("PIDsByEnv(%q) = %v, %v; want each process that carries the variable", name, byName, err)
	}
	for _, pid := range want {
		if byName[pid] != value {
			t.Errorf("PIDsByEnv(%q)[%d] = %q; want %q", name, pid, byName[pid], value)
		}
	}
}

// startWithEnv starts cmd with entries on top of the test's own environment and returns its pid.
// The process ends at the test's cleanup.
func startWithEnv(t *testing.T, cmd *exec.Cmd, entries ...string) int {
	t.Helper()
	cmd.Env = append(os.Environ(), entries...)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", cmd.Path, err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return cmd.Process.Pid
}
