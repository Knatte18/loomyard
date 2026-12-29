// kept.go declares the paths of a run's kept directory, under its worktree's _lym/kept, and keeps landing reports there.
// The directory holds the run's kept records:
// the asks copies, the landing fixer reports, the row gate fixer records, the landing record and the index row.

package shedrun

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
)

// The kinds of landing report.
const (
	// LandingReportFixer is the kind of a landing fixer turn's report.
	LandingReportFixer = "fixer"
	// LandingReportFixReview is the kind of a fix review session's report.
	LandingReportFixReview = "fix-review"
)

// KeptDirRel returns the worktree-anchor-relative path of the kept directory.
func KeptDirRel() string {
	return filepath.Join(lymdirs.LymDirName, lymdirs.KeptDirName)
}

// KeptGateFixerDirRel returns the worktree-anchor-relative path of the kept directory's row gate fixer subdirectory.
func KeptGateFixerDirRel() string {
	return filepath.Join(KeptDirRel(), lymdirs.KeptGateFixerDirName)
}

// KeptDir returns the absolute path of the kept directory under the anchor path of l.
func KeptDir(l *lymcwd.Location) string {
	return filepath.Join(l.AnchorPath(), KeptDirRel())
}

// landingReportNameFormat is the file name of a kept landing report: its row, entry, kind and sequence number.
const landingReportNameFormat = "%s-e%d-%s-%d.md"

// LandingReportPaths returns the paths of the landing reports of row and kind kept in keptDir, oldest first.
// It returns none when keptDir holds no landing report.
func LandingReportPaths(keptDir, row, kind string) ([]string, error) {
	dir := filepath.Join(keptDir, lymdirs.KeptLandingFixerDirName)
	files, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("shedrun: list the kept landing reports: %w", err)
	}
	type report struct {
		entry, seq int
		path       string
	}
	var reports []report
	for _, file := range files {
		r := report{path: filepath.Join(dir, file.Name())}
		if _, err := fmt.Sscanf(file.Name(), row+"-e%d-"+kind+"-%d.md", &r.entry, &r.seq); err != nil {
			continue
		}
		// Sscanf accepts a name with more after the pattern, such as a lock file's.
		if file.Name() == fmt.Sprintf(landingReportNameFormat, row, r.entry, kind, r.seq) {
			reports = append(reports, r)
		}
	}
	slices.SortFunc(reports, func(a, b report) int {
		return cmp.Or(cmp.Compare(a.entry, b.entry), cmp.Compare(a.seq, b.seq))
	})
	paths := make([]string, len(reports))
	for i, r := range reports {
		paths[i] = r.path
	}
	return paths, nil
}

// KeepLandingReport writes content as <row>-e<entry>-<kind>-<seq>.md in the landing fixer subdirectory of keptDir.
// It returns the written path.
// seq is the lowest number from 1 whose name the subdirectory does not hold for that row, entry and kind,
// so a copy never replaces an earlier one.
func KeepLandingReport(keptDir, row string, entry int, kind string, content []byte) (string, error) {
	dir := filepath.Join(keptDir, lymdirs.KeptLandingFixerDirName)
	for seq := 1; ; seq++ {
		path := filepath.Join(dir, fmt.Sprintf(landingReportNameFormat, row, entry, kind, seq))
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
