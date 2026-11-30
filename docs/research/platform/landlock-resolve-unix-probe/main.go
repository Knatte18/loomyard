//go:build ignore

// landlock-resolve-unix-probe measures whether Landlock keeps a process from pathname Unix sockets it was not granted.
// It reports the running kernel's Landlock ABI, and below ABI 9 it says the check cannot run and stops there.
// From ABI 9 it connects to a test socket of its own, another hub's tmux socket, the session bus and the SSH agent.
// It then restricts one thread with LANDLOCK_ACCESS_FS_RESOLVE_UNIX, granting the test socket alone.
// That thread connects to each socket again.
// The check passes when the restricted thread reaches the test socket and gets EACCES from every other target.
// Run it from the repository root:
//
//	go run docs/research/platform/landlock-resolve-unix-probe/main.go -tmux <another hub's tmux socket>
//
// It connects to each socket and closes it without sending a byte, and removes every file it creates.
package main

import (
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/lymtemp"
)

// resolveUnixRight is LANDLOCK_ACCESS_FS_RESOLVE_UNIX from the kernel's include/uapi/linux/landlock.h.
const resolveUnixRight = uint64(1) << 16

// resolveUnixABI is the first Landlock ABI that knows resolveUnixRight.
const resolveUnixABI = 9

type target struct {
	name string
	path string
}

func main() {
	tmux := flag.String("tmux", "", "tmux socket of another hub's server")
	bus := flag.String("bus", fmt.Sprintf("/run/user/%d/bus", os.Getuid()), "session bus socket")
	sshAgent := flag.String("ssh-agent", os.Getenv("SSH_AUTH_SOCK"), "SSH agent socket")
	flag.Parse()

	var uname unix.Utsname
	if err := unix.Uname(&uname); err != nil {
		fmt.Printf("uname: %s\n", describe(err))
		os.Exit(1)
	}
	fmt.Printf("kernel: %s\n", unix.ByteSliceToString(uname.Release[:]))

	abi, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if errno != 0 {
		fmt.Printf("Landlock ABI: none, %s\n", describe(errno))
		fmt.Println("the check cannot run: this kernel has no Landlock")
		return
	}
	fmt.Printf("Landlock ABI: %d\n", abi)
	if abi < resolveUnixABI {
		fmt.Printf("the check cannot run: LANDLOCK_ACCESS_FS_RESOLVE_UNIX needs Landlock ABI %d\n", resolveUnixABI)
		return
	}

	if *tmux == "" || *sshAgent == "" {
		fmt.Println("-tmux is required, and -ssh-agent when SSH_AUTH_SOCK is unset")
		os.Exit(2)
	}
	passed, err := checkConnects([]target{
		{"another hub's tmux socket", *tmux},
		{"the session bus", *bus},
		{"the SSH agent", *sshAgent},
	})
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	if !passed {
		fmt.Println("result: FAIL")
		os.Exit(1)
	}
	fmt.Println("result: PASS")
}

// checkConnects serves a test socket, restricts one thread to it and reports each connect before and after.
// It reports whether the restricted thread reached the test socket and was refused every denied target.
// A denied target that no unrestricted connect reaches fails the check, since its refusal would prove nothing.
func checkConnects(denied []target) (bool, error) {
	dir, err := lymtemp.MkdirTemp("resolve-unix-probe-")
	if err != nil {
		return false, err
	}
	defer lymtemp.Remove()
	testSocket := filepath.Join(dir, "test.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: testSocket, Net: "unix"})
	if err != nil {
		return false, err
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()

	passed := true
	all := append([]target{{"the test socket", testSocket}}, denied...)
	for _, t := range all {
		err := connectUnix(t.path)
		fmt.Printf("unrestricted connect %s, %s: %s\n", t.name, t.path, describe(err))
		passed = passed && err == nil
	}

	// A Landlock domain without TSYNC binds the calling thread alone.
	// The restriction and every connect after it therefore stay on one locked thread.
	// The thread is never unlocked, and it dies with the process.
	runtime.LockOSThread()
	if err := restrictThreadToSocket(testSocket); err != nil {
		return false, err
	}
	for i, t := range all {
		err := connectUnix(t.path)
		fmt.Printf("restricted connect %s, %s: %s\n", t.name, t.path, describe(err))
		if i == 0 {
			passed = passed && err == nil
		} else {
			passed = passed && errors.Is(err, unix.EACCES)
		}
	}
	return passed, nil
}

// restrictThreadToSocket applies to the calling thread a ruleset that handles pathname Unix-socket resolution only.
// The ruleset grants that right on socket.
func restrictThreadToSocket(socket string) error {
	attr := unix.LandlockRulesetAttr{Access_fs: resolveUnixRight}
	rulesetFD, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0)
	if errno != 0 {
		return fmt.Errorf("create ruleset: %w", errno)
	}
	defer unix.Close(int(rulesetFD))
	socketFD, err := unix.Open(socket, unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open %s: %w", socket, err)
	}
	defer unix.Close(socketFD)
	rule := unix.LandlockPathBeneathAttr{Allowed_access: resolveUnixRight, Parent_fd: int32(socketFD)}
	if _, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, rulesetFD, unix.LANDLOCK_RULE_PATH_BENEATH,
		uintptr(unsafe.Pointer(&rule)), 0, 0, 0); errno != 0 {
		return fmt.Errorf("add rule %s: %w", socket, errno)
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("set no_new_privs: %w", err)
	}
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, rulesetFD, 0, 0); errno != 0 {
		return fmt.Errorf("restrict self: %w", errno)
	}
	return nil
}

func connectUnix(path string) error {
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	return unix.Connect(fd, &unix.SockaddrUnix{Name: path})
}

func describe(err error) string {
	if err == nil {
		return "ok"
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return fmt.Sprintf("%s (%v)", unix.ErrnoName(errno), errno)
	}
	return err.Error()
}
