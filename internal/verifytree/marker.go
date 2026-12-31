// marker.go declares the running marker of a verify, with the functions that read and write it.

package verifytree

import (
	"errors"
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/proc"
)

// The states of a Marker.
const (
	// MarkerStateWaiting means the run waits for a gate slot and has not started its command.
	MarkerStateWaiting = "waiting"
	// MarkerStateRunning means the run holds its slot, or runs unslotted, and its command runs.
	MarkerStateRunning = "running"
	// MarkerStatePaused means a pause holds the run: its command is not running and starts again after the resume.
	MarkerStatePaused = "paused"
	// MarkerStateFarm means the farm gave the command no verdict: it is not running and starts again after a pause.
	MarkerStateFarm = "farm"
)

// Marker is the running marker: which site is verifying which command, since when, and the pid that holds it.
// State says whether the run waits for a gate slot, runs its command, is held by a pause or waits for the farm.
// WaitStarted is when a wait or hold began; it is zero for an unslotted run that never waited.
type Marker struct {
	Site    string    `yaml:"site"`
	Attempt int       `yaml:"attempt"`
	Command string    `yaml:"command"`
	Started time.Time `yaml:"started"`
	PID     int       `yaml:"pid"`
	// StartTime tells the process from a later one under the same pid; empty where it could not be read.
	StartTime   string    `yaml:"start_time,omitempty"`
	State       string    `yaml:"state,omitempty"`
	WaitStarted time.Time `yaml:"wait_started,omitempty"`
}

// ReadMarker reads the marker at path.
// It reports false for an absent marker and for one whose process no longer runs, which a crashed run leaves behind.
// A marker with no state reads as running, and one with no start time is judged by its pid alone.
func ReadMarker(path string) (Marker, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Marker{}, false, nil
	}
	if err != nil {
		return Marker{}, false, fmt.Errorf("verifytree: read marker %s: %w", path, err)
	}
	var m Marker
	if err := yaml.Unmarshal(data, &m); err != nil {
		return Marker{}, false, fmt.Errorf("verifytree: decode marker %s: %w", path, err)
	}
	if !proc.RecordedProcessRuns(m.PID, m.StartTime) {
		return Marker{}, false, nil
	}
	if m.State == "" {
		m.State = MarkerStateRunning
	}
	return m, true, nil
}

// writeMarker replaces the marker at path with m, with the start time of the process m.PID names.
// A concurrent reader sees the old marker or the new one, each whole.
func writeMarker(path string, m Marker) error {
	m.StartTime, _ = proc.StartReading(m.PID)
	data, err := yaml.Marshal(m)
	if err != nil {
		return fmt.Errorf("verifytree: encode marker: %w", err)
	}
	if err := fsx.AtomicWriteInExistingDir(path, data, 0o644); err != nil {
		return fmt.Errorf("verifytree: write marker %s: %w", path, err)
	}
	return nil
}
