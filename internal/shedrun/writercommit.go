// writercommit.go declares the writer-commit file.
// It holds the task commit a run's change description was written over, as its writer first handed it over.

package shedrun

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// WriterCommitFile returns the path of the ephemeral file holding runID's writer commit, under runID's scratch directory.
func WriterCommitFile(l *lymcwd.Location, runID string) string {
	return filepath.Join(ScratchDir(l, runID), "writer-commit")
}

// WriteWriterCommit records commit as the writer commit of runID, replacing any recorded before.
func WriteWriterCommit(l *lymcwd.Location, runID, commit string) error {
	return fsx.AtomicWriteBytes(WriterCommitFile(l, runID), []byte(commit+"\n"))
}

// ReadWriterCommit returns the writer commit recorded for runID, empty when none is recorded.
func ReadWriterCommit(l *lymcwd.Location, runID string) (string, error) {
	data, err := os.ReadFile(WriterCommitFile(l, runID))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

// ForgetWriterCommit removes the writer commit recorded for runID; with none recorded it does nothing.
func ForgetWriterCommit(l *lymcwd.Location, runID string) error {
	if err := os.Remove(WriterCommitFile(l, runID)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
