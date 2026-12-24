// session.go — judges and removes a session directory: one an owner path bounds, swept once that path is gone.

package lymtemp

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// sessionPrefix starts every session directory's name.
	sessionPrefix = "s"

	// ownerSuffix ends the name of the file beside a session directory that names the directory's owner path.
	ownerSuffix = ".owner"
)

// sessionOwnerGone reports whether path is a session directory whose owner file names a path that no longer exists.
// deadRuns holds run directories the sweep has judged dead but not removed, which count as gone owners too.
// A session directory with no owner file, or one naming no absolute path, is never gone, since nothing bounds its life.
// A path that is no directory, is a link, or vanishes mid-check is not gone and no error.
func sessionOwnerGone(path string, deadRuns map[string]bool) (bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return false, ignoreNotExist(err)
	}
	if !info.Mode().IsDir() {
		return false, nil
	}
	owner, err := os.ReadFile(path + ownerSuffix)
	if err != nil {
		return false, ignoreNotExist(err)
	}
	if !filepath.IsAbs(string(owner)) {
		return false, nil
	}
	if deadRuns[filepath.Clean(string(owner))] {
		return true, nil
	}
	_, err = os.Lstat(string(owner))
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	return false, err
}

// orphanOwnerFile reports whether path is an owner file whose session directory is gone.
// A temporary owner file a crash left counts as an owner file.
// A path that is no regular file, carries no owner suffix after the session prefix, or vanishes mid-check is no orphan.
func orphanOwnerFile(path string) (bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return false, ignoreNotExist(err)
	}
	if !info.Mode().IsRegular() {
		return false, nil
	}
	base := filepath.Base(path)
	cut := strings.Index(base, ownerSuffix)
	if cut <= len(sessionPrefix) {
		return false, nil
	}
	_, err = os.Lstat(filepath.Join(filepath.Dir(path), base[:cut]))
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	return false, err
}

// removeOrphanOwnerFile removes the orphaned owner file at path; a file already gone counts as removed.
func removeOrphanOwnerFile(_ *Root, path string, _ *time.Time) error {
	return ignoreNotExist(os.Remove(path))
}

// removeSessionDirectory removes the session directory at path, with the retries a run directory gets,
// and its owner file.
// The owner file goes last, so a directory a failed removal leaves is still judged by the next sweep.
func removeSessionDirectory(r *Root, path string, deadline *time.Time) error {
	if err := removeRunDirectory(r, path, deadline); err != nil {
		return err
	}
	return ignoreNotExist(os.Remove(path + ownerSuffix))
}
