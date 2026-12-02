// kept.go declares the path of the kept directory a run keeps under its worktree's _lym/kept.
// It holds the run's kept records.
// They are the asks copies, the landing fixer reports, the row gate fixer records, the landing record and the index row.

package shedrun

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
)

// The kinds of landing report KeepLandingReport keeps.
const (
	// LandingReportFixer is the kind of a landing fixer turn's report.
	LandingReportFixer = "fixer"
	// LandingReportFixReview is the kind of a fix review session's report.
	LandingReportFixReview = "fix-review"
)

// KeptDirRel returns the worktree-anchor-relative path of the kept directory.
// It is the join of lymdirs.LymDirName and lymdirs.KeptDirName.
func KeptDirRel() string {
	return filepath.Join(lymdirs.LymDirName, lymdirs.KeptDirName)
}

// KeptGateFixerDirRel returns the worktree-anchor-relative path of the kept directory's row gate fixer subdirectory.
func KeptGateFixerDirRel() string {
	return filepath.Join(KeptDirRel(), lymdirs.KeptGateFixerDirName)
}

// KeptDir returns the absolute path of the kept directory.
// It is the anchor path of l joined with the kept directory's anchor-relative path.
func KeptDir(l *lymcwd.Location) string {
	return filepath.Join(l.AnchorPath(), KeptDirRel())
}

// KeepLandingReport writes content as <row>-e<entry>-<kind>-<seq>.md in the landing fixer subdirectory of keptDir.
// It returns the written path.
// seq is the lowest number from 1 whose name the subdirectory does not hold for that row, entry and kind,
// so a copy never replaces an earlier one.
func KeepLandingReport(keptDir, row string, entry int, kind string, content []byte) (string, error) {
	dir := filepath.Join(keptDir, lymdirs.KeptLandingFixerDirName)
	for seq := 1; ; seq++ {
		path := filepath.Join(dir, fmt.Sprintf("%s-e%d-%s-%d.md", row, entry, kind, seq))
		if _, err := os.Stat(path); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("shedrun: keep landing report %s: %w", path, err)
		}
		if err := state.WriteFile(path, lock.TrackedFileLockPath(path, usageLockSuffix), content); err != nil {
			return "", fmt.Errorf("shedrun: keep landing report %s: %w", path, err)
		}
		return path, nil
	}
}
