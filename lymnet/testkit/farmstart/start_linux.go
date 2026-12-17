// start_linux.go starts a farm server in a user and mount namespace mapped to the test's uid.
// It also starts one as the test's own user with no capability.

package farmstart

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/lymnet/spawn"
)

// farmPipeWaitDelay bounds how long Wait goes on reading a started process's output after the process exited.
const farmPipeWaitDelay = 10 * time.Second

// farmProcess names a started farm process in its log lines.
const farmProcess = "farmstart: farm process"

// StartFarm starts argv, an installed farm server or a program that starts one, with stdin fed to it.
// Its stderr goes to stderr.
// The process runs in a new session, so it has no controlling terminal.
// It also runs in an unprivileged user and mount namespace mapped to the test's uid.
// It holds CAP_SYS_ADMIN, CAP_NET_ADMIN and CAP_SYS_RESOURCE there as ambient capabilities.
// So it and what it execs can mount in that namespace and make network namespaces whose loopback they bring up.
// They can also write that namespace's sysctls, such as user.max_user_namespaces.
// A host that refuses an unprivileged user namespace fails the test.
// The test may wait on the returned command; cleanup ends a process it did not wait on and checks that it exited.
func StartFarm(tb testing.TB, argv []string, stdin []byte, stderr io.Writer) *exec.Cmd {
	tb.Helper()
	return startFarmProcess(tb, argv, stdin, stderr, &syscall.SysProcAttr{
		Setsid:      true,
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getuid(), HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getgid(), HostID: os.Getgid(), Size: 1}},
		// A non-zero uid loses every other capability at its first exec.
		AmbientCaps: []uintptr{unix.CAP_SYS_ADMIN, unix.CAP_NET_ADMIN, unix.CAP_SYS_RESOURCE},
	})
}

// StartUnprivilegedFarm starts argv, an installed farm server or a program that starts one, with stdin fed to it.
// Its stderr goes to stderr.
// The process runs in a new session, so it has no controlling terminal.
// It runs as the test's own user in the test's namespaces and holds no capability.
// That is how a farm machine's unprivileged farm user starts its server.
// The test may wait on the returned command; cleanup ends a process it did not wait on and checks that it exited.
func StartUnprivilegedFarm(tb testing.TB, argv []string, stdin []byte, stderr io.Writer) *exec.Cmd {
	tb.Helper()
	return startFarmProcess(tb, argv, stdin, stderr, &syscall.SysProcAttr{Setsid: true})
}

// startFarmProcess starts argv with attributes, stdin fed to it and its stderr in stderr, and ends it at cleanup.
func startFarmProcess(tb testing.TB, argv []string, stdin []byte, stderr io.Writer, attributes *syscall.SysProcAttr) *exec.Cmd {
	tb.Helper()
	cmd := spawn.Command(context.Background(), argv[0], argv[1:]...)
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.Stderr = stderr
	cmd.WaitDelay = farmPipeWaitDelay
	cmd.SysProcAttr = attributes
	if err := spawn.Start(cmd, farmProcess); err != nil {
		if attributes.Cloneflags&syscall.CLONE_NEWUSER != 0 {
			tb.Fatalf("farmstart: start %v; the test needs a host that allows an unprivileged user namespace: %v", argv, err)
		}
		tb.Fatalf("farmstart: start %v: %v", argv, err)
	}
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
		err := spawn.Wait(cmd, farmProcess)
		if cmd.ProcessState == nil {
			tb.Errorf("farmstart: the farm process %d did not exit: %v", cmd.Process.Pid, err)
		}
	})
}
