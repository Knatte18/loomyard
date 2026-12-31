// discussionrecord.go moves a run's Discussion decision record between the run and its board entry.
// It stores the record on the entry when the discussion is approved,
// and it seeds the stored record of a discussed entry into the run.
// It also commits the discussion directory.

package loomcli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// storeDecisionRecord stores record as the decision record of the hub board's entry slug.
// A done entry's refusal matches boardengine.ErrRecordEntryDone under errors.Is.
func storeDecisionRecord(location *lymcwd.Location, slug string, record []byte) error {
	board, err := boardengine.OpenHub(location.HubPath)
	if err != nil {
		return err
	}
	return board.StoreDecisionRecord(slug, record)
}

// approveDiscussion stores the working copy of the discussion decision record on the board entry of the run.
// A done entry keeps the record it last stored, and no resume can change that,
// so its refusal is only logged at Warn.
func approveDiscussion(location *lymcwd.Location, runID string) error {
	record, err := os.ReadFile(loomengine.DiscussionDecisionRecord(location))
	if err != nil {
		return fmt.Errorf("read the decision record to store on the board entry: %w; way forward: restore the record at %s, then resume the run", err, loomengine.DiscussionDecisionRecordRel())
	}
	slug := shedrun.ResolveRunID(location, runID)
	err = storeDecisionRecord(location, slug, record)
	if errors.Is(err, boardengine.ErrRecordEntryDone) {
		logger.Warn("loom: the board entry has landed, so its decision record was not stored", "slug", slug, "error", err)
		return nil
	}
	return err
}

// seedDiscussedRecord seeds a run from its board entry when the entry is flagged discussed and holds its stored record.
// Seeding writes the stored record as the run's decision record, writes the support log when none exists,
// and commits the discussion directory.
// It reports true for a seeded run, which passes over its discussion and plan writing,
// and whose reviews read the record as they read one the run approved.
// An absent entry, or one not flagged discussed, writes nothing and reports false.
func seedDiscussedRecord(location *lymcwd.Location, runID string, record runRecord) (bool, error) {
	readStored := func() ([]byte, bool, error) {
		board, err := boardengine.OpenHub(location.HubPath)
		if err != nil {
			return nil, false, err
		}
		return board.DecisionRecord(shedrun.ResolveRunID(location, runID))
	}
	return seedStoredRecordLocked(record, readStored, func() error { return commitDiscussion(location) })
}

// seedStoredRecordLocked writes the record readStored returns as record, with a support log when none exists,
// and then runs commit.
// It holds the record's decision lock from the read through the commit.
// It writes nothing and reports false when readStored finds no record.
func seedStoredRecordLocked(record runRecord, readStored func() ([]byte, bool, error), commit func() error) (bool, error) {
	release, err := holdDecisionLock(record.path)
	if err != nil {
		return false, err
	}
	defer func() { _ = release() }()
	stored, found, err := readStored()
	if err != nil || !found {
		return false, err
	}
	if err := os.MkdirAll(record.dir, 0o755); err != nil {
		return false, fmt.Errorf("create the discussion directory for the stored decision record: %w", err)
	}
	if err := fsx.AtomicWriteBytes(record.path, stored); err != nil {
		return false, fmt.Errorf("write the stored decision record: %w", err)
	}
	if _, err := os.Stat(record.supportLog); errors.Is(err, fs.ErrNotExist) {
		if err := fsx.AtomicWriteBytes(record.supportLog, loomshed.StoredRecordSupportLog()); err != nil {
			return false, fmt.Errorf("write the support log beside the stored decision record: %w", err)
		}
	} else if err != nil {
		return false, fmt.Errorf("stat the support log: %w", err)
	}
	if err := commit(); err != nil {
		return false, fmt.Errorf("commit the stored decision record: %w", err)
	}
	return true, nil
}

// commitDiscussion commits the discussion artifacts of location's worktree through the fabric.
func commitDiscussion(location *lymcwd.Location) error {
	_, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), location, discussionCommitPathspec(location), loomcore.RunCommitSubject(loomcore.RunCommitDiscussion, seedSlug(location.WorktreeName)), fabricengine.EnvSyncOptions())
	return err
}

// discussionCommitPathspec returns the pathspec a discussion commit stages:
// the whole discussion directory and the plan amendment record.
func discussionCommitPathspec(location *lymcwd.Location) []string {
	paths := []string{loomengine.DiscussionDirRel()}
	return append(paths, amendmentPathspec(location, func(rel string) (bool, error) {
		return fabricengine.PathTracked(location.AnchorPath(), rel)
	})...)
}
