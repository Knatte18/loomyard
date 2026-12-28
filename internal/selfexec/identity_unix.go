//go:build !windows

// identity_unix.go stats a file's identity and execs the process on Unix.

package selfexec

import (
	"errors"
	"os"
	"syscall"
	"testing"
)

// platformExecs is whether a process can replace itself with another binary on this platform.
const platformExecs = true

// errNoFileIdentity reports a file whose stat holds no device and inode.
var errNoFileIdentity = errors.New("selfexec: the file's stat holds no identity")

// statIdentity reads the device, inode, size and modification time of the file at path.
func statIdentity(path string) (identity, error) {
	info, err := os.Stat(path)
	if err != nil {
		return identity{}, err
	}
	raw, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return identity{}, errNoFileIdentity
	}
	return identity{
		device:       uint64(raw.Dev),
		inode:        uint64(raw.Ino),
		size:         info.Size(),
		modTimeNanos: info.ModTime().UnixNano(),
	}, nil
}

// execSelf replaces the process with path under argv and env.
// Inside a test binary it execs nothing.
func execSelf(path string, argv, env []string) error {
	if testing.Testing() {
		return errUnderTest
	}
	return syscall.Exec(path, argv, env)
}
