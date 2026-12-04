// hostprocesses_linux_test.go covers the search for a hub's processes and a lock's holder over a fake proc tree.

package areaengine_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/testkit/prockit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestHostProcesses covers which processes count as a hub's own outside its area, and who holds a recorded lock.
func TestHostProcesses(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		hubRoot = "/srv/hub"
		hubKey  = "lym-hub-0123abcd"
		lym     = "/opt/bin/lym"
	)
	session := prockit.Recording(t, "cgroup-session-scope.txt")
	paneScope := prockit.Recording(t, "cgroup-area-pane-scope.txt")
	otherScope := prockit.Recording(t, "cgroup-other-area-scope.txt")

	t.Run("HostProcesses", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		processes := []struct {
			pid, cwd, exe, cgroup string
		}{
			{"100", hubRoot + "/main", lym, session},
			{"101", hubRoot, lym, session},
			{"102", hubRoot, lym, otherScope},
			{"200", hubRoot + "-other", lym, session},
			{"300", hubRoot, "/opt/bin/foreign", session},
			{"400", hubRoot, lym, paneScope},
			{"500", hubRoot, lym, session},
		}
		for _, process := range processes {
			prockit.WriteEntry(t, root, process.pid, "", process.cgroup)
			prockit.WriteLinks(t, root, process.pid, process.cwd, process.exe)
		}
		// A process that ended during the scan has no working directory left.
		prockit.WriteEntry(t, root, "600", "", session)
		isLym := func(exe string) bool { return strings.HasSuffix(readLink(t, exe), "/lym") }

		got, err := areaengine.Proc{Root: root}.HostProcesses(hubRoot, hubKey, []int{500}, isLym)
		want := []int{100, 101, 102}
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("HostProcesses(%q) = %v, %v; want %v, nil", hubRoot, got, err, want)
		}
	})

	// The recording holds an exclusive flock of process 3549159 on device 103:02 inode 8914765.
	// It also holds a POSIX write lock on inode 41943321 of the same device.
	const device = 0x10302
	lockTests := []struct {
		name    string
		inode   uint64
		wantPID int
		want    bool
	}{
		{"HeldFlock", 8914765, 3549159, true},
		{"InodeWithNoLock", 8914766, 0, false},
		{"PosixLockIsNoFlock", 41943321, 0, false},
	}
	for _, tt := range lockTests {
		t.Run("LockHolder_"+tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeFile(t, filepath.Join(root, "locks"), prockit.Recording(t, "locks.txt"))
			pid, found, err := areaengine.Proc{Root: root}.LockHolder(device, tt.inode)
			if err != nil || pid != tt.wantPID || found != tt.want {
				t.Errorf("LockHolder(%#x, %d) = %d, %v, %v; want %d, %v, nil", device, tt.inode, pid, found, err, tt.wantPID, tt.want)
			}
		})
	}
}

// readLink returns the target of the symbolic link at path.
func readLink(t *testing.T, path string) string {
	t.Helper()
	target, err := os.Readlink(path)
	if err != nil {
		t.Fatalf("Readlink(%s) = %v; want nil", path, err)
	}
	return target
}
