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

// copyDecisionRecord gives the slug to, which no saved entry holds yet, the decision record of the slug from.
// It leaves the file of from in place and returns its path, for the caller to remove once the rename is saved.
// The path is empty when there is no file to remove.
// When from has no record file, any file at the name of to is removed:
// a file at a fresh slug's name is always an orphan the renamed entry must not adopt.
// A from whose record name is not a plain file name is logged and keeps its record:
// no file outside the board directory is ever read or removed.
func copyDecisionRecord(boardPath, from, to string) (formerPath string, err error) {
	if !plainDecisionFile(from) {
		logger.Warn("boardengine: a renamed entry's old slug names no plain file, so its decision record is left in place", "slug", from)
		return "", nil
	}
	oldPath := filepath.Join(boardPath, DecisionFileName(from))
	newPath := filepath.Join(boardPath, DecisionFileName(to))
	record, err := os.ReadFile(oldPath)
	if errors.Is(err, fs.ErrNotExist) {
		if err := os.Remove(newPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("remove the orphaned decision record %s at the new slug's name: %w: nothing was renamed; remove it by hand, then rename again", newPath, err)
		}
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read the entry's decision record: %w: nothing was renamed; make %s a readable file, then rename again", err, oldPath)
	}
	if err := fsx.AtomicWriteBytes(newPath, record); err != nil {
		return "", fmt.Errorf("copy the entry's decision record to the new slug: %w: nothing was renamed; clear what blocks %s, then rename again", err, newPath)
	}
	// On a case-insensitive file system, slugs that differ only in case name one file.
	oldInfo, oldErr := os.Stat(oldPath)
	newInfo, newErr := os.Stat(newPath)
	if oldErr == nil && newErr == nil && os.SameFile(oldInfo, newInfo) {
		return "", nil
	}
	return oldPath, nil
}

// removeDecisionFile removes the decision record file at path, and an absent file is no failure.
// A failed removal is only logged, since an orphaned file is unread while its slug carries no flag.
func removeDecisionFile(path string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		logger.Warn("boardengine: the decision record of a slug off the board could not be removed", "path", path, "error", err)
	}
}

// removeDroppedDecisionRecords removes the record file of each slug in loaded that after lacks.
// loaded and after are the entries before and after a saved write; loaded already has any rename applied.
// A slug whose record name is not a plain file name is logged and keeps its record:
// no file outside the board directory is ever removed.
func removeDroppedDecisionRecords(boardPath string, loaded, after []Task) {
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
		removeDecisionFile(filepath.Join(boardPath, DecisionFileName(task.Slug)))
	}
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
