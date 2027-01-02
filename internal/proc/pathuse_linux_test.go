// pathuse_linux_test.go covers by which kinds of use a live process holds a path.

package proc

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestPathsInUse_FindsThePathsALiveProcessUses(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	base := t.TempDir()
	dir := func(name string) string {
		path := filepath.Join(base, name)
		if err := os.Mkdir(path, 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	workingDir, openFile, executable := dir("cwd"), dir("open"), dir("exe")
	unused, sibling := dir("unused"), dir("cwd-sibling")
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(sleep)
	if err != nil {
		t.Fatal(err)
	}
	// The copy is run under the name of the program, which a multi-call binary picks its applet by.
	copied := filepath.Join(executable, "sleep")
	// No process forks while the copy is open for writing:
	// a child forked then holds the write until it execs, and a start of the copy fails with "text file busy".
	syscall.ForkLock.RLock()
	err = os.WriteFile(copied, program, 0o755)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	held, err := os.Create(filepath.Join(openFile, "held"))
	if err != nil {
		t.Fatal(err)
	}
	inWorkingDir := exec.Command(sleep, "300")
	inWorkingDir.Dir = workingDir
	startWithEnv(t, inWorkingDir)
	withOpenFile := exec.Command(sleep, "300")
	withOpenFile.ExtraFiles = []*os.File{held}
	startWithEnv(t, withOpenFile)
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	startWithEnv(t, exec.Command(copied, "300"))

	got, err := PathsInUse([]string{workingDir, openFile, executable, unused, sibling})

	want := map[string]bool{workingDir: true, openFile: true, executable: true}
	if err != nil || !maps.Equal(got, want) {
		t.Errorf("PathsInUse() = %v, %v; want %v", got, err, want)
	}
}
