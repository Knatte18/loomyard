// session.go — the session directory: one per owner path under a temp root, swept once that path is gone.

package lymtemp

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// sessionPrefix starts every session directory's name.
	sessionPrefix = "s"

	// sessionHashBytes is how many leading bytes of the owner's SHA-256 a session directory's name carries, as hex.
	sessionHashBytes = 4

	// ownerSuffix ends the name of the file beside a session directory that names the directory's owner path.
	ownerSuffix = ".owner"
)

// SessionDir returns the session directory of owner under the temp root at rootPath, creating it 0700 when absent.
// A process that outlives its starter, such as a confined agent session, takes it as its system temp directory.
// owner is an absolute path whose life bounds the directory's: the root's sweep removes the directory once owner is gone.
// Its name is `s` and the first four bytes of the SHA-256 of owner, hex-encoded, so one owner always gets one directory.
// A file beside the directory names owner, so the session's programs never see it in their temp directory.
// The file is written once, under a temporary name renamed into place, so a sweep never reads a partial one.
// A process whose system temp directory is a session directory takes the root above it as its own.
// It fails when owner is not absolute or does not exist, since a sweep would remove the directory at once.
// It fails when the directory exists but is not a private directory of the user.
// It also fails when the owner file cannot be written, or names another owner whose path hashes to the same name.
func SessionDir(rootPath, owner string) (string, error) {
	// A relative owner would be judged against the sweeping process's working directory, not the caller's.
	if !filepath.IsAbs(owner) {
		return "", fmt.Errorf("session directory owner %q is not an absolute path", owner)
	}
	if _, err := os.Lstat(owner); err != nil {
		return "", fmt.Errorf("session directory owner %q is not usable, so the sweep would remove the directory: %w", owner, err)
	}
	sum := sha256.Sum256([]byte(owner))
	dir := filepath.Join(rootPath, sessionPrefix+hex.EncodeToString(sum[:sessionHashBytes]))
	if err := MkdirPrivate(dir); err != nil {
		return "", err
	}
	if err := writeSessionOwner(dir, owner); err != nil {
		return "", err
	}
	return dir, nil
}

// writeSessionOwner writes owner into the owner file of the session directory dir, unless that file already names owner.
// An owner file naming another owner is an error, since two owners must not share one directory.
func writeSessionOwner(dir, owner string) error {
	path := dir + ownerSuffix
	existing, err := os.ReadFile(path)
	if err == nil {
		if string(existing) != owner {
			return fmt.Errorf("the session directory %q is owned by %q, and %q hashes to the same name", dir, existing, owner)
		}
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read the owner file of the session directory %q: %w", dir, err)
	}
	file, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("create the owner file of the session directory %q: %w", dir, err)
	}
	_, writeErr := file.WriteString(owner)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return errors.Join(fmt.Errorf("write the owner file of the session directory %q: %w", dir, err), os.Remove(file.Name()))
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return errors.Join(fmt.Errorf("place the owner file of the session directory %q: %w", dir, err), os.Remove(file.Name()))
	}
	return nil
}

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

// removeSessionDirectory removes the session directory at path through removeRunDirectory's retries, then its owner file.
// The owner file goes last, so a directory a failed removal leaves is still judged by the next sweep.
func removeSessionDirectory(r *Root, path string, deadline *time.Time) error {
	if err := removeRunDirectory(r, path, deadline); err != nil {
		return err
	}
	return ignoreNotExist(os.Remove(path + ownerSuffix))
}
