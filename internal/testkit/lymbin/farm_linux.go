// farm_linux.go starts a farm server, or its start script, in namespaces of its own.
// A non-root server is mapped to the test's uid.
// A root-mode server is mapped to the user's subordinate ranges.

package lymbin

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// farmPipeWaitDelay bounds how long Wait goes on reading a started process's output after the process exited.
const farmPipeWaitDelay = 10 * time.Second

// The files a root-mode farm's start reads and the programs it runs.
const (
	// shellPath runs the root-mode farm's start script.
	shellPath = "/bin/sh"
	// passwdPath is the account database the start script binds a copy over.
	passwdPath = "/etc/passwd"
	// subuidPath and subgidPath grant each user its subordinate uid and gid ranges.
	subuidPath = "/etc/subuid"
	subgidPath = "/etc/subgid"
	// The setuid programs that write a user namespace's maps from the subordinate ranges.
	newuidmapProgram = "newuidmap"
	newgidmapProgram = "newgidmap"
)

// rootFarmWaitScript is the first stage of a root-mode farm's start script, run by the shell in a fresh user namespace.
// It waits on descriptor 3 until the namespace's id maps are written.
// It then execs the second stage its first argument holds.
// The exec is what hands the second stage every capability in the namespace:
// a process gains them only at an exec made as the namespace's uid 0, which this stage was not yet when it started.
const rootFarmWaitScript = `read -r mapped <&3 || exit 1
exec 3<&-
stage=$1
shift
exec ` + shellPath + ` -c "$stage" lymbin-root-farm "$@"
`

// rootFarmMountScript is the second stage of a root-mode farm's start script.
// Its first arguments are the passwd copy and an empty stash directory.
// Then come the RAM root's parent, the toolchain parent and the dpkg directory.
// The server's command line follows.
// It lays a tmpfs over the RAM root's parent and one over the toolchain parent.
// It carries a dpkg directory below the toolchain parent over through the stash, so the server still reads it.
// It binds the passwd copy over the account database and execs the server.
const rootFarmMountScript = `set -e
passwd=$1 stash=$2 ramparent=$3 toolchains=$4 dpkg=$5
shift 5
mount -t tmpfs -o mode=0755 lymbin "$ramparent"
carried=
if [ -d "$dpkg" ]; then mount --bind "$dpkg" "$stash"; carried=yes; fi
mount -t tmpfs -o mode=0755 lymbin "$toolchains"
if [ -n "$carried" ]; then mkdir -p "$dpkg"; mount --bind "$stash" "$dpkg"; fi
mount --bind "$passwd" ` + passwdPath + `
exec "$@"
`

// StartFarm starts argv, a built farm server or its start script, with stdin fed to it and its stderr in stderr.
// The process runs in a new session, so it has no controlling terminal.
// It also runs in an unprivileged user and mount namespace mapped to the test's uid.
// It holds CAP_SYS_ADMIN, CAP_NET_ADMIN and CAP_SYS_RESOURCE there as ambient capabilities.
// So it and what it execs can mount in that namespace and make network namespaces whose loopback they bring up.
// They can also write that namespace's sysctls, such as user.max_user_namespaces.
// A host that refuses an unprivileged user namespace fails the test.
// The test may wait on the returned command; cleanup ends a process it did not wait on and checks that it exited.
func StartFarm(tb testing.TB, argv []string, stdin []byte, stderr io.Writer) *exec.Cmd {
	tb.Helper()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.Stderr = stderr
	cmd.WaitDelay = farmPipeWaitDelay
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:      true,
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getuid(), HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getgid(), HostID: os.Getgid(), Size: 1}},
		// A non-zero uid loses every other capability at its first exec.
		AmbientCaps: []uintptr{unix.CAP_SYS_ADMIN, unix.CAP_NET_ADMIN, unix.CAP_SYS_RESOURCE},
	}
	if err := cmd.Start(); err != nil {
		tb.Fatalf("lymbin: start %v; the test needs a host that allows an unprivileged user namespace: %v", argv, err)
	}
	logger.Info("lymbin: started a farm process", "argv", argv, "pid", cmd.Process.Pid)
	endFarmOnCleanup(tb, cmd)
	return cmd
}

