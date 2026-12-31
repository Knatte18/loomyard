// oldreports.go implements the dobby's daily removal of the old reports its helper agents left.
// The agents are the triage agent, the board tidy, the intake agent and the piecers.

package dobbyengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/intakeagent"
	"github.com/Knatte18/loomyard/internal/triageagent"
)

const (
	// reportRetention is how long a helper agent's report stays after its last write.
	reportRetention = 7 * 24 * time.Hour
	// reportRemovalInterval is the time between two removals of old reports.
	reportRemovalInterval = 24 * time.Hour
)

// reportFolder is one directory of helper agent reports, each entry one agent's file or directory.
type reportFolder struct {
	dir string
	// recorded returns the paths of the entries a standing record names.
	recorded func() ([]string, error)
}

// reportFolders returns the report directories of the dobby's helper agents.
func (d *daemon) reportFolders() []reportFolder {
	return []reportFolder{
		{dir: d.geom.TidyDir, recorded: func() ([]string, error) {
			current, _, err := ReadState(d.geom.StatePath)
			if err != nil || current.Tidy == nil {
				return nil, err
			}
			return []string{current.Tidy.ReportPath}, nil
		}},
		{dir: d.geom.PiecerDir, recorded: func() ([]string, error) {
			current, _, err := ReadState(d.geom.StatePath)
			var dirs []string
			for _, piecer := range current.Piecers {
				dirs = append(dirs, piecer.Dir)
			}
			return dirs, err
		}},
		{dir: d.geom.TriageAgentDir, recorded: func() ([]string, error) {
			record, _, err := triageagent.ReadRecord(d.geom.TriageRecord)
			return []string{record.Dir}, err
		}},
		{dir: d.geom.IntakeDir, recorded: func() ([]string, error) {
			record, _, err := intakeagent.ReadRecord(d.geom.IntakeRecord)
			return []string{record.ReportPath}, err
		}},
	}
}

// removeOldReports removes the helper agents' reports past reportRetention, at most once per reportRemovalInterval.
// A report a standing record names stays, whatever its age.
// A folder that fails keeps no other from its removal, and the next call tries again.
func (d *daemon) removeOldReports(now time.Time) error {
	if !d.lastReportRemoval.IsZero() && now.Sub(d.lastReportRemoval) < reportRemovalInterval {
		return nil
	}
	removed := 0
	var failures []error
	for _, folder := range d.reportFolders() {
		count, err := folder.removeBefore(now.Add(-reportRetention))
		removed += count
		if err != nil {
			failures = append(failures, fmt.Errorf("remove the old reports in %s: %w", folder.dir, err))
		}
	}
	if removed > 0 {
		d.logLine(now, fmt.Sprintf("old agent reports removed: %d", removed))
	}
	if err := errors.Join(failures...); err != nil {
		return err
	}
	d.lastReportRemoval = now
	return nil
}

// removeBefore removes the entries of the folder last written at cutoff or earlier that no standing record names.
// It returns how many it removed; a folder that is absent or has no path holds none.
func (f reportFolder) removeBefore(cutoff time.Time) (int, error) {
	if f.dir == "" {
		return 0, nil
	}
	old, err := entriesBefore(f.dir, cutoff)
	if err != nil || len(old) == 0 {
		return 0, err
	}
	// Read after the listing, so an agent started in between is either too new to be listed or named here.
	recorded, err := f.recorded()
	if err != nil {
		return 0, err
	}
	keep := map[string]bool{}
	for _, path := range recorded {
		keep[filepath.Base(path)] = true
	}
	removed := 0
	var failures []error
	for _, name := range old {
		if keep[name] {
			continue
		}
		if err := os.RemoveAll(filepath.Join(f.dir, name)); err != nil {
			failures = append(failures, err)
			continue
		}
		removed++
	}
	return removed, errors.Join(failures...)
}

// entriesBefore returns the names of the entries of dir last written at cutoff or earlier, none when dir is absent.
func entriesBefore(dir string, cutoff time.Time) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.ModTime().After(cutoff) {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}
