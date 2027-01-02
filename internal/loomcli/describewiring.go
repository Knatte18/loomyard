// describewiring.go builds the Describe row's session table from the run's records and branches.

package loomcli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/driftcli"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// writerStart returns the description the darn writer of the run runID left at location, as Describe starts from it.
// mergeBase is the commit the task's diff is taken from.
// It returns the zero value when the run's latest writer did not finish.
// It does so too when no writer commit is recorded, or the task branch no longer holds it.
// So it does when the change description or an archived copy of it may be the text of a Describe session.
func writerStart(location *lymcwd.Location, runID string, handle *fabricengine.Fabric, mergeBase string) (landingshed.WriterStart, error) {
	latest, found, err := latestDarnOutcome(shedrun.StatusFile(location, runID), shedrun.StatusLock(location, runID), "")
	if err != nil || !found || latest.Outcome != shedengine.Done {
		return landingshed.WriterStart{}, err
	}
	if rewritten, err := describeMayHaveRewritten(location, runID); err != nil || rewritten {
		return landingshed.WriterStart{}, err
	}
	commit, err := shedrun.ReadWriterCommit(location, runID)
	if err != nil || commit == "" || !handle.CommitExists(commit) {
		return landingshed.WriterStart{}, err
	}
	if base, err := handle.MergeBase(commit); err != nil || base != commit {
		return landingshed.WriterStart{}, err
	}
	later, err := handle.CommitLog(commit, "HEAD")
	if err != nil {
		return landingshed.WriterStart{}, err
	}
	own, err := handle.CommitLog(mergeBase, "HEAD")
	if err != nil {
		return landingshed.WriterStart{}, err
	}
	files, err := handle.FileLines(mergeBase, "HEAD")
	if err != nil {
		return landingshed.WriterStart{}, err
	}
	// A parent tip merged after the writer brings commits that are not the task's.
	later = slices.DeleteFunc(later, func(line string) bool { return !slices.Contains(own, line) })
	return landingshed.WriterStart{Commit: commit, LaterCommits: later, Files: files}, nil
}

// describeMayHaveRewritten reports whether a Describe session of the run runID may have written the change description.
// An archived copy of the description at location counts as the description does.
func describeMayHaveRewritten(location *lymcwd.Location, runID string) (bool, error) {
	st, _, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(location, runID), shedrun.StatusLock(location, runID))
	if err != nil {
		return false, err
	}
	history := make([]loomcore.DescribeStartEntry, len(st.History))
	for i, entry := range st.History {
		history[i] = loomcore.DescribeStartEntry{
			At:          entry.At,
			WriterSpawn: recordsDarnSpawn(entry),
			Describe:    entry.Producer == loomshed.NameDescribe,
			Goto:        entry.Outcome == shedengine.OutcomeGoto,
		}
	}
	current := summaryparser.Path(loomengine.LandingDir(location))
	entries, err := os.ReadDir(filepath.Dir(current))
	// An absent directory lists no entry.
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	extension := filepath.Ext(current)
	archivePrefix := strings.TrimSuffix(filepath.Base(current), extension) + "-"
	var written []time.Time
	for _, entry := range entries {
		name := entry.Name()
		archived := strings.HasPrefix(name, archivePrefix) && strings.HasSuffix(name, extension)
		if name != filepath.Base(current) && !archived {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return false, err
		}
		written = append(written, info.ModTime())
	}
	return loomcore.DescribeMayHaveRewritten(history, written), nil
}

// describeTable returns the Describe session's table for the run runID at location, from the records as they stand now.
// It opens the fabric, so it is never for a verb that only reads or pauses a run.
func describeTable(location *lymcwd.Location, runID string, geom weaverengine.Geometry, runState weaverengine.StateDeps, cfg landingshed.Config, registry modelspec.Registry) (seatengine.Table, error) {
	handle, err := fabricengine.Open(location)
	if err != nil {
		return seatengine.Table{}, err
	}
	taskBranch, parentBranch, err := landingBranches(handle, location)
	if err != nil {
		return seatengine.Table{}, err
	}
	mergeBase, err := taskMergeBase(location)()
	if err != nil {
		return seatengine.Table{}, err
	}
	verdict, err := driftengine.Verdict(driftcli.RecordsDeps(location))
	if err != nil {
		return seatengine.Table{}, err
	}
	unrunTests, err := verifytree.ReadUnrunTests(verifytree.Dir(location.AnchorPath()))
	if err != nil {
		return seatengine.Table{}, err
	}
	// A state file that cannot be read refuses the row, so its description never reads a record of unknown standing.
	if _, err := weaverengine.RunState(runState); err != nil {
		return seatengine.Table{}, err
	}
	writer, err := writerStart(location, runID, handle, mergeBase)
	if err != nil {
		return seatengine.Table{}, err
	}
	return landingshed.DescribeTable(landingshed.DescribeInputs{
		Writer:             writer,
		DriftVerdict:       verdict,
		UnrunTests:         unrunTests,
		StencilsDir:        geom.StencilsDir,
		DecisionRecordPath: loomengine.DiscussionDecisionRecord(location),
		RunRecordPath:      summaryparser.Path(geom.RunDir),
		DescriptionPath:    summaryparser.Path(loomengine.LandingDir(location)),
		ReviewDir:          loomengine.DescribeReviewDir(location),
		TaskBranch:         taskBranch,
		ParentBranch:       parentBranch,
		MergeBase:          mergeBase,
		Slug:               seedSlug(location.WorktreeName),
	}, cfg, registry)
}
