// areacapper_linux_test.go covers how an installed area capper takes the place of the user manager for the memory caps.
// It runs not in parallel, since it installs the process-wide capper.

package proc_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// recordingCapper is an AreaCapper that records its calls and answers a cgroup.
type recordingCapper struct {
	// answer is the cgroup CapMemory answers; empty answers the cgroup of the pid it is asked about.
	answer string
	// markerPath is a file CapMemory writes before it answers, empty to write none.
	markerPath string

	mu       sync.Mutex
	capped   []string
	killed   []string
	answered []string
}

func (c *recordingCapper) CapMemory(pid int, limit int64, kind string) (string, error) {
	cgroup := c.answer
	if cgroup == "" {
		listing, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cgroup")
		if err != nil {
			return "", err
		}
		cgroup = strings.TrimPrefix(strings.TrimSpace(string(listing)), "0::")
	}
	if c.markerPath != "" {
		if err := os.WriteFile(c.markerPath, nil, 0o600); err != nil {
			return "", err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.capped = append(c.capped, kind+" "+strconv.FormatInt(limit, 10))
	c.answered = append(c.answered, cgroup)
	return cgroup, nil
}

func (c *recordingCapper) KillScope(cgroup string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.killed = append(c.killed, cgroup)
	return nil
}

func installCapper(t *testing.T, capper proc.AreaCapper) {
	t.Helper()
	proc.InstallAreaCapper(capper)
	t.Cleanup(func() { proc.InstallAreaCapper(nil) })
}

// TestAreaCapper is not parallel: it installs the process-wide capper and removes it in cleanup.
func TestAreaCapper(t *testing.T) {
	tiergate.Require(t, 1)

	t.Run("TheCommandRunsOnlyAfterTheCapperCappedIt", func(t *testing.T) {
		marker := filepath.Join(t.TempDir(), "capped")
		capper := &recordingCapper{markerPath: marker}
		installCapper(t, capper)

		killed, err := proc.RunMemoryCapped(exec.Command("test", "-e", marker), testMemoryCap)
		if killed || err != nil {
			t.Errorf("RunMemoryCapped(test -e marker) = killed %v, %v; want the command to find the marker the capper wrote and succeed", killed, err)
		}
		if want := []string{"run " + strconv.Itoa(testMemoryCap)}; !slices.Equal(capper.capped, want) {
			t.Errorf("capper was asked %q; want %q", capper.capped, want)
		}
	})

	t.Run("AKilledCommandHasTheCapperKillItsScope", func(t *testing.T) {
		capper := &recordingCapper{}
		installCapper(t, capper)

		killed, err := proc.RunMemoryCapped(exec.Command("sh", "-c", "kill -9 $$"), testMemoryCap)
		if !killed || err == nil {
			t.Errorf("RunMemoryCapped(a command that kills itself) = killed %v, %v; want killed and an error", killed, err)
		}
		if len(capper.answered) != 1 || !slices.Equal(capper.killed, capper.answered) {
			t.Errorf("capper killed %q; want the one cgroup it answered, %q", capper.killed, capper.answered)
		}
	})

	t.Run("CapProcessMemoryAsksTheCapperAndRunsNoBusctl", func(t *testing.T) {
		const answer = "area.slice/lym-area-pane-4242.scope"
		capper := &recordingCapper{answer: answer}
		installCapper(t, capper)
		// With no PATH any lookup of busctl or systemd-run fails, so the call can only succeed through the capper.
		t.Setenv("PATH", "")

		cgroup, err := proc.CapProcessMemory(4242, "ignored.scope", testMemoryCap)
		if cgroup != answer || err != nil {
			t.Errorf("CapProcessMemory(4242) = %q, %v; want %q", cgroup, err, answer)
		}
		if want := []string{"pane " + strconv.Itoa(testMemoryCap)}; !slices.Equal(capper.capped, want) {
			t.Errorf("capper was asked %q; want %q", capper.capped, want)
		}
	})
}
