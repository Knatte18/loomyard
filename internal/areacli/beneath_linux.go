//go:build linux

// beneath_linux.go acts on files under a root that agents write, never following a symbolic link.

package areacli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/areaengine"
)

// lockHolderBeneath answers the pid holding an exclusive lock on the file rel under root.
// It answers false when none does, the file not existing included.
func lockHolderBeneath(root, rel string) (int, bool, error) {
	// A pipe planted at the path would otherwise hold the open until a writer comes.
	file, err := areaengine.OpenBeneath(root, rel, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return 0, false, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false, fmt.Errorf("area: %s tells no device and inode", file.Name())
	}
	return areaengine.HostProc().LockHolder(uint64(stat.Dev), stat.Ino)
}

// mkdirBeneath creates the directory rel under root with every missing parent, and fails on a link anywhere on rel.
func mkdirBeneath(root, rel string) error {
	made := "."
	for _, name := range strings.Split(filepath.ToSlash(rel), "/") {
		parent, err := areaengine.OpenBeneath(root, made, os.O_RDONLY|unix.O_DIRECTORY, 0)
		if err != nil {
			return err
		}
		err = unix.Mkdirat(int(parent.Fd()), name, 0o755)
		_ = parent.Close()
		if err != nil && !errors.Is(err, unix.EEXIST) {
			return fmt.Errorf("create %s beneath %s: %w", filepath.Join(made, name), root, err)
		}
		made = filepath.Join(made, name)
	}
	directory, err := areaengine.OpenBeneath(root, made, os.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	return directory.Close()
}

// mkdirPrivateBeneath creates the directory rel under root as mkdirBeneath does, and sets its own mode to 0700.
func mkdirPrivateBeneath(root, rel string) error {
	if err := mkdirBeneath(root, rel); err != nil {
		return err
	}
	directory, err := areaengine.OpenBeneath(root, rel, os.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Chmod(0o700)
}

// replaceBeneath writes data to the file rel under root, creating it with mode when absent.
// It writes a temp file beside rel and renames it over rel, so a reader never sees the file half written.
// It follows no symbolic link on the way.
func replaceBeneath(root, rel string, data []byte, mode uint32) error {
	directory, err := areaengine.OpenBeneath(root, filepath.Dir(rel), os.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	defer directory.Close()
	directoryFD := int(directory.Fd())
	name := filepath.Base(rel)
	tempName := fmt.Sprintf("%s.tmp-%d", name, os.Getpid())
	fd, err := unix.Openat(directoryFD, tempName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, mode)
	if err != nil {
		return fmt.Errorf("create %s beneath %s: %w", tempName, root, err)
	}
	temp := os.NewFile(uintptr(fd), tempName)
	_, err = temp.Write(data)
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = unix.Renameat(directoryFD, tempName, directoryFD, name)
	}
	if err != nil {
		_ = unix.Unlinkat(directoryFD, tempName, 0)
		return fmt.Errorf("write %s beneath %s: %w", rel, root, err)
	}
	return nil
}

// removeSockets removes every socket directly in the directory dir, which is opened with no link followed.
func removeSockets(dir string) error {
	directory, err := areaengine.OpenBeneath(dir, ".", os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer directory.Close()
	entries, err := directory.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Type()&fs.ModeSocket == 0 {
			continue
		}
		if err := unix.Unlinkat(int(directory.Fd()), entry.Name(), 0); err != nil && !errors.Is(err, unix.ENOENT) {
			return fmt.Errorf("remove the socket %s: %w", entry.Name(), err)
		}
	}
	return nil
}
