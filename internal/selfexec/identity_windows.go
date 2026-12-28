//go:build windows

// identity_windows.go reads a file's identity on Windows, where a process cannot replace its own image.

package selfexec

import (
	"errors"
	"os"
	"syscall"
)

// platformExecs is whether a process can replace itself with another binary on this platform.
const platformExecs = false

// errNoExec reports a platform on which a process cannot replace itself with another binary.
var errNoExec = errors.New("selfexec: no exec on this platform")

// statIdentity reads the volume, file index, size and modification time of the file at path.
func statIdentity(path string) (identity, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return identity{}, &os.PathError{Op: "open", Path: path, Err: err}
	}
	// An open with no access right and every share mode never blocks a build that writes, renames or deletes the file.
	const shareAll = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE
	handle, err := syscall.CreateFile(name, 0, shareAll, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return identity{}, &os.PathError{Op: "open", Path: path, Err: err}
	}
	defer syscall.CloseHandle(handle)

	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(handle, &info); err != nil {
		return identity{}, &os.PathError{Op: "stat", Path: path, Err: err}
	}
	return identity{
		device:       uint64(info.VolumeSerialNumber),
		inode:        uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow),
		size:         int64(info.FileSizeHigh)<<32 | int64(info.FileSizeLow),
		modTimeNanos: info.LastWriteTime.Nanoseconds(),
	}, nil
}

// execSelf execs nothing on Windows.
func execSelf(string, []string, []string) error {
	return errNoExec
}
