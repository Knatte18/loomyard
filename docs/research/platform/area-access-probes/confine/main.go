//go:build ignore

// confine restricts itself and then runs a command in its place, which inherits every restriction.
// -tcp-port has Landlock handle LANDLOCK_ACCESS_NET_CONNECT_TCP and allow that one port.
// -no-udp installs a seccomp filter that refuses socket for SOCK_DGRAM and SOCK_RAW on AF_INET and AF_INET6.
// Each -allow-dir has Landlock handle the filesystem rights and grant every right beneath that directory;
// the system directories and the directory of this binary keep read and execute.
// With no flag it sets only no_new_privs, so a baseline run takes the same exec path as a restricted one.
// It runs on x86-64 only.
// Run it through run.sh beside this directory.
//
//	confine [-tcp-port N] [-no-udp] [-allow-dir D]... -- command [arg]...
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The Landlock filesystem rights confine grants, with the kernel header's bit for each.
const (
	accessExecute  = uint64(1) << 0
	accessReadFile = uint64(1) << 2
	accessReadDir  = uint64(1) << 3
	// handledFilesystem is every filesystem right through LANDLOCK_ACCESS_FS_IOCTL_DEV;
	// LANDLOCK_ACCESS_FS_RESOLVE_UNIX is left unhandled so that Unix sockets stay reachable.
	handledFilesystem = uint64(1)<<16 - 1
	// directoryOnlyRights are the rights Landlock refuses in a rule on a path that is not a directory.
	directoryOnlyRights = (uint64(1)<<14 - 1) &^ (accessExecute | accessReadFile | uint64(1)<<1)
)

// ruleNetPort is LANDLOCK_RULE_NET_PORT, which golang.org/x/sys does not define.
const ruleNetPort = 2

// restrictSelfTsync is LANDLOCK_RESTRICT_SELF_TSYNC, which restricts every thread of the process.
const restrictSelfTsync = 0x8

// x32SyscallBit marks a system call of the x32 ABI, which shares the x86-64 audit architecture.
const x32SyscallBit = 0x40000000

// systemDirectories keep read and execute under -allow-dir, so that a shell and its tools still start.
var systemDirectories = []string{"/usr", "/etc", "/proc", "/sys", "/dev", "/run"}

// netPortAttr is struct landlock_net_port_attr, which golang.org/x/sys does not define.
type netPortAttr struct {
	allowedAccess uint64
	port          uint64
}

type directoryList []string

func (d *directoryList) String() string { return strings.Join(*d, ",") }

func (d *directoryList) Set(value string) error {
	absolute, err := filepath.Abs(value)
	if err != nil {
		return err
	}
	*d = append(*d, absolute)
	return nil
}

func main() {
	tcpPort := flag.Int("tcp-port", -1, "the one TCP port a connect may reach; -1 leaves TCP connects unhandled")
	noUDP := flag.Bool("no-udp", false, "refuse UDP and raw sockets on AF_INET and AF_INET6")
	var allowed directoryList
	flag.Var(&allowed, "allow-dir", "a directory granted every filesystem right; repeatable")
	flag.Parse()
	if flag.NArg() == 0 {
		fail("no command given")
	}
	path, err := exec.LookPath(flag.Arg(0))
	if err != nil {
		fail(err.Error())
	}
	runtime.LockOSThread()
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		fail("no_new_privs: " + err.Error())
	}
	if *tcpPort >= 0 || len(allowed) > 0 {
		if err := applyLandlock(*tcpPort, allowed); err != nil {
			fail(err.Error())
		}
	}
	if *noUDP {
		if err := installFilter(); err != nil {
			fail(err.Error())
		}
	}
	fail(syscall.Exec(path, flag.Args(), os.Environ()).Error())
}

