//go:build linux && (amd64 || arm64)

// sandbox_filter_linux.go holds the seccomp filter a run's processes inherit from their runner.
// It is built for amd64 and arm64 alone, the architectures whose native ABI the filter names.

package farmserve

import (
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The offsets of a system call's fields in the data a seccomp filter reads.
// An argument is 64 bits wide, and on a little-endian machine its low half comes first.
const (
	seccompNumberOffset       = 0
	seccompArchitectureOffset = 4
	seccompArgumentsOffset    = 16
	seccompArgumentSize       = 8
	seccompHighHalfOffset     = 4
)

// seccompWayForward is the way past a kernel that refuses the filter.
const seccompWayForward = "way forward: run `wsl --update` from Windows, since WSL2's kernel ships with WSL"

// installRunFilter sets no_new_privs and installs the run's seccomp filter on every thread of this process.
// Every process this process starts afterwards inherits both.
// The filter refuses with EPERM a socket of the vsock family, which reaches the Windows host.
// It refuses io_uring_setup and every system call of a foreign ABI as well.
// The rings of io_uring_setup can create sockets past the filter.
// It keeps the core file size where LimitCoreDumps set it:
// a setrlimit of that limit, and a prlimit64 that sets it and reads nothing back, return 0 without running.
// A prlimit64 that sets it and asks for the old limit fails with EPERM, so no caller reads an old limit never written.
func installRunFilter() error {
	program := runFilter()
	// no_new_privs is a mark of the calling thread, and the filter's synchronisation hands it to the others.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("farmserve: set no_new_privs: %w", err)
	}
	fprog := unix.SockFprog{Len: uint16(len(program)), Filter: &program[0]}
	thread, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC,
		uintptr(unsafe.Pointer(&fprog)))
	if errno != 0 {
		return fmt.Errorf("farmserve: install the run's seccomp filter: %w; %s", errno, seccompWayForward)
	}
	// A thread the filter could not reach is named by its id, with no errno.
	if thread != 0 {
		return fmt.Errorf("farmserve: install the run's seccomp filter: thread %d refused it; %s", thread, seccompWayForward)
	}
	return nil
}

// runFilter returns the run's seccomp filter as a classic BPF program.
func runFilter() []unix.SockFilter {
	var p filterProgram
	p.load(seccompArchitectureOffset)
	p.jumpIfEqual(nativeAuditArch, "", "refuse")
	p.load(seccompNumberOffset)
	if foreignSyscallBit != 0 {
		p.jumpIfSet(foreignSyscallBit, "refuse", "")
	}
	p.jumpIfEqual(unix.SYS_IO_URING_SETUP, "refuse", "")
	p.jumpIfEqual(unix.SYS_SOCKET, "socket", "")
	p.jumpIfEqual(unix.SYS_SETRLIMIT, "setrlimit", "")
	p.jumpIfEqual(unix.SYS_PRLIMIT64, "prlimit64", "allow")

	p.label("socket")
	p.loadArgument(0, false)
	p.jumpIfEqual(unix.AF_VSOCK, "refuse", "allow")

	p.label("setrlimit")
	p.loadArgument(0, false)
	p.jumpIfEqual(unix.RLIMIT_CORE, "skip", "allow")

	p.label("prlimit64")
	p.loadArgument(1, false)
	p.jumpIfEqual(unix.RLIMIT_CORE, "", "allow")
	// A null new limit makes the call a read.
	p.loadArgument(2, false)
	p.jumpIfEqual(0, "", "sets")
	p.loadArgument(2, true)
	p.jumpIfEqual(0, "allow", "sets")
	p.label("sets")
	p.loadArgument(3, false)
	p.jumpIfEqual(0, "", "refuse")
	p.loadArgument(3, true)
	p.jumpIfEqual(0, "skip", "refuse")

	p.label("skip")
	// An errno of 0 makes the call return 0 without running.
	p.ret(unix.SECCOMP_RET_ERRNO)
	p.label("refuse")
	p.ret(unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM))
	p.label("allow")
	p.ret(unix.SECCOMP_RET_ALLOW)
	return p.assemble()
}

// filterProgram builds a classic BPF program whose jumps name labels, resolved once every label is placed.
// A jump target of "" is the next instruction, and every jump goes forward.
type filterProgram struct {
	instructions []unix.SockFilter
	labels       map[string]int
	jumps        []labelledJump
}

// labelledJump is the conditional jump at instruction index at, with the labels it goes to.
type labelledJump struct {
	at              int
	ifTrue, ifFalse string
}

// load loads the 32-bit word at offset of the system call's data.
func (p *filterProgram) load(offset uint32) {
	p.instructions = append(p.instructions, unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: offset})
}

// loadArgument loads the low or the high half of the system call's argument at index.
func (p *filterProgram) loadArgument(index uint32, high bool) {
	offset := seccompArgumentsOffset + index*seccompArgumentSize
	if high {
		offset += seccompHighHalfOffset
	}
	p.load(offset)
}

// jumpIfEqual jumps to ifTrue when the loaded word equals value, else to ifFalse.
func (p *filterProgram) jumpIfEqual(value uint32, ifTrue, ifFalse string) {
	p.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, value, ifTrue, ifFalse)
}

// jumpIfSet jumps to ifTrue when the loaded word has a bit of mask set, else to ifFalse.
func (p *filterProgram) jumpIfSet(mask uint32, ifTrue, ifFalse string) {
	p.jump(unix.BPF_JMP|unix.BPF_JSET|unix.BPF_K, mask, ifTrue, ifFalse)
}

// jump appends the conditional jump code over value, whose offsets assemble resolves.
func (p *filterProgram) jump(code uint16, value uint32, ifTrue, ifFalse string) {
	p.jumps = append(p.jumps, labelledJump{at: len(p.instructions), ifTrue: ifTrue, ifFalse: ifFalse})
	p.instructions = append(p.instructions, unix.SockFilter{Code: code, K: value})
}

// ret ends the program with the seccomp action value.
func (p *filterProgram) ret(value uint32) {
	p.instructions = append(p.instructions, unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: value})
}

// label names the next instruction.
func (p *filterProgram) label(name string) {
	if p.labels == nil {
		p.labels = map[string]int{}
	}
	p.labels[name] = len(p.instructions)
}

// assemble returns the program with every jump's offsets resolved.
// It panics on a label never placed or a jump that does not go forward within reach.
// Only a change to runFilter causes either.
func (p *filterProgram) assemble() []unix.SockFilter {
	offset := func(at int, name string) uint8 {
		if name == "" {
			return 0
		}
		target, placed := p.labels[name]
		distance := target - at - 1
		if !placed || distance < 0 || distance > 255 {
			panic(fmt.Sprintf("farmserve: the seccomp filter's jump at %d cannot reach %q", at, name))
		}
		return uint8(distance)
	}
	for _, jump := range p.jumps {
		p.instructions[jump.at].Jt = offset(jump.at, jump.ifTrue)
		p.instructions[jump.at].Jf = offset(jump.at, jump.ifFalse)
	}
	return p.instructions
}
