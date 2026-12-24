// decision.go holds a board entry's decision record: storing it, reading it, and the check of the discussed key in a write payload.
// The record is the file decision-<slug>.md in the board directory, and the entry's Discussed flag marks that a record was stored.

package boardengine

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/logger"
)

// ErrRecordEntryDone is the error a caller checks with `errors.Is` after a decision record store on a done entry.
var ErrRecordEntryDone = errors.New("a landed entry keeps the decision record it last stored")

// DecisionRecordError reports a rename that saved the entry under its new slug:
// moving or clearing its decision record file failed.
type DecisionRecordError struct {
	Err error
}

// Error returns the message of the failed record step.
func (e *DecisionRecordError) Error() string { return e.Err.Error() }

// Unwrap returns the failed record step's error.
func (e *DecisionRecordError) Unwrap() error { return e.Err }

// DecisionFileName returns the name of the decision record file of the entry slug, the one place the name is formed.
func DecisionFileName(slug string) string {
	return decisionFilePrefix + slug + decisionFileSuffix
}

// StoreDecisionRecord writes record as the decision record of the entry slug under the write lock,
// and flags the entry as discussed.
// The write also stamps the entry's `RecordBodySHA256` with the sha256 of the entry's current body.
// A flag is never stored without its record file: the file is written first, so a crash leaves a file with no flag.
// It writes nothing when the entry is already flagged, its stamp matches its body,
// and the record file already holds record.
// It changes only the flag, the stamp and the record file, even for an entry a run holds.
// Every other field of that entry stays locked.
// The entry must exist, and on a done entry the error matches `ErrRecordEntryDone` under `errors.Is`.
func (b *Board) StoreDecisionRecord(slug string, record []byte) error {
	recording := *b
	_, _, err := recording.boardCriticalSection(func(store *Store) (any, error) {
		i, found := store.index(slug)
		if !found {
			return nil, fmt.Errorf("no board entry %q to store the decision record on: restore the entry with `lym board upsert`, then re-run the step that stored", slug)
		}
		if isDone(store.tasks[i]) {
			return nil, fmt.Errorf("entry %q: %w: the run ledger sets aside a board commit whose entries have all ended, so a record stored now would not reach origin", slug, ErrRecordEntryDone)
		}
		name := DecisionFileName(slug)
		stamp := bodySHA256(store.tasks[i].Body)
		current, readErr := os.ReadFile(filepath.Join(b.boardPath, name))
		held := readErr == nil && bytes.Equal(current, record)
		if held && store.tasks[i].Discussed && store.tasks[i].RecordBodySHA256 == stamp {
			return noWrite{}, nil
		}
		if err := fsx.AtomicWrite(b.boardPath, name, string(record)); err != nil {
			return nil, fmt.Errorf("write decision record %s: %w", name, err)
		}
		// The flag change already reports a first store, so it does not count as a replacement.
		if !held && store.tasks[i].Discussed {
			recording.recordReplaced = slug
		}
		store.tasks[i].Discussed = true
		store.tasks[i].RecordBodySHA256 = stamp
		return nil, nil
	}, nil)
	return err
}

// bodySHA256 returns the hex sha256 of body.
func bodySHA256(body string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:])
}

// recordBodyChanged reports whether task's body differs from the body its decision record was last stored against.
// An entry with no RecordBodySHA256 reports false.
func recordBodyChanged(task Task) bool {
	return task.RecordBodySHA256 != "" && task.RecordBodySHA256 != bodySHA256(task.Body)
}

// bodyEditRecordWarning returns the warning for a write that took an entry from before to after.
// It is set when the write changed the body of an open, discussed entry whose record file exists,
// and the entry's `RecordBodySHA256` is not the new body's digest, an absent stamp included.
// It names the upsert that replaces the stored record before the run starts.
// It also names the verb that amends the record of a started run.
// It is also set when the write changed the body of a beam project whose run holds its project record:
// the warning then says a body edit does not reach its runs,
// and it names the verb that records a scope change on the record.
// It is empty for every other write.
func (b *Board) bodyEditRecordWarning(before, after Task) string {
	if before.Body != after.Body && ProjectRecordHeld(before) {
		return fmt.Sprintf("beam project %q has a project record, and the runs under the beam read that record, never the body, so this body edit does not reach them; "+
			"when the edit changes the project's scope, record it with `lym loom decision add %s` from the orch that drives the beam",
			after.Slug, after.Slug)
	}
	if before.Body == after.Body || !after.Discussed || isDone(after) ||
		after.RecordBodySHA256 == bodySHA256(after.Body) || !b.recordStored(after.Slug) {
		return ""
	}
	return fmt.Sprintf("entry %q has a stored decision record, and its run reads that record, never the body, so this body edit does not reach the run; "+
		"before the run starts, fold the edit into the record `lym board get '{\"slug\":\"%s\"}' --record` prints and store it with `lym board upsert '{\"slug\":\"%s\"}' --record-file <record.md>`; "+
		"once the run has a task worktree, record it with `lym loom decision add %s`",
		after.Slug, after.Slug, after.Slug, after.Slug)
}

