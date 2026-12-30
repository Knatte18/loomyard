// landingindexrow.go builds part of a landed run's index row:
// the board entry's handle and title, the recipe, the drift verdict and the kept records.

package loomcli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/driftcli"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// The words an index row's drift verdict takes;
// no word is kept for a run no Drift row ran for.
const (
	driftVerdictOff      = "off"
	driftVerdictDeferred = "deferred"
	driftVerdictNotRun   = "not run"
	driftVerdictPassed   = "passed"
	driftVerdictFailed   = "failed"
)

// indexRowBase returns the reader of the index row's base for the run of the worktree l whose recipe is recipe.
// The board's handle and title are empty when the board holds no entry of the run.
// A failed board or drift read is only logged and leaves its fields empty.
// Every source is durable, so a resumed landing reads the same.
func indexRowBase(l *lymcwd.Location, recipe string) func() (shedrun.IndexRow, error) {
	return func() (shedrun.IndexRow, error) {
		row := shedrun.IndexRow{Recipe: recipe}
		if board, err := boardengine.OpenHub(l.HubPath); err != nil {
			logger.Warn("loomcli: open the board for the index row failed, so its handle and title stay empty", "cause", err)
		} else if task, found, err := board.GetTask(seedSlug(l.WorktreeName)); err != nil {
			logger.Warn("loomcli: read the board entry for the index row failed, so its handle and title stay empty", "cause", err)
		} else if found {
			row.Handle, row.Title = task.Handle, task.Title
		}
		if records, err := driftengine.ReadRecords(driftcli.RecordsDeps(l)); err != nil {
			logger.Warn("loomcli: read the drift records for the index row failed, so its drift verdict stays empty", "cause", err)
		} else {
			row.DriftVerdict = driftVerdictWord(records)
		}
		kept, err := keptRecordPaths(l)
		if err != nil {
			return shedrun.IndexRow{}, err
		}
		row.KeptRecords = kept
		return row, nil
	}
}

// driftVerdictWord returns the word the index row holds for a run's drift records.
// It is empty when no scope was recorded, since no Drift row ran.
// Otherwise it is off, deferred, not run, passed or failed, from the scope record and its last check.
func driftVerdictWord(records driftengine.Records) string {
	scope := records.Scope
	switch {
	case !records.ScopeFound:
		return ""
	case scope.Scope == driftengine.ScopeOff:
		return driftVerdictOff
	case scope.Deferred:
		return driftVerdictDeferred
	case scope.LastCheck.At == "" && scope.LastCheck.Head == "":
		return driftVerdictNotRun
	case scope.LastCheck.Passed:
		return driftVerdictPassed
	}
	return driftVerdictFailed
}

// keptRecordPaths returns the slash-separated, worktree-anchor-relative path of each kept record the run holds.
// The decision record, the reviews, landing, beam and drift directories count when they exist.
// So do the kept asks, landing fixer and row gate fixer subdirectories and the landing record.
// The index row always counts, also before it is written.
func keptRecordPaths(l *lymcwd.Location) ([]string, error) {
	candidates := []string{
		loomengine.DiscussionDecisionRecordRel(),
		loomengine.LoomReviewsDirRel(),
		loomengine.LandingDirRel(),
		loomengine.BeamRecordsDirRel(),
		driftengine.DirRel(),
		filepath.Join(shedrun.KeptDirRel(), lymdirs.KeptAsksDirName),
		filepath.Join(shedrun.KeptDirRel(), lymdirs.KeptLandingFixerDirName),
		shedrun.KeptGateFixerDirRel(),
		shedrun.LandingRecordRel(),
	}
	var held []string
	for _, rel := range candidates {
		if _, err := os.Stat(filepath.Join(l.AnchorPath(), rel)); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("loomcli: look for the kept record %s: %w", rel, err)
		}
		held = append(held, filepath.ToSlash(rel))
	}
	return append(held, shedrun.IndexRowRel()), nil
}
