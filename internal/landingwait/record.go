// record.go holds the landing wait record's type, its writer and its parser.

package landingwait

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/state"
)

// FileName is the landing wait record's file name in the run's tracked records directory.
const FileName = "landing-waits.json"

// lockSuffix ends the name of the lock guarding a record's rewrite.
const lockSuffix = ".lock"

// The kinds of landing wait a record holds.
const (
	// KindBatch is the batch wait: with no lock held, the run waits for other runs to join its landing batch.
	KindBatch = "landing_batch"
	// KindLockQueue is a wait for another run's turn.
	// It is a stretch of the parent lock wait in which the lock is free.
	// It is also a wait, with no lock held, for queued runs to land first, during which another run may hold the lock.
	KindLockQueue = "lock_queue"
	// KindParentLock is a stretch of the parent lock wait in which another run holds the lock.
	KindParentLock = "parent_lock"
)

// Wait is one landing wait: its kind and the wall-clock stretch it lasted.
type Wait struct {
	Kind string    `json:"kind"`
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// Record holds a run's landing waits in the order they ended.
type Record struct {
	Waits []Wait `json:"waits"`
}

// Append adds wait at the end of the record at path, creating the record and its directory when they are absent.
// The rewrite keeps every key of the file it replaces that the record's type does not declare.
func Append(path string, wait Wait) error {
	err := state.UpdateJSON(path, lock.TrackedFileLockPath(path, lockSuffix), func(rec Record, _ bool) (Record, error) {
		rec.Waits = append(rec.Waits, wait)
		return rec, nil
	})
	if err != nil {
		return fmt.Errorf("landingwait: append a %s wait to %s: %w", wait.Kind, path, err)
	}
	return nil
}

// Parse decodes a landing wait record from data, as a commit of the run's records holds it.
// An unknown key is read and dropped, so a record a newer binary wrote stays readable.
func Parse(data []byte) (Record, error) {
	var rec Record
	if err := json.Unmarshal(data, &rec); err != nil {
		return Record{}, fmt.Errorf("landingwait: decode the landing wait record: %w", err)
	}
	return rec, nil
}
