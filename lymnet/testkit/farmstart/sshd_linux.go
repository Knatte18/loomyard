// sshd_linux.go starts a real sshd in an unprivileged container and reaches the container's network from the test.

package farmstart

import (
	"context"
	"fmt"
	"io"
	"net"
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

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/records"
	"github.com/Knatte18/lymnet/internal/tempdir"
	"github.com/Knatte18/lymnet/spawn"
)

const (
	// sshdProgram is the sshd the container runs.
	sshdProgram = "/usr/sbin/sshd"
	// sshdStartBound bounds how long a container takes to answer on its sshd port.
	sshdStartBound = time.Minute
	// subuidFile and subgidFile name each user's subordinate id ranges.
	subuidFile = "/etc/subuid"
	subgidFile = "/etc/subgid"
)

// SSHD states what the sshd of a container serves.
type SSHD struct {
	// AuthorizedKeys is the text of the authorized keys file of the login user lymfarm, which may be empty.
	AuthorizedKeys string
	// KeysCommand is the text of the program the drop-in names as sshd's AuthorizedKeysCommand.
	// StartSSHD writes it root-owned and 0755 at the keys command's path in the login directory.
	// Empty installs none.
	KeysCommand string
	// Settings is the text of the sshd drop-in file, whose `Port` line names the port sshd listens on.
	Settings string
	// Login is the text of the farm user's login, which a forced command of the authorized keys names.
	// Empty installs none.
	Login string
	// Files maps a name below /opt/lymnet-test in the container to the host file copied there.
	Files map[string]string
	// Binds maps an absolute directory in the container to the host directory mounted there.
	// What the host changes in it shows in the container at once.
	// The farm user reads it when its mode lets every user do so.
	Binds map[string]string
	// EntryFlags follow the arguments of the farm server a forced command runs.
	EntryFlags []string
}

// SSHServer is a running container with its sshd.
type SSHServer struct {
	// socket is the unix socket through which the container's network is reached.
	socket string
	// binary is the test binary that serves the proxy command.
	binary string
}

// StartSSHD runs sshd in user, mount, PID and network namespaces of its own and returns once it answers.
// Its login user lymfarm has config's authorized keys, and the container sees config's bound host directories.
// The program a forced command names at the farm server's path is a copy of the test binary in the farm role,
// so the test binary's TestMain calls ServeRole.
// Nothing listens on the host, and cleanup ends the container.
// It skips the test, with what is lacking, on a host or in a process that cannot run the container.
func StartSSHD(tb testing.TB, config SSHD) *SSHServer {
	tb.Helper()
	if lacks := sshdLacks(); lacks != "" {
		tb.Skip(lacks)
	}
	binary, err := os.Executable()
	if err != nil {
		tb.Fatalf("farmstart: find the test binary: %v", err)
	}
	// A short path keeps the socket within the system's limit.
	dir, err := tempdir.Make(os.TempDir(), "s")
	if err != nil {
		tb.Fatalf("farmstart: make the container's directory: %v", err)
	}
	tb.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "net")
	startContainer(tb, binary, dir, socket, config)
	return &SSHServer{socket: socket, binary: binary}
}

// Dial connects to the TCP address in the container's network.
func (s *SSHServer) Dial(address string) (net.Conn, error) {
	return dialThrough(s.socket, address)
}

// ProxyCommand returns the ssh ProxyCommand that reaches the sshd of the container on the port ssh asks for.
func (s *SSHServer) ProxyCommand() string {
	return "env " + RoleEnv + "=" + sshdConnectRole + " " + shellWord(s.binary) + " " + shellWord(s.socket) + " 127.0.0.1:%p"
}

// dialThrough asks the container that listens on socket to connect to address.
func dialThrough(socket, address string) (net.Conn, error) {
	conn, err := net.Dial("unix", socket)
	if err != nil {
		return nil, fmt.Errorf("farmstart: reach the container: %w", err)
	}
	if _, err := fmt.Fprintln(conn, address); err != nil {
		conn.Close()
		return nil, fmt.Errorf("farmstart: ask the container for %s: %w", address, err)
	}
	reply, err := readLine(conn)
	if err != nil || reply != dialedReply {
		conn.Close()
		return nil, fmt.Errorf("farmstart: connect to %s in the container: %q, %v", address, reply, err)
	}
	return conn, nil
}

// readLine reads one line from r a byte at a time, so nothing past the line is taken.
func readLine(r io.Reader) (string, error) {
	var line strings.Builder
	next := make([]byte, 1)
	for {
		if _, err := io.ReadFull(r, next); err != nil {
			return line.String(), err
		}
		if next[0] == '\n' {
			return line.String(), nil
		}
		line.WriteByte(next[0])
	}
}

