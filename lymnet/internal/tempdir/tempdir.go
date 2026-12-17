// Package tempdir creates the module's temp directories: one under a base the caller hands in,
// and a locked run directory under a per-user root for a process that has no base of its own.
package tempdir

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/lymnet/internal/filelock"
)

const (
	// rootPrefix starts the root's name under the system temp directory; the user's id follows it.
	rootPrefix = "lymnet-"

	// runPrefix starts every run directory's name, kept to one letter so that socket paths under it stay short.
	runPrefix = "r"

	// lockFileName is the file in a run directory whose lock its owner holds.
	lockFileName = "run.lock"

	// creationGrace is how long a run directory is left alone after its modification time.
	// It covers the window between the directory's creation and its owner's lock.
	creationGrace = 10 * time.Minute
)

// Make creates a directory under base, named from pattern as os.MkdirTemp names it.
// An empty base is refused, since it would put the directory in the bare system temp directory.
func Make(base, pattern string) (string, error) {
	if base == "" {
		return "", fmt.Errorf("create temp directory %q: no base directory handed in", pattern)
	}
	dir, err := os.MkdirTemp(base, pattern)
	if err != nil {
		return "", fmt.Errorf("create temp directory %q: %w", pattern, err)
	}
	return dir, nil
}

// NewRun creates a locked run directory under the user's root in the system temp directory.
// The returned remove releases the lock and deletes the directory with everything in it.
// A directory whose owner died without calling remove is deleted by a later NewRun.
func NewRun() (dir string, remove func() error, err error) {
	root, err := openRoot(os.TempDir())
	if err != nil {
		return "", nil, err
	}
	sweep(root, time.Now())
	dir, err = os.MkdirTemp(root, runPrefix)
	if err != nil {
		return "", nil, fmt.Errorf("create run directory: %w", err)
	}
	lock, err := filelock.Acquire(filepath.Join(dir, lockFileName))
	if err != nil {
		return "", nil, errors.Join(err, os.RemoveAll(dir))
	}
	// The lock goes first, since Windows cannot delete a locked file.
	remove = func() error {
		return errors.Join(lock.Release(), removeTree(dir))
	}
	return dir, remove, nil
}

// openRoot returns the user's root for systemTemp, creating it with mode 0700 when absent.
// A systemTemp that is itself a run directory under such a root yields that root,
// so a child that inherited it works beside its parent and its paths do not grow.
// The root is refused unless it is a real directory, and off Windows unless its mode is exactly 0700.
func openRoot(systemTemp string) (string, error) {
	name := rootPrefix + strconv.Itoa(os.Getuid())
	systemTemp = filepath.Clean(systemTemp)
	root := filepath.Join(systemTemp, name)
	if parent := filepath.Dir(systemTemp); strings.HasPrefix(filepath.Base(systemTemp), runPrefix) && filepath.Base(parent) == name {
		root = parent
	}
	if err := os.Mkdir(root, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", fmt.Errorf("create temp root %s: %w", root, err)
	}
	info, err := os.Lstat(root)
	if err != nil {
		return "", fmt.Errorf("check temp root %s: %w", root, err)
	}
	// Lstat reports a link as no directory.
	if !info.IsDir() || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o700) {
		return "", fmt.Errorf("temp root %s is %s, not a directory of mode 0700; remove it, or make it your own directory of mode 0700", root, info.Mode())
	}
	return root, nil
}

// sweep removes each run directory under root that is past the creation grace at now and whose lock is free.
// It touches no other entry and follows no link.
// A directory it cannot lock or remove stays for the next sweep.
func sweep(root string, now time.Time) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), runPrefix) {
			continue
		}
		info, err := entry.Info()
		if err != nil || now.Sub(info.ModTime()) <= creationGrace {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		lockPath := filepath.Join(dir, lockFileName)
		if lockInfo, err := os.Lstat(lockPath); err == nil && !lockInfo.Mode().IsRegular() {
			continue
		}
		lock, taken, err := filelock.TryAcquire(lockPath)
		if err != nil || !taken {
			continue
		}
		if err := lock.Release(); err != nil {
			continue
		}
		_ = removeTree(dir)
	}
}

// removeTree deletes dir with everything in it, after giving every directory in it owner write permission,
// so that a read-only or unreadable directory does not bar the removal of its entries.
// A link is never followed.
func removeTree(dir string) error {
	// The permission pass is best-effort: the removal reports what still bars it.
	_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return nil
		}
		if info, err := entry.Info(); err == nil && info.Mode().Perm()&0o700 != 0o700 {
			_ = os.Chmod(path, info.Mode().Perm()|0o700)
		}
		return nil
	})
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("remove temp directory %s: %w", dir, err)
	}
	return nil
}
