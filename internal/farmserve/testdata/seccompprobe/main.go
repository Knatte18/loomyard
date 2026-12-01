// Command seccompprobe makes each system call a farm run's seccomp filter refuses or skips and prints how it ended:
// `refused` for EPERM, `allowed` for a call that returned 0, and the error otherwise.
// It ends with whether the core file size is what it was at the start.
package main

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

// The numbers the syscall package does not name on every architecture.
const (
	afVsock      = 40
	rlimitCore   = 4
	ioUringSetup = 425
	// x32Getpid is getpid in the x32 ABI of amd64.
	x32Getpid = 0x40000000 | 39
)

func main() {
	var params [120]byte
	// lower asks for a core file size of 0, which a process may always set: only a filter refuses or skips it.
	var lower, old [2]uint64
	var before syscall.Rlimit
	if err := syscall.Getrlimit(rlimitCore, &before); err != nil {
		fmt.Printf("getrlimit=%v\n", err)
		return
	}
	calls := []struct {
		name string
		trap uintptr
		args [4]uintptr
	}{
		{"vsock", syscall.SYS_SOCKET, [4]uintptr{afVsock, syscall.SOCK_STREAM}},
		{"io_uring_setup", ioUringSetup, [4]uintptr{1, uintptr(unsafe.Pointer(&params))}},
		{"prlimit64-with-old", syscall.SYS_PRLIMIT64,
			[4]uintptr{0, rlimitCore, uintptr(unsafe.Pointer(&lower)), uintptr(unsafe.Pointer(&old))}},
		{"prlimit64-skip", syscall.SYS_PRLIMIT64, [4]uintptr{0, rlimitCore, uintptr(unsafe.Pointer(&lower))}},
		{"prlimit64-read", syscall.SYS_PRLIMIT64, [4]uintptr{0, rlimitCore, 0, uintptr(unsafe.Pointer(&old))}},
	}
	if runtime.GOARCH == "amd64" {
		calls = append(calls, struct {
			name string
			trap uintptr
			args [4]uintptr
		}{"x32", x32Getpid, [4]uintptr{}})
	}
	for _, call := range calls {
		_, _, errno := syscall.RawSyscall6(call.trap, call.args[0], call.args[1], call.args[2], call.args[3], 0, 0)
		outcome := "allowed"
		switch {
		case errno == syscall.EPERM:
			outcome = "refused"
		case errno != 0:
			outcome = errno.Error()
		}
		fmt.Printf("%s=%s\n", call.name, outcome)
	}
	fmt.Printf("core-limit-kept=%t\n", old == [2]uint64{before.Cur, before.Max})
}
