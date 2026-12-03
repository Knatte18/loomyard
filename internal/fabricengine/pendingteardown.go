// pendingteardown.go holds the pending-teardown record, which names a remote teardown that did not finish.
// The command writes the record before it hands a remote teardown job to its detached child.
// The child removes it once the job has run with no failed step, and keeps it with the way forward of a step that failed.
// PendingTeardowns lists the records no running teardown holds.
// SettleGonePairTeardown drops the record of a pair of which nothing remains.

package fabricengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/state"
)

// pendingTeardownSuffix ends the file name of a pending-teardown record, which sits beside the slug's teardown lock.
const pendingTeardownSuffix = ".pending.json"

// pendingTeardownPath returns the pending-teardown record of slug in the hub at hubPath.
func pendingTeardownPath(hubPath, slug string) string {
	return filepath.Join(filepath.Dir(fabriclayout.TeardownLockPath(hubPath, slug)), slug+pendingTeardownSuffix)
}

// writePendingTeardown records job, handed to a detached child at handedAt, as pending.
func writePendingTeardown(hubPath string, job fabriccore.TeardownJob, handedAt time.Time) error {
	path := pendingTeardownPath(hubPath, job.Slug)
	return state.WriteJSON(path, path+".lock", fabriccore.PendingTeardownOf(job, handedAt))
}

// keepFailedTeardown keeps the pending-teardown record of job and writes the ways forward of its failed steps into it.
// The listing then names what each failed step needs, in step order and each way forward once.
// A job with no record gets one.
// A failed write is logged; a record left on disk then names the way forward its own fields give.
func keepFailedTeardown(hubPath string, job fabriccore.TeardownJob, failures []fabriccore.TeardownStepFailure) {
	path := pendingTeardownPath(hubPath, job.Slug)
	err := state.UpdateJSON(path, path+".lock", func(record fabriclayout.PendingTeardown, found bool) (fabriclayout.PendingTeardown, error) {
		if !found {
			record = fabriccore.PendingTeardownOf(job, time.Now())
		}
		record.WayForward = fabriccore.TeardownWayForwards(failures)
		return record, nil
	})
	if err != nil {
		logger.Warn("fabricengine: a failed remote step was not written to the pending teardown record", "slug", job.Slug, "error", err)
	}
}

// clearPendingTeardown removes the pending-teardown record of slug, and does nothing when none exists.
// A failed removal is logged: the record then names a re-run that finds nothing left to do.
func clearPendingTeardown(hubPath, slug string) {
	removePendingRecord(pendingTeardownPath(hubPath, slug))
}

// runPendingClear removes the pending-teardown record at the action's Path; it never fails.
func runPendingClear(_ *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	removePendingRecord(action.Path)
	return fabriccore.Produced{}, nil
}

// removePendingRecord removes the pending-teardown record at path, and does nothing when none exists.
// A failed removal is logged.
func removePendingRecord(path string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		logger.Warn("fabricengine: pending teardown record not removed", "path", path, "error", err)
	}
}

// SettleGonePairTeardown drops the pending-teardown record of slug once its pair is gone, locally and on origin.
// It reports whether it dropped one.
// The result of a dropped record names the settling as its one step.
// Its stray path is a path at the pair's task worktree location that is no worktree.
// The result records the mutations of the call, a failed one included.
// It first pushes the slug's archive tags that origin lacks.
// The unfinished teardown may hold such a tag on this machine alone.
// A failed push returns an error wrapping ErrArchiveFailed and keeps the record.
// A slug with no record, or with any part of its pair left, is left as it is.
// It holds the slug's teardown lock exclusive, and the refusal of a held lock names rerun as the command to run again.
func (t *Topology) SettleGonePairTeardown(l *lymcwd.Location, slug, rerun string) (res fabriclayout.RemoveResult, settled bool, err error) {
	rec := NewMutations(l.HubPath)
	defer func() { res.Mutations = rec.Snapshot() }()

	lockPair := func(phase fabriccore.Phase) (func(), error) {
		if phase != fabriccore.PhaseUnderLock {
			return func() {}, nil
		}
		return t.lockPairTeardown(rec, l, slug, false, "re-run `"+rerun+"`")
	}
	reader := newSnapshotReader(l.HubPath, nil)
	reader.field(fabriccore.FieldSettleRecord, func(snapshot *fabriccore.Snapshot) error {
		facts := &snapshot.Settle
		facts.Slug, facts.TaskPath = slug, WorktreePath(l, slug)
		facts.RecordPath = pendingTeardownPath(l.HubPath, slug)
		facts.RecordPresent = pathPresent(facts.RecordPath)
		return nil
	})
	reader.field(fabriccore.FieldSettle, func(snapshot *fabriccore.Snapshot) (err error) {
		facts := &snapshot.Settle
		if facts.Pair, err = t.inspectPair(reader, l, slug); err != nil {
			return err
		}
		// A pair with a part left costs no network call.
		if !facts.Pair.Remains() {
			facts.OnOrigin, err = t.originPairBranch(l, slug)
		}
		return err
	})
	snapshot, err := runRule(fabriccore.SettleGonePair, fabriccore.SettleGonePair(fabriccore.Snapshot{}), reader, lockPair, newRunEnv(t, l, rec, reader), nil)
	if err != nil {
		return res, false, err
	}
	if failed, ok := fabriccore.FirstFailure(snapshot); ok {
		return res, false, failed.Err
	}
	res, settled = fabriccore.SettleResult(snapshot)
	return res, settled, nil
}