func applyLandlock(tcpPort int, allowed []string) error {
	var attr unix.LandlockRulesetAttr
	if tcpPort >= 0 {
		attr.Access_net = unix.LANDLOCK_ACCESS_NET_CONNECT_TCP
	}
	if len(allowed) > 0 {
		attr.Access_fs = handledFilesystem
	}
	rulesetFD, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0)
	if errno != 0 {
		return fmt.Errorf("create ruleset: %w", errno)
	}
	defer unix.Close(int(rulesetFD))
	if tcpPort > 0 {
		port := netPortAttr{allowedAccess: unix.LANDLOCK_ACCESS_NET_CONNECT_TCP, port: uint64(tcpPort)}
		if _, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, rulesetFD, ruleNetPort,
			uintptr(unsafe.Pointer(&port)), 0, 0, 0); errno != 0 {
			return fmt.Errorf("add port rule %d: %w", tcpPort, errno)
		}
	}
	if len(allowed) > 0 {
		self, err := os.Executable()
		if err != nil {
			return err
		}
		readable := append(append([]string{}, systemDirectories...), filepath.Dir(self))
		for _, dir := range readable {
			if err := addPathRule(int(rulesetFD), dir, accessExecute|accessReadFile|accessReadDir); err != nil {
				return err
			}
		}
		// /dev/null stays writable, since shells redirect to it.
		if err := addPathRule(int(rulesetFD), "/dev/null", handledFilesystem); err != nil {
			return err
		}
		for _, dir := range allowed {
			if err := addPathRule(int(rulesetFD), dir, handledFilesystem); err != nil {
				return err
			}
		}
	}
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, rulesetFD, restrictSelfTsync, 0); errno != 0 {
		return fmt.Errorf("restrict self: %w", errno)
	}
	return nil
}

func addPathRule(rulesetFD int, path string, access uint64) error {
	fd, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return fmt.Errorf("stat %s: %w", path, err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		access &^= directoryOnlyRights
	}
	attr := unix.LandlockPathBeneathAttr{Allowed_access: access, Parent_fd: int32(fd)}
	if _, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(rulesetFD), unix.LANDLOCK_RULE_PATH_BENEATH,
		uintptr(unsafe.Pointer(&attr)), 0, 0, 0); errno != 0 {
		return fmt.Errorf("add rule %s: %w", path, errno)
	}
	return nil
}

// socketFilter refuses with EPERM a socket call for SOCK_DGRAM or SOCK_RAW on AF_INET or AF_INET6.
// It refuses with ENOSYS every system call of a foreign architecture or of the x32 ABI.
// Either would otherwise reach socket under another number.
// It allows every other call.
func socketFilter() []unix.SockFilter {
	const (
		load    = unix.BPF_LD | unix.BPF_W | unix.BPF_ABS
		and     = unix.BPF_ALU | unix.BPF_AND | unix.BPF_K
		equals  = unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K
		bitsSet = unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K
		ret     = unix.BPF_RET | unix.BPF_K
		// The offsets in struct seccomp_data of the call number, the architecture and the low words of the first two arguments.
		numberOffset = 0
		archOffset   = 4
		domainOffset = 16
		typeOffset   = 24
		// typeMask strips SOCK_NONBLOCK and SOCK_CLOEXEC from the type argument.
		typeMask = 0xf
	)
	foreign := uint32(unix.SECCOMP_RET_ERRNO | uint32(unix.ENOSYS))
	refuse := uint32(unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM))
	// Instructions 0 to 2 refuse a foreign architecture, 3 to 5 the x32 ABI, and 6 sends every call but socket to 15.
	// 7 to 9 send a domain other than AF_INET and AF_INET6 to 15.
	// 10 to 14 refuse a datagram or raw type, and 15 allows.
	return []unix.SockFilter{
		{Code: load, K: archOffset},
		{Code: equals, K: unix.AUDIT_ARCH_X86_64, Jt: 1},
		{Code: ret, K: foreign},
		{Code: load, K: numberOffset},
		{Code: bitsSet, K: x32SyscallBit, Jf: 1},
		{Code: ret, K: foreign},
		{Code: equals, K: unix.SYS_SOCKET, Jf: 8},
		{Code: load, K: domainOffset},
		{Code: equals, K: unix.AF_INET, Jt: 1},
		{Code: equals, K: unix.AF_INET6, Jf: 5},
		{Code: load, K: typeOffset},
		{Code: and, K: typeMask},
		{Code: equals, K: unix.SOCK_DGRAM, Jt: 1},
		{Code: equals, K: unix.SOCK_RAW, Jf: 1},
		{Code: ret, K: refuse},
		{Code: ret, K: unix.SECCOMP_RET_ALLOW},
	}
}

// installFilter installs socketFilter on every thread with SECCOMP_FILTER_FLAG_TSYNC.
func installFilter() error {
	program := socketFilter()
	fprog := unix.SockFprog{Len: uint16(len(program)), Filter: &program[0]}
	thread, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC, uintptr(unsafe.Pointer(&fprog)))
	runtime.KeepAlive(program)
	if errno != 0 {
		return fmt.Errorf("install the filter: %w", errno)
	}
	if thread != 0 {
		return fmt.Errorf("install the filter: thread %d could not take it", thread)
	}
	return nil
}

func fail(message string) {
	fmt.Fprintln(os.Stderr, "confine: "+message)
	os.Exit(125)
}
