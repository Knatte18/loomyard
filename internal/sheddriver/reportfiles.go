// reportfiles.go names the files a driver leaves in a run's drive-reports directory.
// They are the stop reports and the stop envelopes it saves.
// It also appends a line to a stop report already written.

package sheddriver

import (
	"fmt"
	"os"
	"time"
)

// reportTimestampLayout is the compact timestamp layout in a drive-reports file name.
// It carries no separators, so a directory listing of past files sorts chronologically by name.
const reportTimestampLayout = "20060102-150405"

// ReportFileName names the stop report written at now: drive-report-<compact timestamp>-<suffix>.md.
// The caller supplies the suffix, which keeps two reports written in the same second apart.
func ReportFileName(now time.Time, suffix string) string {
	return fmt.Sprintf("drive-report-%s-%s.md", now.Format(reportTimestampLayout), suffix)
}

// EnvelopeFileName names the stop envelope saved at now: drive-envelope-<compact timestamp>-<suffix>.json.
func EnvelopeFileName(now time.Time, suffix string) string {
	return fmt.Sprintf("drive-envelope-%s-%s.json", now.Format(reportTimestampLayout), suffix)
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
