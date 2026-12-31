// recordwiring.go builds the deps of the two rows that write and seed a run's decision record.

package loomcli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// recordWriteDeps returns the Record-Write row's deps for the worktree at l.
// They cover the record's paths and lock, the run's board entry and its stored decision record, and the record's commit.
// Building it opens nothing: the board is read on each call.
func recordWriteDeps(l *lymcwd.Location, record runRecord) loomshed.RecordWriteDeps {
	return loomshed.RecordWriteDeps{
		RecordPath:     record.path,
		SupportLogPath: record.supportLog,
		DiscussionDir:  record.dir,
		ReadEntry: func() (loomshed.BoardEntry, bool, error) {
			board, err := boardengine.OpenHub(l.HubPath)
			if err != nil {
				return loomshed.BoardEntry{}, false, fmt.Errorf("open the board: %w", err)
			}
			task, found, err := board.GetTask(seedSlug(l.WorktreeName))
			if err != nil {
				return loomshed.BoardEntry{}, false, fmt.Errorf("read the run's board entry: %w", err)
			}
			return loomshed.BoardEntry{Title: task.Title, Brief: task.Brief, Body: task.Body}, found, nil
		},
		ReadStored: func() ([]byte, bool, error) {
			board, err := boardengine.OpenHub(l.HubPath)
			if err != nil {
				return nil, false, fmt.Errorf("open the board: %w", err)
			}
			stored, found, err := board.DecisionRecord(seedSlug(l.WorktreeName))
			if err != nil {
				return nil, false, fmt.Errorf("read the run's stored decision record: %w", err)
			}
			return stored, found, nil
		},
		LockRecord: func() (func() error, error) { return holdDecisionLock(record.path) },
		Commit:     func() error { return commitRunRecord(l, record) },
	}
}

// recordSeedDeps returns the Record-Seed row's deps for the run runID of the worktree at l.
// They share Record-Write's record paths, stored-record read and commit.
// discussionRow is the row of the run's recipe that runs Discussion, empty when it holds none.
// Building it opens nothing: the board and the seed are read on each call.
func recordSeedDeps(l *lymcwd.Location, record runRecord, runID, discussionRow string) loomshed.RecordSeedDeps {
	write := recordWriteDeps(l, record)
	return loomshed.RecordSeedDeps{
		RecordPath:     write.RecordPath,
		SupportLogPath: write.SupportLogPath,
		DiscussionDir:  write.DiscussionDir,
		ReadStored:     write.ReadStored,
		LockRecord:     write.LockRecord,
		Commit:         write.Commit,
		DiscussionRow:  discussionRow,
		Slug:           seedSlug(l.WorktreeName),
		SeedPath:       shedrun.SeedFile(l, runID),
		ReadSeed: func() (loomshed.ReseedValues, error) {
			seed, _, err := shedrun.ReadSeed(l, runID)
			return loomshed.ReseedValues{Recipe: shedrun.RecipeMotif, Driver: seed.Driver, Parent: seed.Params[loomshed.SeedParentParam]}, err
		},
	}
}
