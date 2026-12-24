// root.go — the per-user temp root: where it lives, how it is created and the checks it must pass.

package lymtemp

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Root is a lym temp root directory that run directories live under.
type Root struct {
	path string
	now  func() time.Time
	// remove, retryNow and sleep drive the sweep's removal and its retries, replaceable to retry without waiting.
	remove   func(string) error
	retryNow func() time.Time
	sleep    func(time.Duration)
	// removeDenied removes a dead directory whose removal was denied permission; nil leaves the denial as the failure.
	removeDenied func(string) error
	// runName draws a candidate run directory name, replaceable to force a taken one.
	runName func() string
}

// Path returns the root's absolute path.
func (r *Root) Path() string {
	return r.path
}

// ProcessRoot opens the temp root for the current user under the system temp directory, creating it when absent.
// It fails, creating nothing, when the root exists but is not a private directory of the user.
func ProcessRoot() (*Root, error) {
	uid := os.Getuid()
	return openRoot(resolveRootPath(os.TempDir(), uid), uid, time.Now)
}

// MkdirPrivate creates the directory at path with mode 0700 when absent.
// The directory must be a real directory of the current user, private to that user.
// Its parent must exist.
func MkdirPrivate(path string) error {
	if err := os.Mkdir(path, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("create the private directory %q: %w", path, err)
	}
	return checkRoot(path, os.Getuid())
}

// openRoot returns the root at path, creating it with mode 0700 when absent.
// The root is checked whatever created it.
// now is the clock the root's sweep reads.
func openRoot(path string, uid int, now func() time.Time) (*Root, error) {
	if err := os.Mkdir(path, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, fmt.Errorf("create lym temp root %q: %w", path, err)
	}
	if err := checkRoot(path, uid); err != nil {
		return nil, err
	}
	return &Root{path: path, now: now, remove: removeTreeMakingWritable, retryNow: time.Now, sleep: time.Sleep, runName: randomRunName}, nil
}

// resolveRootPath returns the root path under tempDir.
// When tempDir is itself a run or session directory under a lym root of uid, it returns that root,
// so a child that inherited such a directory as its system temp directory works beside its parent.
func resolveRootPath(tempDir string, uid int) string {
	if base := filepath.Base(tempDir); strings.HasPrefix(base, runPrefix) || strings.HasPrefix(base, sessionPrefix) {
		parent := filepath.Dir(tempDir)
		if filepath.Base(parent) == rootName(uid) {
			return parent
		}
	}
	return filepath.Join(tempDir, rootName(uid))
}

// checkRealDirectory requires path to be a directory that is neither a link nor an irregular file,
// and returns its file info.
func checkRealDirectory(path string) (fs.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("lym temp root %q: %w", path, err)
	}
	if info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 || !info.IsDir() {
		return nil, fmt.Errorf("lym temp root %q is not a real directory", path)
	}
	return info, nil
}
