// farm_linux.go starts a farm server, or its start script, in namespaces of its own.

package lymbin

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/logger"
)

// farmPipeWaitDelay bounds how long Wait goes on reading a started process's output after the process exited.
const farmPipeWaitDelay = 10 * time.Second

// StartFarm starts argv, a built farm server or its start script, with stdin fed to it and its stderr in stderr.
// The process runs in a new session, so it has no controlling terminal.
// It also runs in an unprivileged user and mount namespace mapped to the test's uid.
// It holds CAP_SYS_ADMIN and CAP_NET_ADMIN there as ambient capabilities,
// so it and what it execs can mount in that namespace and make network namespaces whose loopback they bring up.
// A host that refuses an unprivileged user namespace fails the test.
// The test may wait on the returned command; cleanup ends a process it did not wait on and checks that it exited.
func StartFarm(tb testing.TB, argv []string, stdin []byte, stderr io.Writer) *exec.Cmd {
	tb.Helper()
	return startFarmIn(tb, argv, stdin, stderr, &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getuid(), HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getgid(), HostID: os.Getgid(), Size: 1}},
		// A non-zero uid loses every other capability at its first exec.
		AmbientCaps: []uintptr{unix.CAP_SYS_ADMIN, unix.CAP_NET_ADMIN},
	})
}

// StartFarmAsNamespaceRoot starts argv as StartFarm does, except that the process is uid and gid 0 of its user namespace.
// It holds every capability there, and may write that namespace's sysctls, such as user.max_user_namespaces.
func StartFarmAsNamespaceRoot(tb testing.TB, argv []string, stdin []byte, stderr io.Writer) *exec.Cmd {
	tb.Helper()
	return startFarmIn(tb, argv, stdin, stderr, &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
	})
}

// startFarmIn starts argv in a new session with attributes, and ends it with the test.
func startFarmIn(tb testing.TB, argv []string, stdin []byte, stderr io.Writer, attributes *syscall.SysProcAttr) *exec.Cmd {
	tb.Helper()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.Stderr = stderr
	cmd.WaitDelay = farmPipeWaitDelay
	attributes.Setsid = true
	cmd.SysProcAttr = attributes
	if err := cmd.Start(); err != nil {
		tb.Fatalf("lymbin: start %v; the test needs a host that allows an unprivileged user namespace: %v", argv, err)
	}
	logger.Info("lymbin: started a farm process", "argv", argv, "pid", cmd.Process.Pid)
	tb.Cleanup(func() {
		if cmd.ProcessState != nil {
			return
		}
		// The process leads its session, so its group takes the whole tree it started.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		err := cmd.Wait()
		if cmd.ProcessState == nil {
			tb.Errorf("lymbin: the farm process %d did not exit: %v", cmd.Process.Pid, err)
		}
		logger.Info("lymbin: ended a farm process", "pid", cmd.Process.Pid)
	})
	return cmd
}
