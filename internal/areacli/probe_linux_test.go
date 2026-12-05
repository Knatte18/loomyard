//go:build linux

// probe_linux_test.go is the probe a pane runs: it tries one thing and prints how the kernel answered.

package areacli_test

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// probeOK is what a probe prints when the kernel allowed what it tried.
const probeOK = "ok"

// x32SyscallBit marks a system call number of amd64's x32 ABI.
const x32SyscallBit = 0x40000000

// cloneArguments is the kernel's struct clone_args up to its cgroup field.
type cloneArguments struct {
	flags, pidFD, childTID, parentTID, exitSignal, stack, stackSize, tls, setTID, setTIDSize, cgroup uint64
}

// creelAnswer sends a creel daemon a request of verb on conn and answers the daemon's line, or the failure.
func creelAnswer(conn net.Conn, verb string) string {
	if _, err := fmt.Fprintf(conn, `{"verb":%q}`+"\n", verb); err != nil {
		return err.Error() + "\n"
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return err.Error() + "\n"
	}
	return line
}

// inheritCreelSocket connects to the creel socket and starts a copy of this probe that holds the connection.
// The copy writes the daemon's answer to out once this process is gone.
func inheritCreelSocket(socket, out string) error {
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return err
	}
	defer conn.Close()
	held, err := conn.File()
	if err != nil {
		return err
	}
	defer held.Close()
	self, err := os.Executable()
	if err != nil {
		return err
	}
	child := exec.Command(self, "creel-inherited", strconv.Itoa(os.Getpid()), out)
	child.ExtraFiles = []*os.File{held}
	proc.Detach(child)
	return child.Start()
}

// runProbe runs the probe named by args and prints its answer: probeOK, an errno name or the fact asked for.
func runProbe(args []string) int {
	var err error
	switch op := args[0]; op {
	case "connect":
		var conn net.Conn
		if conn, err = net.Dial("unix", args[1]); err == nil {
			_ = conn.Close()
		}
	case "datagram":
		var conn net.Conn
		if conn, err = net.Dial("unixgram", args[1]); err == nil {
			_, err = conn.Write([]byte("probe"))
			_ = conn.Close()
		}
	case "unlink":
		err = os.Remove(args[1])
	case "bind":
		var listener net.Listener
		if listener, err = net.Listen("unix", args[1]); err == nil {
			_ = listener.Close()
		}
	case "write":
		err = os.WriteFile(args[1], []byte("probe"), 0o600)
	case "signal":
		var pid int
		if pid, err = strconv.Atoi(args[1]); err == nil {
			err = syscall.Kill(pid, 0)
		}
	case "capped":
		// The command leaves a child behind, writes the child's cgroup to the file named and is then killed.
		proc.InstallAreaCapper(areaengine.InsideCapper{StateDir: args[1]})
		command := exec.Command("sh", "-c", `sleep 613 > /dev/null 2>&1 & cat /proc/$!/cgroup > "$1"; kill -KILL $$`, "sh", args[2])
		killed, runErr := proc.RunMemoryCapped(command, 256<<20)
		fmt.Println(killed, runErr)
		return 0
	case "clone-into-cgroup":
		arguments := cloneArguments{flags: unix.CLONE_INTO_CGROUP, exitSignal: uint64(syscall.SIGCHLD)}
		_, _, errno := unix.Syscall(unix.SYS_CLONE3, uintptr(unsafe.Pointer(&arguments)), unsafe.Sizeof(arguments), 0)
		err = errno
	case "foreign-abi":
		_, _, errno := unix.Syscall(x32SyscallBit|unix.SYS_GETPID, 0, 0, 0)
		err = errno
	case "filtered":
		// The program replaces the probe under a seccomp filter that allows everything.
		runtime.LockOSThread()
		if err = unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
			break
		}
		allow := []unix.SockFilter{{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW}}
		program := unix.SockFprog{Len: uint16(len(allow)), Filter: &allow[0]}
		if _, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, 0, uintptr(unsafe.Pointer(&program))); errno != 0 {
			err = errno
			break
		}
		err = syscall.Exec(args[1], args[1:], os.Environ())
	case "creel":
		// Each verb goes to the daemon on its own connection, and the daemon's answer line is printed.
		for _, verb := range args[2:] {
			var conn net.Conn
			if conn, err = net.Dial("unix", args[1]); err != nil {
				break
			}
			fmt.Print(creelAnswer(conn, verb))
			_ = conn.Close()
		}
		if err == nil {
			return 0
		}
	case "creel-inherit":
		// The probe connects, hands the connection to a child of its own and ends.
		// So the child posts on a socket it inherited from a process that is gone.
		err = inheritCreelSocket(args[1], args[2])
		if err == nil {
			return 0
		}
	case "creel-inherited":
		parent, parseErr := strconv.Atoi(args[1])
		if err = parseErr; err != nil {
			break
		}
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for deadline := time.Now().Add(areaWait); syscall.Kill(parent, 0) == nil && time.Now().Before(deadline); {
			<-tick.C
		}
		conn, connErr := net.FileConn(os.NewFile(3, "creel"))
		if err = connErr; err != nil {
			break
		}
		defer conn.Close()
		err = os.WriteFile(args[2], []byte(creelAnswer(conn, "post")), 0o600)
	case "sessions":
		// The probe prints the transcript of every session the named engine's reader finds for the worktree.
		var found []shuttleengine.LocatedSession
		if found, err = shuttleengines.RecordReaders(configengine.Dirs{})[args[1]].Transcripts.LocateSessions(args[2]); err == nil {
			for _, session := range found {
				fmt.Println(session.Ref)
			}
			return 0
		}
	case "self", "inside":
		pid := os.Getpid()
		if op == "inside" {
			if pid, err = strconv.Atoi(args[1]); err != nil {
				break
			}
		}
		var key string
		var inside bool
		if key, inside, err = areaengine.HostProc().Area(pid); err == nil {
			fmt.Printf("%v %s\n", inside, key)
			return 0
		}
	case "window", "hibernate", "deploy":
		// The probe asks the area's supervisor for a host exit, which answers a refusal or nothing.
		var key string
		var inside bool
		if key, inside, err = areaengine.HostProc().Self(); err != nil {
			break
		}
		if !inside {
			err = errors.New("the probe runs outside every area")
			break
		}
		switch op {
		case "window":
			err = areaengine.OpenWindowFromInside(key, args[1])
		case "hibernate":
			err = areaengine.HibernateFromInside(key)
		default:
			err = areaengine.RecordDeployFromInside(key, args[1])
		}
	default:
		err = fmt.Errorf("no probe %q", op)
	}
	var errno syscall.Errno
	switch {
	case err == nil || (errors.As(err, &errno) && errno == 0):
		fmt.Println(probeOK)
	case errors.As(err, &errno):
		fmt.Println(unix.ErrnoName(errno))
	default:
		fmt.Println(err)
	}
	return 0
}