// StartRootFarm starts argv, a built farm server given no test root, in its root mode, as uid 0 of a user namespace.
// stdin is fed to the server and its stderr goes to stderr.
// The namespace maps uid and gid 0 to the test's own, and the ids from 1 to the user's subordinate uid and gid ranges.
// So the server holds every capability in the namespace, and its run user is a second mapped uid it can hand files to.
// The run user's uid and gid are the highest id that both the uid and the gid map hold.
// Before the server starts, its start script runs in a mount namespace of the server's own.
// There it lays a tmpfs over the parent of the farm's RAM root and over the farm's toolchain parent.
// The host's dpkg directory stays readable there.
// It binds over the account database a copy of the host's that adds the run user, so the server creates no user.
// The process runs in a new session.
// The test may wait on the returned command; cleanup ends a process it did not wait on and checks that it exited.
// A host that grants the user no subordinate uid or gid range, or lacks newuidmap or newgidmap, skips the test.
// So does a calling thread under no_new_privs, as inside a sandboxed test run.
// There the kernel ignores the map programs' setuid bit and refuses their writes.
// A host that refuses the user namespace, or a map program that fails, fails it.
func StartRootFarm(tb testing.TB, argv []string, stdin []byte, stderr io.Writer) *exec.Cmd {
	tb.Helper()
	noNewPrivs, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0)
	if err != nil {
		tb.Fatalf("lymbin: read the test's no_new_privs flag: %v", err)
	}
	if noNewPrivs == 1 {
		tb.Skipf("lymbin: a root-mode farm needs the setuid %s and %s, which run without privilege under no_new_privs",
			newuidmapProgram, newgidmapProgram)
	}
	uids, gids := subordinateRanges(tb)
	runID := min(uids.size, gids.size)
	dir := tb.TempDir()
	passwd := filepath.Join(dir, "passwd")
	writeRunUserPasswd(tb, passwd, runID)
	stash := filepath.Join(dir, "dpkg")
	if err := os.Mkdir(stash, 0o755); err != nil {
		tb.Fatal(err)
	}

	mapped, mapWriter, err := os.Pipe()
	if err != nil {
		tb.Fatal(err)
	}
	// Closed unread on a failed map, so the waiting stage reads end of file and exits.
	defer mapWriter.Close()
	args := append([]string{
		"-c", rootFarmWaitScript, "lymbin-root-farm", rootFarmMountScript, passwd, stash,
		filepath.Dir(lymdirs.FarmRAMRootDir), lymdirs.FarmToolchainParent, filepath.Dir(lymdirs.FarmDpkgStatusFile),
	}, argv...)
	cmd := exec.Command(shellPath, args...)
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.Stderr = stderr
	cmd.WaitDelay = farmPipeWaitDelay
	cmd.ExtraFiles = []*os.File{mapped}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Cloneflags: syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS}
	startErr := cmd.Start()
	mapped.Close()
	if startErr != nil {
		tb.Fatalf("lymbin: start %v in a user namespace; the test needs a host that allows an unprivileged one: %v", argv, startErr)
	}
	logger.Info("lymbin: started a root-mode farm process", "argv", argv, "pid", cmd.Process.Pid)
	endFarmOnCleanup(tb, cmd)

	writeIDMap(tb, newuidmapProgram, cmd.Process.Pid, os.Getuid(), uids)
	writeIDMap(tb, newgidmapProgram, cmd.Process.Pid, os.Getgid(), gids)
	if _, err := mapWriter.Write([]byte("mapped\n")); err != nil {
		tb.Fatalf("lymbin: tell the root-mode farm's start script its maps are written: %v", err)
	}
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

