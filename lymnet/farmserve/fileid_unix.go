//go:build !windows

// fileid_unix.go names a file by its device and inode.

package farmserve

import (
	"io/fs"
	"syscall"
)

// fileID names a file whatever path or mount namespace it is reached through.
// The zero fileID names no file.
type fileID struct {
	device, inode uint64
}

// fileIDOf returns the id of the file info describes.
func fileIDOf(info fs.FileInfo) fileID {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fileID{}
	}
	return fileID{device: uint64(stat.Dev), inode: uint64(stat.Ino)}
}
