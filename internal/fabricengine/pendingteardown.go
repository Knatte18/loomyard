// pendingteardown.go holds the pending-teardown record, which names a remote teardown that did not finish.
// The record is written before the teardown is handed to a detached process,
// removed once no step failed, and kept with the way forward otherwise.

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
	"github.com/Knatte18/loomyard/internal/movedpath"
	"github.com/Knatte18/loomyard/internal/state"
)

// pendingTeardownSuffix ends the file name of a pending-teardown record, which sits beside the slug's teardown lock.
const pendingTeardownSuffix = ".pending.json"

// pendingTeardownPath returns the path of the pending-teardown record of slug in the hub at hubPath.
func pendingTeardownPath(hubPath, slug string) string {
	return filepath.Join(filepath.Dir(fabriclayout.TeardownLockPath(hubPath, slug)), slug+pendingTeardownSuffix)
}

// MendMovedPendingTeardowns makes every pending-teardown record of a moved hub name its present place.
// hubPath is that place.
// It returns how many records changed, and names in the error each one that could not be mended.
func MendMovedPendingTeardowns(hubPath string, move movedpath.Move) (int, error) {
	dir := filepath.Dir(pendingTeardownPath(hubPath, ""))
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("list the pending teardowns: %w", err)
	}
	mended := 0
	var failures []error
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), pendingTeardownSuffix) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		changed, err := state.RewriteFile(path, path+".lock", move.InJSON)
		failures = append(failures, err)
		if changed {
			mended++
		}
	}
	return mended, errors.Join(failures...)
}

// writePendingTeardown writes the pending-teardown record of job, with handedAt as the time the teardown is handed off.
func writePendingTeardown(hubPath string, job fabriccore.TeardownJob, handedAt time.Time) error {
	path := pendingTeardownPath(hubPath, job.Slug)
	return state.WriteJSON(path, path+".lock", fabriccore.PendingTeardownOf(job, handedAt))
}

// keepFailedTeardown keeps the pending-teardown record of job and writes the ways forward of its failed steps into it.
// A job with no record gets one, and a failed write is logged.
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
func clearPendingTeardown(hubPath, slug string) {
	removePendingRecord(pendingTeardownPath(hubPath, slug))
}

// runPendingClear removes the pending-teardown record at the action's path, and does nothing when none exists.
// A failed removal is only logged.
func runPendingClear(_ *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	removePendingRecord(action.Path)
	return fabriccore.Produced{}, nil
}

// removePendingRecord removes the record at path and never fails: a failed removal is logged.
func removePendingRecord(path string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		logger.Warn("fabricengine: pending teardown record not removed", "path", path, "error", err)
	}
}

// SettleGonePairTeardown drops the pending-teardown record of slug once its pair is gone, locally and on origin.
// It reports whether it dropped one; a slug with no record, or with any part of its pair left, is left as it is.
// It first pushes the slug's archive tags that origin lacks, since the unfinished teardown may hold one here alone.
// A failed push returns an error wrapping ErrArchiveFailed and keeps the record.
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
	reader := newSnapshotReader()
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

// PendingTeardowns lists the hub's remote teardowns that did not finish, in slug order, as an empty slice when none.
// A record whose slug's teardown lock a process holds exclusive is a teardown still running and is not listed.
// The lock is probed shared, so the probe holds back no push of the pair.
// Each listed record carries what finishes its teardown.
func PendingTeardowns(hubPath string) ([]fabriclayout.PendingTeardown, error) {
	return pendingTeardowns(newSnapshotReader(), hubPath)
}

// pendingTeardowns returns the hub's remote teardowns that did not finish, in slug order, as an empty slice when none.
// A teardown still running is not listed.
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

// pendingTeardownSlugs returns the slugs with a pending-teardown record in the hub, a running teardown's included.
// A record counts whatever it holds.
func pendingTeardownSlugs(hubPath string) (map[string]bool, error) {
	slugs := map[string]bool{}
	entries, err := os.ReadDir(filepath.Join(fabriclayout.HubScratchDir(hubPath), fabriclayout.TeardownLockDirName))
	if errors.Is(err, os.ErrNotExist) {
		return slugs, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list the pending teardowns: %w", err)
	}
	for _, entry := range entries {
		if slug, isRecord := strings.CutSuffix(entry.Name(), pendingTeardownSuffix); isRecord && !entry.IsDir() {
			slugs[slug] = true
		}
	}
	return slugs, nil
}

// pendingTeardownRecords reads every pending-teardown record of the hub in slug order, a running teardown's included.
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
			var pushes []*fabriccore.ArchiveTagPush
			switch fabriccore.TeardownKind(record.Kind) {
			case fabriccore.TeardownKindRemove, fabriccore.TeardownKindCleanup:
				for _, tip := range []string{record.WeftTip, record.ThenWeftTip} {
					if tip != "" {
						pushes = append(pushes, archiveTagPushOf(reader, recordsRootOf(record.Worktree), record.Slug, tip))
					}
				}
			case fabriccore.TeardownKindDiscard:
				pushes = append(pushes, archiveTagPushOf(reader, record.Worktree, record.Slug, record.TaskTip))
			}
			record.WayForward = fabriccore.PendingWayForward(record, pushes...)
		}
		records = append(records, record)
	}
	return records, nil
}

// recordsRootOf returns the root of the records repository found from worktree, or "" when none is found.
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
