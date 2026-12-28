// cache.go polls a state file for a status pane and keeps its last good decode, taking no lock.

package statuspane

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/shedengine"
)

// errUnchangedSinceFailure is the failure of a poll whose file still has the modification time of its failed read.
var errUnchangedSinceFailure = errors.New("state file unchanged since its failed read")

// Poll is the answer to one poll of a state file.
type Poll[T any] struct {
	// Value is the decoded file, the last good one while a first failure is being tolerated.
	Value T
	// Found reports that Value holds a decoded file; false for an absent file and for an unreadable one.
	Found bool
	// Unreadable reports that the file has failed to read or decode at two polls in a row,
	// or at a later poll of the same failed modification time.
	Unreadable bool
}

// Cache polls one state file and holds its last good decode, so polling an unchanged file is cheap.
// It is not safe for concurrent use.
type Cache[T any] struct {
	read      func(path string) (value T, found bool, err error)
	failed    func(err error)
	modTime   time.Time
	value     T
	haveValue bool
	// failures counts the failed polls in a row;
	// failedModTime is the modification time of the last failed read, when it got that far.
	failures       int
	failedModTime  time.Time
	failedModKnown bool
}

// StatusPoll is the answer to one poll of a shed run's status file.
type StatusPoll = Poll[shedengine.Status]

// StatusCache polls the status file of one shed run.
type StatusCache = Cache[shedengine.Status]

// NewCache returns an empty cache of a file that read decodes.
// read reports false for an absent file and takes no lock, which is safe only for a file that is written atomically.
// failed is told the error of each failed poll; a nil failed drops it.
func NewCache[T any](read func(path string) (value T, found bool, err error), failed func(err error)) *Cache[T] {
	return &Cache[T]{read: read, failed: failed}
}

// NewStatusCache returns an empty cache of a shed run's status file.
// It reads the file without the run's status lock, so a poll never blocks or slows a run.
func NewStatusCache() *StatusCache {
	return NewCache(readStatus, nil)
}

// readStatus decodes the status file at path, and reports false when it is absent.
func readStatus(path string) (shedengine.Status, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return shedengine.Status{}, false, nil
	}
	if err != nil {
		return shedengine.Status{}, false, err
	}
	var status shedengine.Status
	if err := json.Unmarshal(data, &status); err != nil {
		return shedengine.Status{}, false, fmt.Errorf("decode %s: %w", path, err)
	}
	return status, true, nil
}

// Poll reads the file at path, which is the same at every call.
// It decodes the file only when its modification time differs from the last good decode's.
// An absent file is Found false and no failure.
// A failed stat, read or decode counts as a failure.
// The first failure in a row returns the last good value, with Found false when there was none.
// A second in a row, or a later poll of the same failed modification time, returns Unreadable.
// The next good decode clears the count.
func (c *Cache[T]) Poll(path string) Poll[T] {
	info, err := os.Stat(path)
	var modTime time.Time
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// The reader's not-found answer below is the one absent branch, which also covers a file removed after this stat.
	case err != nil:
		return c.fail(time.Time{}, false, err)
	default:
		modTime = info.ModTime()
		if c.failedModKnown && modTime.Equal(c.failedModTime) {
			return c.fail(modTime, true, errUnchangedSinceFailure)
		}
		if c.haveValue && modTime.Equal(c.modTime) {
			return Poll[T]{Value: c.value, Found: true}
		}
	}

	value, found, err := c.read(path)
	if err != nil {
		return c.fail(modTime, !modTime.IsZero(), err)
	}
	if !found {
		*c = Cache[T]{read: c.read, failed: c.failed}
		return Poll[T]{}
	}

	c.value, c.haveValue, c.modTime = value, true, modTime
	c.failures, c.failedModKnown = 0, false
	return Poll[T]{Value: value, Found: true}
}

// fail records one poll failed with err, whose modification time is modTime when known, and answers it.
func (c *Cache[T]) fail(modTime time.Time, known bool, err error) Poll[T] {
	if c.failed != nil {
		c.failed(err)
	}
	c.failures++
	c.failedModTime, c.failedModKnown = modTime, known
	if c.failures >= 2 {
		return Poll[T]{Unreadable: true}
	}
	return Poll[T]{Value: c.value, Found: c.haveValue}
}
