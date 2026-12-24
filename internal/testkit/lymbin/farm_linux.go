// farm_linux.go starts a farm server in a user and mount namespace mapped to the test's uid.
// It also starts one as the test's own user with no capability.

package lymbin

import (
	"io"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/testkit/costkit"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/peerservice"
)

// farmPipeWaitDelay bounds how long Wait goes on reading a started process's output after the process exited.
const farmPipeWaitDelay = 10 * time.Second

// FarmServerAt returns the end that hands farm connections to the farm server whose status directory is statusDir.
func FarmServerAt(statusDir string) peerservice.FarmEnd {
	return farmserve.FarmServer{StatusDirs: []string{statusDir}}
}

// StartFarm starts argv, a built farm server or a program that starts one, with its stderr in stderr.
// The process runs in a new session, so it has no controlling terminal.
// It also runs in an unprivileged user and mount namespace mapped to the test's uid.
// It holds CAP_SYS_ADMIN, CAP_NET_ADMIN and CAP_SYS_RESOURCE there as ambient capabilities.
// So it and what it execs can mount in that namespace and make network namespaces whose loopback they bring up.
// They can also write that namespace's sysctls, such as user.max_user_namespaces.
// A host that refuses an unprivileged user namespace fails the test.
// The test may wait on the returned command; cleanup ends a process it did not wait on and checks that it exited.
func StartFarm(tb testing.TB, argv []string, stderr io.Writer) *exec.Cmd {
	tb.Helper()
	return startFarmProcess(tb, argv, stderr, &syscall.SysProcAttr{
		Setsid:      true,
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getuid(), HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getgid(), HostID: os.Getgid(), Size: 1}},
		// A non-zero uid loses every other capability at its first exec.
		AmbientCaps: []uintptr{unix.CAP_SYS_ADMIN, unix.CAP_NET_ADMIN, unix.CAP_SYS_RESOURCE},
	})
}

// StartUnprivilegedFarm starts argv, a built farm server or a program that starts one.
// Its stderr goes to stderr.
// The process runs in a new session, so it has no controlling terminal.
// It runs as the test's own user in the test's namespaces and holds no capability.
// That is how a farm machine's unprivileged farm user starts its server.
// The test may wait on the returned command; cleanup ends a process it did not wait on and checks that it exited.
func StartUnprivilegedFarm(tb testing.TB, argv []string, stderr io.Writer) *exec.Cmd {
	tb.Helper()
	return startFarmProcess(tb, argv, stderr, &syscall.SysProcAttr{Setsid: true})
}

// startFarmProcess starts argv with attributes and its stderr in stderr, and ends it at cleanup.
func startFarmProcess(tb testing.TB, argv []string, stderr io.Writer, attributes *syscall.SysProcAttr) *exec.Cmd {
	tb.Helper()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stderr = stderr
	cmd.WaitDelay = farmPipeWaitDelay
	cmd.SysProcAttr = attributes
	costkit.CountProcess()
	if err := cmd.Start(); err != nil {
		if attributes.Cloneflags&syscall.CLONE_NEWUSER != 0 {
			tb.Fatalf("lymbin: start %v; the test needs a host that allows an unprivileged user namespace: %v", argv, err)
		}
		tb.Fatalf("lymbin: start %v: %v", argv, err)
	}
	logger.Info("lymbin: started a farm process", "argv", argv, "pid", cmd.Process.Pid)
	endFarmOnCleanup(tb, cmd)
	return cmd
}

// endFarmOnCleanup ends cmd's whole process group at cleanup unless the test waited on cmd, and checks that it exited.
func endFarmOnCleanup(tb testing.TB, cmd *exec.Cmd) {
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
}
