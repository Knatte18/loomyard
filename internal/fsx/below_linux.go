// below_linux.go opens, renames and removes files below a directory without following a symlink.
// It serves a directory that another process writes, where a link planted in it must lead nowhere.

package fsx

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// openDirFlags opens a directory and refuses a symlink in its place.
const openDirFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC

// OpenBelow opens rel below dir and follows no symlink: neither dir's last element nor any element of rel.
// The caller must have resolved dir itself.
// It refuses anything but a regular file, or anything but a directory when flag holds O_DIRECTORY.
// With O_CREATE it makes the missing directories of rel.
// A missing file is fs.ErrNotExist.
func OpenBelow(dir, rel string, flag int, perm fs.FileMode) (*os.File, error) {
	parent, base, err := openParentBelow(dir, rel, flag&os.O_CREATE != 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(parent)

	path := filepath.Join(dir, rel)
	// O_NONBLOCK keeps the open of a planted FIFO from waiting for its other end.
	fd, err := unix.Openat(parent, base, flag|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, uint32(perm.Perm()))
	if err != nil {
		return nil, belowError("open", path, err)
	}
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		unix.Close(fd)
		return nil, belowError("stat", path, err)
	}
	want, kind := uint32(unix.S_IFREG), "regular file"
	if flag&unix.O_DIRECTORY != 0 {
		want, kind = unix.S_IFDIR, "directory"
	}
	if stat.Mode&unix.S_IFMT != want {
		unix.Close(fd)
		return nil, fmt.Errorf("fsx: %s is not a %s", path, kind)
	}
	if err := unix.SetNonblock(fd, false); err != nil {
		unix.Close(fd)
		return nil, belowError("open", path, err)
	}
	return os.NewFile(uintptr(fd), path), nil
}

// OpenDirBelow opens the directory rel below dir for listing, following no symlink, as OpenBelow does.
// A missing directory is fs.ErrNotExist.
func OpenDirBelow(dir, rel string) (*os.File, error) {
	return OpenBelow(dir, rel, unix.O_RDONLY|unix.O_DIRECTORY, 0)
}

// RenameBelow renames from to to, both below dir, following no symlink on the way to either.
// A symlink standing at to is replaced, never followed.
func RenameBelow(dir, from, to string) error {
	fromParent, fromBase, err := openParentBelow(dir, from, false)
	if err != nil {
		return err
	}
	defer unix.Close(fromParent)
	toParent, toBase, err := openParentBelow(dir, to, false)
	if err != nil {
		return err
	}
	defer unix.Close(toParent)
	if err := unix.Renameat(fromParent, fromBase, toParent, toBase); err != nil {
		return belowError("rename", filepath.Join(dir, from), err)
	}
	return nil
}

// RemoveBelow removes the file name below dir, following no symlink on the way to it.
// It refuses anything but a regular file, and an absent file is no error.
func RemoveBelow(dir, name string) error {
	parent, base, err := openParentBelow(dir, name, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer unix.Close(parent)

	path := filepath.Join(dir, name)
	var stat unix.Stat_t
	err = unix.Fstatat(parent, base, &stat, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return belowError("stat", path, err)
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG {
		return fmt.Errorf("fsx: %s is not a regular file, so it is not removed", path)
	}
	if err := unix.Unlinkat(parent, base, 0); err != nil && !errors.Is(err, unix.ENOENT) {
		return belowError("remove", path, err)
	}
	return nil
}

// SetModTime sets the access and modification times of the open file f to modTime, to the microsecond.
func SetModTime(f *os.File, modTime time.Time) error {
	stamp := unix.NsecToTimeval(modTime.UnixNano())
	if err := unix.Futimes(int(f.Fd()), []unix.Timeval{stamp, stamp}); err != nil {
		return belowError("set times", f.Name(), err)
	}
	return nil
}

// openParentBelow returns a descriptor of the directory holding rel's last element, and that element.
// With create set it makes the missing directories on the way.
// The caller closes the descriptor.
func openParentBelow(dir, rel string, create bool) (int, string, error) {
	if err := PathGuard(rel); err != nil {
		return -1, "", err
	}
	parts := strings.Split(filepath.Clean(rel), string(filepath.Separator))
	fd, err := unix.Open(dir, openDirFlags, 0)
	if err != nil {
		return -1, "", belowError("open", dir, err)
	}
	walked := dir
	for _, part := range parts[:len(parts)-1] {
		walked = filepath.Join(walked, part)
		if create {
			if err := unix.Mkdirat(fd, part, 0o755); err != nil && !errors.Is(err, unix.EEXIST) {
				unix.Close(fd)
				return -1, "", belowError("mkdir", walked, err)
			}
		}
		next, err := unix.Openat(fd, part, openDirFlags, 0)
		unix.Close(fd)
		if err != nil {
			return -1, "", belowError("open", walked, err)
		}
		fd = next
	}
	return fd, parts[len(parts)-1], nil
}

// belowError wraps a system call's error as the *fs.PathError of op on path.
func belowError(op, path string, err error) error {
	return &fs.PathError{Op: op, Path: path, Err: err}
}