// recordStored reports whether the decision record file of the entry slug exists in the board directory.
func (b *Board) recordStored(slug string) bool {
	_, err := os.Stat(filepath.Join(b.boardPath, DecisionFileName(slug)))
	return err == nil
}

// DecisionRecord returns the decision record of the entry selector names, a slug string, a numeric id or a Handle.
// It reads without the lock.
// The bool is true only when the entry exists, carries the discussed flag and its record file exists;
// an absent entry, an unflagged one and a flagged one with no file each answer false.
// The error carries the read's own error, and a missing file gives no error.
func (b *Board) DecisionRecord(selector any) ([]byte, bool, error) {
	task, found, err := b.GetTask(selector)
	if err != nil || !found || !task.Discussed {
		return nil, false, err
	}
	record, err := os.ReadFile(filepath.Join(b.boardPath, DecisionFileName(task.Slug)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read decision record: %w", err)
	}
	return record, true, nil
}

// followDecisionRecords makes the record files follow the entries a saved write changed.
// loaded and after are the entries before and after the write; loaded already has any rename applied.
// renamedFrom is the renamed entry's old slug and empty for any other write.
// A rename moves the old slug's record file to the new slug's name.
// When the old file is absent, any file at the new slug's name is removed, flagged entry or not:
// a file at a fresh slug's name is always an orphan the renamed entry must not adopt.
// The only error returned is a `*DecisionRecordError` from the rename step.
// Each slug in loaded that after lacks loses its record file;
// a failed removal is only logged, since an orphaned file is unread while its slug carries no flag.
// A slug whose record name is not a plain file name is logged and keeps its record:
// no file outside the board directory is ever moved or removed.
func followDecisionRecords(boardPath string, loaded, after []Task, renamedFrom, renamedTo string) error {
	var renameErr error
	if renamedFrom != "" && !plainDecisionFile(renamedFrom) {
		logger.Warn("boardengine: a renamed entry's old slug names no plain file, so its decision record is left in place", "slug", renamedFrom)
	} else if renamedFrom != "" {
		oldPath := filepath.Join(boardPath, DecisionFileName(renamedFrom))
		newPath := filepath.Join(boardPath, DecisionFileName(renamedTo))
		err := os.Rename(oldPath, newPath)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if err := os.Remove(newPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
				renameErr = fmt.Errorf("rename saved the entry, but the orphaned decision record %s at the new slug's name could not be removed: %w: remove the file by hand, or the entry reads it as its own record", newPath, err)
			}
		case err != nil:
			renameErr = fmt.Errorf("rename moved the entry but not its decision record: %w: the record stays at %s until the entry's next Discussion approval stores it under the new slug", err, oldPath)
		}
	}

	kept := make(map[string]bool, len(after))
	for _, task := range after {
		kept[task.Slug] = true
	}
	for _, task := range loaded {
		if kept[task.Slug] {
			continue
		}
		if !plainDecisionFile(task.Slug) {
			logger.Warn("boardengine: a removed entry's slug names no plain file, so no decision record is removed for it", "slug", task.Slug)
			continue
		}
		path := filepath.Join(boardPath, DecisionFileName(task.Slug))
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			logger.Warn("boardengine: a removed entry's decision record could not be removed", "slug", task.Slug, "path", path, "error", err)
		}
	}
	if renameErr != nil {
		return &DecisionRecordError{Err: renameErr}
	}
	return nil
}

// plainDecisionFile reports whether the decision record name of slug names a file directly in the board directory.
func plainDecisionFile(slug string) bool {
	name := DecisionFileName(slug)
	return filepath.Base(name) == name
}

// checkDiscussedPayload judges the discussed key of an upsert payload against the stored entry fields["slug"] names.
// The entry counts as unflagged when the store holds none.
// The discussed value must be a bool equal to the stored value, or false for a new entry.
// The key is then dropped from fields.
func checkDiscussedPayload(s *Store, fields map[string]any) error {
	value, carried := fields["discussed"]
	if !carried {
		return nil
	}
	slug, _ := fields["slug"].(string)
	stored, _ := s.GetTask(slug)
	if proposed, isBool := value.(bool); !isBool || proposed != stored.Discussed {
		return fmt.Errorf("entry %q: the discussed flag is never set by hand: lym sets it when a Discussion is approved, and `lym loom decision store` re-copies the record of a run past its approval; drop the discussed key from the payload", slug)
	}
	delete(fields, "discussed")
	return nil
}
