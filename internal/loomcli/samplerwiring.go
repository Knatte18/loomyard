// samplerwiring.go wires the Sampler-Session row's seams, entry stamp and record watch, which only a sampler run needs.

package loomcli

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pacedwait"
	"github.com/Knatte18/loomyard/internal/reviewtask"
	"github.com/Knatte18/loomyard/internal/samplerengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// samplerConfigWayForward is the trailing clause for a failed load of the hub-wide sampler config.
// A value the hub tuned survives `lym config reconcile`, so the fix is an edit of the key rather than a reconcile.
const samplerConfigWayForward = "way forward: fix the key with lym config sampler (the editor) or lym config sampler --set <key>=<value> from the prime, then run lym loom resume"

// samplerStamp returns a reader of the entry stamp of row in the run runID, whose recipe is recipe.
// Each call of the reader gives the stamp as the status file then stands, and 0 when the file is absent.
func samplerStamp(l *lymcwd.Location, runID, recipe, row string) func() (int, error) {
	return func() (int, error) {
		rows, err := loomrecipe.Rows(recipe)
		if err != nil {
			return 0, err
		}
		var predecessors []string
		for _, candidate := range rows {
			if candidate.OnDone == row {
				predecessors = append(predecessors, candidate.Name)
			}
		}

		status, found, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(l, runID), shedrun.StatusLock(l, runID))
		// A run directory that does not exist yet fails the lock open with not-exist; that counts as an absent status file too.
		if errors.Is(err, fs.ErrNotExist) || (err == nil && !found) {
			return 0, nil
		}
		if err != nil {
			return 0, err
		}
		return samplerengine.EntryStamp(status.History, row, predecessors), nil
	}
}

// samplerSettingLookup returns lookup with sampler.land answered by lym alone, whatever any layer writes:
// off in a review pair, whose branch is another author's and not the run's to land, and on anywhere else.
func samplerSettingLookup(lookup func(module, key string) (any, error), l *lymcwd.Location) func(module, key string) (any, error) {
	return func(module, key string) (any, error) {
		if module == samplerengine.ConfigSpec().Name && key == samplerengine.LandKey {
			review, err := fabricengine.IsReviewPair(l.HubPath, l.WorktreeName)
			if err != nil {
				return nil, err
			}
			return !review, nil
		}
		return lookup(module, key)
	}
}

// samplerDeps assembles the Sampler-Session row's seams for location l and the run addressed by runID.
// recipe is the run's recipe, row is the session row, and spec builds the session's spec at each start.
// Every seam reads or writes on demand, and assembling them opens nothing.
// The seams that need the strand table are left unset.
func samplerDeps(l *lymcwd.Location, runID, recipe, row string, spec func() (shuttleengine.Spec, error)) loomshed.SamplerDeps {
	slug := seedSlug(l.WorktreeName)
	return loomshed.SamplerDeps{
		RecordPath:     shedrun.SamplerRecord(l, runID),
		RecordLockPath: shedrun.SamplerRecordLock(l, runID),
		Spec:           spec,
		Stamp:          samplerStamp(l, runID, recipe, row),
		DirtyPaths:     func() ([]string, error) { return verifytree.DirtyPaths(l.WorktreePath()) },
		CheckRecord:    discussionRecordCheck(l, recipe),
		MailAgent: func(strandName, line string) error {
			client, err := creelcli.NewProgramClient(l, loomProgram)
			if err != nil {
				return err
			}
			_, err = client.Post(strandName, line)
			return err
		},
		// An unreadable pause record covers nothing.
		PauseCovered: func() (bool, error) { return pauseCovered(l)(slug), nil },
		SubjectGone: func(ctx context.Context) (bool, error) {
			review, err := fabricengine.IsReviewPair(l.HubPath, l.WorktreeName)
			if err != nil || !review {
				return false, err
			}
			stands, err := reviewtask.TaskStands(ctx, l, slug)
			return err == nil && !stands, err
		},
		Now:   time.Now,
		Sleep: pacedwait.Sleep,
	}
}

// openRecordWatch returns a channel that delivers a value whenever the file at path may have changed.
// It returns nil, a channel that never delivers, when no watch can be opened.
// The record's directory is created when absent, so the watch can open before anything has written there.
// The watch lives until the process ends.
func openRecordWatch(path string) <-chan struct{} {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		logger.Warn("loom: the sampler record directory could not be created, so Sampler-Session polls", "dir", dir, "error", err)
		return nil
	}
	changed, _ := watchFileChanges(path, "Sampler-Session")
	return changed
}