// shellWord returns s as one single-quoted word of a POSIX shell.
func shellWord(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// startContainer starts the test binary as the container's init, maps its ids and waits until its sshd answers.
// The container's log is printed when the test fails.
func startContainer(tb testing.TB, binary, dir, socket string, config SSHD) {
	tb.Helper()
	configPath := filepath.Join(dir, "config.json")
	container := sshdContainer{SSHD: config, Root: filepath.Join(dir, "root")}
	if err := records.WriteJSON(configPath, configPath+".lock", container); err != nil {
		tb.Fatalf("farmstart: write the container's configuration: %v", err)
	}
	logPath := filepath.Join(dir, "log")
	logFile, err := os.Create(logPath)
	if err != nil {
		tb.Fatalf("farmstart: create the container's log: %v", err)
	}
	defer logFile.Close()

	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		tb.Fatalf("farmstart: listen on %s: %v", socket, err)
	}
	// The init serves the socket from here on, so closing the starter's copy leaves its file.
	listener.SetUnlinkOnClose(false)
	defer listener.Close()
	listening, err := listener.File()
	if err != nil {
		tb.Fatalf("farmstart: hand over the listening socket: %v", err)
	}
	defer listening.Close()
	// The init ends once the starter's end of this pipe closes, so it never outlives the test binary.
	holdRead, holdWrite, err := os.Pipe()
	if err != nil {
		tb.Fatalf("farmstart: open the init's pipe: %v", err)
	}
	defer holdRead.Close()
	tb.Cleanup(func() { holdWrite.Close() })
	readyRead, readyWrite, err := os.Pipe()
	if err != nil {
		tb.Fatalf("farmstart: open the ready pipe: %v", err)
	}
	defer readyRead.Close()
	defer readyWrite.Close()

	cmd := spawn.Command(context.Background(), binary, configPath)
	cmd.Env = append(os.Environ(), RoleEnv+"="+sshdInitRole)
	cmd.Stdout, cmd.Stderr = logFile, logFile
	cmd.ExtraFiles = []*os.File{holdRead, listening, readyWrite}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:     true,
		Cloneflags: syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS | syscall.CLONE_NEWPID | syscall.CLONE_NEWNET,
	}
	const what = "farmstart: sshd container"
	if err := spawn.Start(cmd, what); err != nil {
		tb.Fatalf("farmstart: start the sshd container: %v", err)
	}
	tb.Cleanup(func() {
		// The init leads a PID namespace, so its end takes every process of the container.
		_ = cmd.Process.Kill()
		_ = spawn.Wait(cmd, what)
		if log, err := os.ReadFile(logPath); tb.Failed() && err == nil {
			tb.Logf("the sshd container's log:\n%s", log)
		}
	})
	readyWrite.Close()

	mapContainerIDs(tb, cmd.Process.Pid)
	if _, err := holdWrite.Write([]byte{0}); err != nil {
		tb.Fatalf("farmstart: release the container's init: %v", err)
	}
	if err := readyRead.SetReadDeadline(time.Now().Add(sshdStartBound)); err != nil {
		tb.Fatalf("farmstart: bound the wait for sshd: %v", err)
	}
	if _, err := io.ReadFull(readyRead, make([]byte, 1)); err != nil {
		tb.Fatalf("farmstart: the sshd container did not become ready: %v", err)
	}
}

// mapContainerIDs maps the test's user to root in the namespace of pid, and its subordinate ids from 1 up.
func mapContainerIDs(tb testing.TB, pid int) {
	tb.Helper()
	for _, mapping := range []struct {
		program, rangeFile string
		own                int
	}{
		{"newuidmap", subuidFile, os.Getuid()},
		{"newgidmap", subgidFile, os.Getgid()},
	} {
		first, count, found := subordinateRange(mapping.rangeFile)
		if !found {
			tb.Fatalf("farmstart: %s names no range for the test's user", mapping.rangeFile)
		}
		cmd := spawn.Command(context.Background(), mapping.program, strconv.Itoa(pid),
			"0", strconv.Itoa(mapping.own), "1", "1", first, count)
		var output strings.Builder
		cmd.Stdout, cmd.Stderr = &output, &output
		if err := spawn.Run(cmd, "farmstart: "+mapping.program); err != nil {
			tb.Fatalf("farmstart: %s: %v: %s", mapping.program, err, output.String())
		}
	}
}

// subordinateRange returns the first id and the count of the current user's first range in the file at path.
// Both a user's subordinate user ids and group ids are listed under the user's name or number.
func subordinateRange(path string) (first, count string, found bool) {
	current, err := user.Current()
	if err != nil {
		return "", "", false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", false
	}
	for line := range strings.Lines(string(data)) {
		fields := strings.Split(strings.TrimSpace(line), ":")
		if len(fields) == 3 && (fields[0] == current.Username || fields[0] == current.Uid) {
			return fields[1], fields[2], true
		}
	}
	return "", "", false
}

// sshdLacks returns why the sshd container cannot run here, or "" when it can.
// A missing program answers the lookup's own error.
func sshdLacks() string {
	for _, program := range []string{"newuidmap", "newgidmap", "sshd"} {
		_, err := exec.LookPath(program)
		if err == nil {
			continue
		}
		if program == "sshd" {
			if _, sbinErr := exec.LookPath(sshdProgram); sbinErr == nil {
				continue
			}
		}
		return err.Error()
	}
	prefix := ""
	if os.Getenv(farmwire.RunEnv) != "" {
		prefix = "skipped inside a farm run: "
	}
	if bound, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0); err != nil || bound != 0 {
		return prefix + "the process has no_new_privs set, under which newuidmap maps no subordinate id"
	}
	for _, path := range []string{subuidFile, subgidFile} {
		if _, _, found := subordinateRange(path); !found {
			return prefix + "the user has no subordinate id range in " + path
		}
	}
	return ""
}
