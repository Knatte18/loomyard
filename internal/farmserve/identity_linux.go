// identity_linux.go has the server act as a peer's identity, on a thread that holds no more than the peer's runs do.

package farmserve

import (
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"syscall"

	"golang.org/x/sys/unix"
)

// act runs work as the identity and returns its error.
// The runs of a peer write its caches, so a link they plant there must lead the server nowhere they cannot go themselves.
// Work so runs with the identity's user and group, no supplementary group and no capability.
// Only the goroutine work runs on is bound so: a goroutine work starts, or a process, is not.
// The server's own identity runs work as it is.
func (id runIdentity) act(work func() error) error {
	if !id.separate() {
		return work()
	}
	done := make(chan error, 1)
	go func() {
		// Never unlocked, so the thread, which cannot take its identity back, ends with the goroutine.
		runtime.LockOSThread()
		if err := id.assume(); err != nil {
			done <- fmt.Errorf("farmserve: act as user %d: %w", id.uid, err)
			return
		}
		done <- work()
	}()
	return <-done
}

// assume makes the calling thread, and no other, run as the identity with no capability.
func (id runIdentity) assume() error {
	// A change of identity marks the whole process undumpable, and the ids of a child forked so cannot be mapped.
	// No child is therefore forked until the mark is cleared.
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	// The raw calls change one thread, where the syscall package's own change every thread of the process.
	for _, call := range []struct{ number, first, second, third uintptr }{
		{unix.SYS_SETGROUPS, 0, 0, 0},
		{unix.SYS_SETRESGID, uintptr(id.gid), uintptr(id.gid), uintptr(id.gid)},
		{unix.SYS_SETRESUID, uintptr(id.uid), uintptr(id.uid), uintptr(id.uid)},
	} {
		if _, _, errno := unix.RawSyscall(call.number, call.first, call.second, call.third); errno != 0 {
			return errno
		}
	}
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var none [2]unix.CapUserData
	if err := unix.Capset(&header, &none[0]); err != nil {
		return err
	}
	return unix.Prctl(unix.PR_SET_DUMPABLE, 1, 0, 0, 0)
}

// ownerOf returns the user id that owns path itself.
func ownerOf(path string) (int, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, &fs.PathError{Op: "stat", Path: path, Err: unix.EINVAL}
	}
	return int(stat.Uid), nil
}
