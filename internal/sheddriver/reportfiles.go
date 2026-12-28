// reportfiles.go names the files a driver leaves in a run's drive-reports directory, and saves the stop envelopes.
// They are the stop reports and the stop envelopes.
// It also appends a line to a stop report already written.

package sheddriver

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// reportTimestampLayout is the compact timestamp layout in a drive-reports file name.
// It carries no separators, so a directory listing of past files sorts chronologically by name.
const reportTimestampLayout = "20060102-150405"

// NewReportPath returns a fresh path in dir for a stop report written at now:
// drive-report-<compact timestamp>-<4 hex characters>.md.
// Two reports of the same second get different paths.
func NewReportPath(dir string, now time.Time) string {
	return filepath.Join(dir, fmt.Sprintf("drive-report-%s-%s.md", now.Format(reportTimestampLayout), reportSuffix()))
}

// SaveEnvelope writes raw, the stop envelope of a step that ended at now, to a fresh file in dir and returns its path:
// drive-envelope-<compact timestamp>-<4 hex characters>.json.
// It creates dir when it is absent.
func SaveEnvelope(dir string, now time.Time, raw []byte) (string, error) {
	path := filepath.Join(dir, fmt.Sprintf("drive-envelope-%s-%s.json", now.Format(reportTimestampLayout), reportSuffix()))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return path, os.WriteFile(path, raw, 0o644)
}

// reportSuffix returns four random lowercase hex characters, which keep two files named in the same second apart.
func reportSuffix() string {
	var b [2]byte
	// crypto/rand's Read never returns an error.
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%04x", b)
}

// appendToFile appends text to the existing file at path.
func appendToFile(path, text string) error {
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := file.WriteString(text); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}
