// linerecords.go declares the records of a batten run that hold one line of text:
// the recipe the run seeded its task worktree's run with, and the branch the run's pair was made to review.
// They sit in the run's durable directory, so they outlive the task worktree and the board entry.

package shedrun

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// The filenames of the one-line records.
const (
	childRecipeFileName  = "child-recipe"
	reviewRecordFileName = "review-branch"
)

// ChildRecipeFile returns the path of the child-recipe record of runID, in the run's durable directory.
func ChildRecipeFile(l *lymcwd.Location, runID string) string {
	return filepath.Join(RunDir(l, runID), childRecipeFileName)
}

// ChildRecipeRel returns the path of the child-recipe record of runID, relative to the worktree anchor.
func ChildRecipeRel(l *lymcwd.Location, runID string) string {
	return filepath.Join(lymdirs.LymDirName, shedDirName, runSegment(l, runID), childRecipeFileName)
}

// WriteChildRecipe records recipe as the recipe runID seeded its task worktree's run with, replacing any recorded before.
func WriteChildRecipe(l *lymcwd.Location, runID, recipe string) error {
	return writeLineRecord(ChildRecipeFile(l, runID), recipe)
}

// ReadChildRecipe returns the recipe recorded for runID's task worktree run, empty when none is recorded.
func ReadChildRecipe(l *lymcwd.Location, runID string) (string, error) {
	return readLineRecord(ChildRecipeFile(l, runID))
}

// ReviewRecordFile returns the path of the durable review record of runID, in the run's directory.
func ReviewRecordFile(l *lymcwd.Location, runID string) string {
	return filepath.Join(RunDir(l, runID), reviewRecordFileName)
}

// ReviewRecordRel returns the path of the durable review record of runID, relative to the worktree anchor.
func ReviewRecordRel(l *lymcwd.Location, runID string) string {
	return filepath.Join(lymdirs.LymDirName, shedDirName, runSegment(l, runID), reviewRecordFileName)
}

// WriteReviewRecord records branch as the branch runID's pair reviews, replacing any recorded before.
func WriteReviewRecord(l *lymcwd.Location, runID, branch string) error {
	return writeLineRecord(ReviewRecordFile(l, runID), branch)
}

// ReadReviewRecord returns the branch recorded as the one runID's pair reviews, empty when none is recorded.
func ReadReviewRecord(l *lymcwd.Location, runID string) (string, error) {
	return readLineRecord(ReviewRecordFile(l, runID))
}

// writeLineRecord writes line as the whole record at path, creating its directory when absent.
func writeLineRecord(path, line string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return fsx.AtomicWriteInExistingDir(path, []byte(line+"\n"), 0o644)
}

// readLineRecord returns the line of the record at path, empty when there is no record.
func readLineRecord(path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}