// PendingTeardowns lists the hub's remote teardowns that did not finish, in slug order:
// those whose detached child ended before its job did, and those whose remote step failed.
// A record whose slug's teardown lock a process holds exclusive is a teardown still running and is not listed.
// The lock is probed shared, so the probe holds back no push of the pair.
// Each listed record carries what finishes its teardown:
// the way forward of its failed step, or else the re-run, behind the hand push of the archive tag of a tip it carries.
// A hub with no record lists none, as an empty slice.
func PendingTeardowns(hubPath string) ([]fabriclayout.PendingTeardown, error) {
	return pendingTeardowns(newSnapshotReader(hubPath, nil), hubPath)
}

// pendingTeardowns lists the hub's remote teardowns that did not finish, as PendingTeardowns does.
// It reads every store a record names through reader.
func pendingTeardowns(reader *snapshotReader, hubPath string) ([]fabriclayout.PendingTeardown, error) {
	records, err := pendingTeardownRecords(reader, hubPath)
	if err != nil {
		return nil, err
	}
	pending := []fabriclayout.PendingTeardown{}
	for _, record := range records {
		held, acquired, err := lock.TryAcquireReadLock(fabriclayout.TeardownLockPath(hubPath, record.Slug))
		if err != nil {
			return nil, fmt.Errorf("probe the teardown lock of %q: %w", record.Slug, err)
		}
		if !acquired {
			continue
		}
		_ = held.Release()
		pending = append(pending, record)
	}
	return pending, nil
}

// pendingTeardownRecords reads every pending-teardown record of the hub at hubPath, in slug order.
// The record of a teardown still running is included.
// Each carries what finishes its teardown, read from the stores through reader.
func pendingTeardownRecords(reader *snapshotReader, hubPath string) ([]fabriclayout.PendingTeardown, error) {
	dir := filepath.Join(fabriclayout.HubScratchDir(hubPath), fabriclayout.TeardownLockDirName)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list the pending teardowns: %w", err)
	}
	var records []fabriclayout.PendingTeardown
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), pendingTeardownSuffix) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		record, found, err := state.ReadJSON[fabriclayout.PendingTeardown](path, path+".lock")
		if err != nil {
			return nil, fmt.Errorf("read the pending teardown %s: %w", entry.Name(), err)
		}
		if !found {
			continue
		}
		if record.WayForward == "" {
			// A records tip is the only case that needs the records repository found from the record's worktree.
			var push *fabriccore.ArchiveTagPush
			switch fabriccore.TeardownKind(record.Kind) {
			case fabriccore.TeardownKindRemove, fabriccore.TeardownKindCleanup:
				if record.WeftTip != "" {
					push = archiveTagPushOf(reader, recordsRootOf(record.Worktree), record.Slug, record.WeftTip)
				}
			case fabriccore.TeardownKindDiscard:
				push = archiveTagPushOf(reader, record.Worktree, record.Slug, record.TaskTip)
			}
			record.WayForward = fabriccore.PendingWayForward(record, push)
		}
		records = append(records, record)
	}
	return records, nil
}

// recordsRootOf returns the root of the records repository paired with the code worktree, empty when it cannot be found.
func recordsRootOf(worktree string) string {
	l, err := lymcwd.ResolveWorktree(worktree)
	if err != nil {
		return ""
	}
	root, err := RecordsRepoRoot(l)
	if err != nil {
		return ""
	}
	return root
}
