// parkmark.go reads and clears a run's park mark, which its plan-ahead record holds.
// It also judges from the mark whether the run of a present pair is parked.
// The mark is the row a run waiting on a pending dependency parked at.

package pairteardown

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/state"
)

// judgedParked reports whether slug's run is judged parked from the park mark committed in its present task worktree.
// The run's other records are read only when the committed record holds a mark,
// so a failure of those reads never reaches a run that holds none.
// A worktree with no records checkout holds no mark,
// and a record that does not decode reads as holding none, with a warning.
func (t *Teardown) judgedParked(slug string) (bool, error) {
	task, err := t.taskLocation(slug)
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(fabricengine.RecordsWorktree(task)); os.IsNotExist(err) {
		return false, nil
	}
	mark, err := CommittedParkMark(task)
	if errors.Is(err, state.ErrDecode) {
		logger.Warn("pairteardown: the plan-ahead record does not decode, so the run is read with no park mark", "slug", slug, "error", err)
		return false, nil
	}
	if err != nil || mark == "" {
		return false, err
	}
	records, inputs, err := ReadRun(t.prime, slug)
	if err != nil {
		return false, err
	}
	reading, _ := runfsm.Judge(records, inputs, runfsm.Aside{})
	return reading.State == runfsm.Parked, nil
}

// CommittedParkMark reads the park mark of the committed plan-ahead record.
// It reads at HEAD of the task worktree's records checkout.
// It returns the row the run parked at, empty when the run is not parked or HEAD holds no record.
// The working file is never read: a mark written and not yet committed has not parked the run.
func CommittedParkMark(task *lymcwd.Location) (string, error) {
	_, record, err := committedPlanAhead(task)
	return record.Parked, err
}

// committedPlanAhead reads the plan-ahead record at HEAD of the task worktree's records checkout.
// It returns the record's bytes beside the parsed record, and no bytes and the zero record when HEAD holds none.
func committedPlanAhead(task *lymcwd.Location) ([]byte, loomshed.PlanAheadRecord, error) {
	data, found, err := fabricengine.CommittedAnchoredFile(task, loomengine.PlanAheadRecordRel())
	if err != nil || !found {
		return nil, loomshed.PlanAheadRecord{}, err
	}
	record, err := loomshed.ParsePlanAhead(data)
	return data, record, err
}

// originParkMark reads the park mark of slug's plan-ahead record at the tip of its records branch's remote-tracking ref.
// It returns an empty mark when the ref or the record is absent.
// It opens its repositories through handles.
func originParkMark(handles *fabricengine.RepoHandles, prime *lymcwd.Location, slug string) (string, error) {
	data, found, err := fabricengine.OriginRunRecordsFile(handles, prime, slug, loomengine.PlanAheadRecordRel())
	if err != nil || !found {
		return "", err
	}
	return parkMarkOf(data)
}

// parkMarkOf returns the park mark of the plan-ahead record encoded in data.
func parkMarkOf(data []byte) (string, error) {
	record, err := loomshed.ParsePlanAhead(data)
	if err != nil {
		return "", err
	}
	return record.Parked, nil
}

// ClearParkMark clears the park mark of the plan-ahead record in the task worktree and commits the clear with message.
// With settle, it also marks a record holding a merged tip that is not settled as merged and settled.
// A parked run holds no merged tip, so the settle never waits for a mark.
// It writes and commits only while the working record or the committed one holds the mark or owes the settle,
// so a write that a crash or a failed commit left uncommitted is committed.
// A working record that is gone while the committed one holds the mark is written back from it, without the mark.
// A worktree with no records checkout has nothing to clear.
func ClearParkMark(task *lymcwd.Location, settle bool, message string) error {
	if _, err := os.Stat(fabricengine.RecordsWorktree(task)); os.IsNotExist(err) {
		return nil
	}
	recordPath, lockPath := loomengine.PlanAheadRecordPath(task), loomengine.PlanAheadRecordLockPath(task)
	record, found, err := loomshed.ReadPlanAhead(recordPath, lockPath)
	if err != nil {
		return err
	}
	settles := func(r loomshed.PlanAheadRecord) bool { return settle && r.MergedTip != "" && !r.Settled }
	if record.Parked == "" && !settles(record) {
		data, committed, err := committedPlanAhead(task)
		// A record that is gone was removed on purpose unless the committed one is still parked.
		if err != nil || (committed.Parked == "" && !(found && settles(committed))) {
			return err
		}
		if !found {
			// The bytes are written back as committed, so the rewrite below keeps the keys the type does not declare.
			if err := os.MkdirAll(filepath.Dir(recordPath), 0o755); err != nil {
				return err
			}
			if err := fsx.AtomicWriteBytes(recordPath, data); err != nil {
				return fmt.Errorf("write back the plan-ahead record: %w", err)
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return err
	}
	err = loomshed.UpdatePlanAhead(recordPath, lockPath, func(current loomshed.PlanAheadRecord, _ bool) (loomshed.PlanAheadRecord, error) {
		if settles(current) {
			current.Merged, current.Settled = true, true
		}
		current.Parked = ""
		return current, nil
	})
	if err != nil {
		return fmt.Errorf("write the plan-ahead record: %w", err)
	}
	rel := loomengine.PlanAheadRecordRel()
	if _, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), task, []string{rel}, message, fabricengine.EnvSyncOptions()); err != nil {
		return fmt.Errorf("commit the plan-ahead record: %w", err)
	}
	return nil
}
