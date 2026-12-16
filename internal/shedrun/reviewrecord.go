// reviewrecord.go declares the review record: the branch a batten run's pair was made to review.
// The record sits in the run's durable directory, so it outlives both the pair and the board entry.

package shedrun

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// reviewRecordFileName is the filename of the review record, whose path ReviewRecordFile returns.
const reviewRecordFileName = "review-branch"

// ReviewRecordFile returns the path of the durable review record of runID, under RunDir(l, runID).
func ReviewRecordFile(l *lymcwd.Location, runID string) string {
	return filepath.Join(RunDir(l, runID), reviewRecordFileName)
}

// ReviewRecordRel returns the worktree-anchor-relative form of ReviewRecordFile's path, for a records commit's pathspec.
func ReviewRecordRel(l *lymcwd.Location, runID string) string {
	return filepath.Join(lymdirs.LymDirName, shedDirName, runSegment(l, runID), reviewRecordFileName)
}

// WriteReviewRecord records branch as the branch runID's pair reviews, replacing any recorded before.
func WriteReviewRecord(l *lymcwd.Location, runID, branch string) error {
	path := ReviewRecordFile(l, runID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(branch+"\n"), 0o644)
}

// ReadReviewRecord returns the branch recorded as the one runID's pair reviews, empty when none is recorded.
func ReadReviewRecord(l *lymcwd.Location, runID string) (string, error) {
	data, err := os.ReadFile(ReviewRecordFile(l, runID))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}
