// recordsstage.go — the staged copies of a write of the drift records.
// They tell a write that stopped before its commit from a hand edit.

package driftengine

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/state"
)

// recordCopy is the content of one guarded record as a commit holds it.
type recordCopy struct {
	name, path string
	data       []byte
	found      bool
}

// stagedPath returns the path of the staged copy of the record file called name.
func stagedPath(p Paths, name string) string {
	return filepath.Join(p.RecordsStageDir, name)
}

// stageRecord writes value as the staged copy of the record file called name, whose durable file is at path.
// The copy keeps the keys of the durable file that the value's type does not declare.
func stageRecord[T any](p Paths, name, path string, value T) error {
	durable, found, err := readRecordFile(path)
	if err != nil {
		return err
	}
	if found {
		if err := writeRecordBytes(p, name, stagedPath(p, name), durable); err != nil {
			return err
		}
	}
	lock, err := recordLock(p, name)
	if err != nil {
		return err
	}
	if err := state.WriteJSON(stagedPath(p, name), lock, value); err != nil {
		return fmt.Errorf("drift: stage %s: %w", name, err)
	}
	return nil
}

// publishRecord writes the staged copy of the record file called name to its durable path.
func publishRecord(p Paths, name, path string) error {
	data, err := os.ReadFile(stagedPath(p, name))
	if err != nil {
		return fmt.Errorf("drift: read the staged %s: %w", name, err)
	}
	return writeRecordBytes(p, name, path, data)
}

// writeRecordBytes writes data verbatim to path under the lock of the record file called name.
func writeRecordBytes(p Paths, name, path string, data []byte) error {
	lock, err := recordLock(p, name)
	if err != nil {
		return err
	}
	if err := state.WriteFile(path, lock, data); err != nil {
		return fmt.Errorf("drift: write %s: %w", name, err)
	}
	return nil
}

// clearStage removes the staged copies.
func clearStage(p Paths) error {
	if err := os.RemoveAll(p.RecordsStageDir); err != nil {
		return fmt.Errorf("drift: remove the staged records: %w", err)
	}
	return nil
}

// holdsStoppedWrite reports whether each record file on disk is its committed copy or its staged one.
// It is false when a staged copy is missing.
func holdsStoppedWrite(p Paths, committed ...recordCopy) (bool, error) {
	for _, record := range committed {
		staged, isStaged, err := readRecordFile(stagedPath(p, record.name))
		if err != nil {
			return false, err
		}
		onDisk, present, err := readRecordFile(record.path)
		if err != nil {
			return false, err
		}
		isCommitted := present == record.found && bytes.Equal(onDisk, record.data)
		if !isStaged || !isCommitted && !(present && bytes.Equal(onDisk, staged)) {
			return false, nil
		}
	}
	return true, nil
}

// dropStoppedWrite puts the records back as their newest Drift-Records commit holds them, and commits them so.
// The caller holds the lock over both records.
func dropStoppedWrite(d Deps) error {
	if err := restoreLocked(d); err != nil {
		return err
	}
	digest, err := currentDigest(d.Paths)
	if err != nil {
		return err
	}
	// Another commit of the drift directory may hold the stopped write.
	// A later write of the same bytes would then have nothing to commit, and its trailer would be lost.
	return commitRecords(d, []fabriclayout.Trailer{{Key: RecordsTrailerKey, Value: digest}})
}
