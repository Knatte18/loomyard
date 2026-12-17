// records.go implements the locked, atomic reads and writes of JSON records, and the atomic file write under them.

// Package records is the module's owner of JSON records and of atomic file writes.
//
// A write holds an exclusive advisory lock across the whole rewrite, and a read takes a shared one.
// Every write replaces its file atomically, so a reader never sees part of one.
// No read refuses a field its type does not declare.
// Every record write keeps each key of the file it replaces that the record's Go type does not declare,
// so a record a newer binary wrote loses nothing when an older one rewrites it.
// A kept key lands after the declared ones, in the old file's order, with its raw value, so its exact digits survive.
// A struct merges key by key, matching declared names as encoding/json does,
// and a pointer merges through to its element.
// A map merges the values under keys both files hold and adds no key the new map lacks.
// A slice or array element merges only with an old element that decodes to the same value,
// so an element updated in place loses its unknown keys.
// A type that encodes itself, an interface and a scalar are written whole.
// The package internal/state of the loomyard module holds the same rule for the records outside this module.
package records

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"

	"github.com/Knatte18/lymnet/internal/filelock"
)

// recordMode is the permission of a record file.
const recordMode os.FileMode = 0o600

// ReadJSON reads the record at path under a shared lock at lockPath.
// It returns found false with no error when the file does not exist, and it creates no directory.
// When the lock file's directory is absent it reads without the lock, since no writer can hold one there.
func ReadJSON[T any](path, lockPath string) (T, bool, error) {
	var zero T

	lock, err := filelock.AcquireShared(lockPath)
	switch {
	case err == nil:
		defer lock.Release()
	case !errors.Is(err, fs.ErrNotExist):
		return zero, false, err
	}

	return readUnlocked[T](path)
}

// WriteJSON writes v as the indented JSON record at path under the exclusive lock at lockPath.
// It keeps every key of the file it replaces that T does not declare,
// and it creates the directories of path and lockPath.
func WriteJSON[T any](path, lockPath string, v T) error {
	lock, err := acquireForWrite(path, lockPath)
	if err != nil {
		return err
	}
	defer lock.Release()

	return writeUnlocked(path, v)
}

// UpdateJSON rewrites the record at path with what mutate returns, under one exclusive lock at lockPath.
// The lock spans the read, mutate and the write, so no other writer's value is lost in between.
// A missing file hands mutate the zero T with found false.
// A file that does not decode, or an error from mutate, leaves the file as it is.
// mutate must not take lockPath, since nesting hangs.
// It keeps every key of the replaced file that T does not declare, and creates the directories of path and lockPath.
func UpdateJSON[T any](path, lockPath string, mutate func(cur T, found bool) (T, error)) error {
	lock, err := acquireForWrite(path, lockPath)
	if err != nil {
		return err
	}
	defer lock.Release()

	cur, found, err := readUnlocked[T](path)
	if err != nil {
		return err
	}
	next, err := mutate(cur, found)
	if err != nil {
		return err
	}
	return writeUnlocked(path, next)
}

// WriteFile replaces the file at path with data, with the given mode, making its directory first.
// It writes a temporary file beside the target and renames it over, so a reader never sees a partial write.
func WriteFile(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}

	temp, err := os.CreateTemp(dir, ".tmp-")
	if err != nil {
		return fmt.Errorf("create temp: %w", err)
	}
	// After a successful rename there is nothing left to remove.
	defer os.Remove(temp.Name())
	defer temp.Close()

	if err := temp.Chmod(mode); err != nil {
		return fmt.Errorf("chmod: %w", err)
	}
	if _, err := temp.Write(data); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close: %w", err)
	}
	if err := os.Rename(temp.Name(), path); err != nil {
		return fmt.Errorf("rename: %w", err)
	}
	return nil
}

// acquireForWrite creates the directories of the record at path and of its lock, and takes the exclusive lock.
func acquireForWrite(path, lockPath string) (*filelock.Lock, error) {
	for _, dir := range []string{filepath.Dir(path), filepath.Dir(lockPath)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("mkdir: %w", err)
		}
	}
	return filelock.Acquire(lockPath)
}

// readUnlocked reads and decodes the record at path, returning found false when the file does not exist.
// The caller holds the record's lock.
func readUnlocked[T any](path string) (T, bool, error) {
	var zero T

	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return zero, false, nil
	}
	if err != nil {
		return zero, false, fmt.Errorf("read record: %w", err)
	}

	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		return zero, false, fmt.Errorf("decode record %s: %w", path, err)
	}
	return v, true, nil
}

// writeUnlocked writes v over the record at path, keeping the keys of the old file that T does not declare.
// The caller holds the record's exclusive lock.
func writeUnlocked[T any](path string, v T) error {
	replaced, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read record to keep its unknown keys: %w", err)
	}

	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode record: %w", err)
	}
	if json.Valid(replaced) {
		data = keepUnknown(reflect.TypeFor[T](), replaced, data)
	}

	var indented bytes.Buffer
	if err := json.Indent(&indented, data, "", "  "); err != nil {
		return fmt.Errorf("indent record: %w", err)
	}
	return WriteFile(path, indented.Bytes(), recordMode)
}
