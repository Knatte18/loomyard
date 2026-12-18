//go:build !windows

// fileidentity_unix.go reads the device and inode of a file on a Unix host, as the write probe prints them.

package tenting

import (
	"fmt"
	"os"
	"syscall"
)

// fileIdentity answers the device and inode of the file at path, with links followed, as `<device>:<inode>`.
// It reports false when the file cannot be stat'ed.
func fileIdentity(path string) (string, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return "", false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", false
	}
	return fmt.Sprintf("%d:%d", stat.Dev, stat.Ino), true
}
