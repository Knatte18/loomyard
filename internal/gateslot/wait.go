// wait.go — the per-worktree wait records of gate runs that have no other marker to show their wait.

package gateslot

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/proc"
)

const waitGlobPattern = "wait-*.yaml"

// Wait is one waiter's record of its wait for a slot.
type Wait struct {
	// Site is the `lym gate test` command or the Go-side site label.
	Site string `yaml:"site"`
	// PID is the waiting process.
	PID int `yaml:"pid"`
	// StartTime tells the waiting process from a later one under the same pid; empty where it could not be read.
	StartTime string `yaml:"start_time,omitempty"`
	// Started is when the wait began.
	Started time.Time `yaml:"started"`
	// Host is the farm machine a call queued on the farm waits for, empty for a wait on this machine's slots.
	Host string `yaml:"host,omitempty"`
}

// WaitDir returns the directory under anchorRoot that keeps a worktree's wait records.
func WaitDir(anchorRoot string) string {
	return filepath.Join(anchorRoot, lymdirs.DotLymDirName, gateDirName)
}

// WriteWait writes w as a uniquely named record in dir and returns its path.
// It records the start time of the process w.PID names.
// The writer removes the record once the wait ends.
func WriteWait(dir string, w Wait) (string, error) {
	w.StartTime, _ = proc.StartReading(w.PID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create gate wait directory: %w", err)
	}
	data, err := yaml.Marshal(w)
	if err != nil {
		return "", fmt.Errorf("encode gate wait record: %w", err)
	}
	reserved, err := os.CreateTemp(dir, "wait-*.yaml")
	if err != nil {
		return "", fmt.Errorf("create gate wait record: %w", err)
	}
	path := reserved.Name()
	if err := reserved.Close(); err != nil {
		return "", fmt.Errorf("create gate wait record: %w", err)
	}
	if err := fsx.AtomicWriteBytes(path, data); err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("write gate wait record: %w", err)
	}
	return path, nil
}

// ReadWaits returns the wait records in dir whose process still runs, so a crashed waiter never shows.
// A record with no start time is judged by its pid alone.
// A missing dir holds none.
func ReadWaits(dir string) ([]Wait, error) {
	records, err := filepath.Glob(filepath.Join(dir, waitGlobPattern))
	if err != nil {
		return nil, fmt.Errorf("list gate wait records: %w", err)
	}
	var waits []Wait
	for _, path := range records {
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read gate wait record: %w", err)
		}
		var w Wait
		if err := yaml.Unmarshal(data, &w); err != nil {
			return nil, fmt.Errorf("parse gate wait record %s: %w", path, err)
		}
		// A record still empty from WriteWait's reservation has no process yet.
		if !proc.RecordedProcessRuns(w.PID, w.StartTime) {
			continue
		}
		waits = append(waits, w)
	}
	return waits, nil
}