// idRange is a subordinate id range: size ids from start.
type idRange struct {
	start, size int
}

// subordinateRanges returns the first subordinate uid and gid ranges the host grants the test's user.
// It skips the test, naming the cause, when either is missing or the programs that map them are not on PATH.
func subordinateRanges(tb testing.TB) (uids, gids idRange) {
	tb.Helper()
	for _, program := range []string{newuidmapProgram, newgidmapProgram} {
		if _, err := exec.LookPath(program); err != nil {
			tb.Skipf("lymbin: a root-mode farm needs %s, which is not on PATH: %v", program, err)
		}
	}
	account, err := user.Current()
	if err != nil {
		tb.Fatalf("lymbin: look up the test's user: %v", err)
	}
	for _, grant := range []struct {
		path string
		into *idRange
	}{{subuidPath, &uids}, {subgidPath, &gids}} {
		found, ok, err := readSubordinateRange(grant.path, account.Username, account.Uid)
		if err != nil {
			tb.Fatalf("lymbin: read %s: %v", grant.path, err)
		}
		if !ok {
			tb.Skipf("lymbin: a root-mode farm needs a subordinate range for the user %s in %s, which grants none",
				account.Username, grant.path)
		}
		*grant.into = found
	}
	return uids, gids
}

// readSubordinateRange returns the first range of a positive size that the file at path grants the user name or the id.
// It also reports whether the file grants one.
// A missing file grants none.
func readSubordinateRange(path, name, id string) (idRange, bool, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return idRange{}, false, nil
	}
	if err != nil {
		return idRange{}, false, err
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		fields := strings.Split(strings.TrimSpace(scanner.Text()), ":")
		if len(fields) != 3 || (fields[0] != name && fields[0] != id) {
			continue
		}
		start, startErr := strconv.Atoi(fields[1])
		size, sizeErr := strconv.Atoi(fields[2])
		if startErr == nil && sizeErr == nil && size > 0 {
			return idRange{start: start, size: size}, true, nil
		}
	}
	return idRange{}, false, scanner.Err()
}

// writeRunUserPasswd writes to path a copy of the host's account database that holds the farm's run user.
// The run user has runID as its uid and gid, in place of any entry of that name the host has.
// Every user may read the copy, whatever the test's umask.
func writeRunUserPasswd(tb testing.TB, path string, runID int) {
	tb.Helper()
	host, err := os.ReadFile(passwdPath)
	if err != nil {
		tb.Fatalf("lymbin: read %s: %v", passwdPath, err)
	}
	var copied strings.Builder
	for line := range strings.Lines(string(host)) {
		if !strings.HasPrefix(line, lymdirs.FarmRunUserName+":") {
			copied.WriteString(strings.TrimSuffix(line, "\n") + "\n")
		}
	}
	fmt.Fprintf(&copied, "%s:x:%d:%d::%s:%s\n", lymdirs.FarmRunUserName, runID, runID, lymdirs.FarmRunUserHome, lymdirs.FarmRunUserShell)
	if err := os.WriteFile(path, []byte(copied.String()), 0o644); err != nil {
		tb.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		tb.Fatal(err)
	}
}

// writeIDMap runs program, newuidmap or newgidmap, on the user namespace of pid.
// It maps id 0 there to own, the test's id, and the ids from 1 to the subordinate range.
func writeIDMap(tb testing.TB, program string, pid, own int, subordinate idRange) {
	tb.Helper()
	cmd := exec.Command(program, strconv.Itoa(pid),
		"0", strconv.Itoa(own), "1",
		"1", strconv.Itoa(subordinate.start), strconv.Itoa(subordinate.size))
	logger.Info("lymbin: spawn an id map program", "argv", cmd.Args)
	if output, err := cmd.CombinedOutput(); err != nil {
		tb.Fatalf("lymbin: %v: %v\n%s", cmd.Args, err, output)
	}
}
