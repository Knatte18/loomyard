// failurelog_test.go holds the checks tests make on the warnings and recoveries in a captured log.

package shuttleengine

import (
	"strings"
	"testing"
)

// countLevelLines counts the lines of a captured log at level (WARN, INFO or DEBUG) that contain text.
func countLevelLines(log, level, text string) int {
	count := 0
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, "level="+level) && strings.Contains(line, text) {
			count++
		}
	}
	return count
}

// requireFailureEpisode requires log to hold exactly one WARN line of failure and exactly one INFO line of recovery.
// It also requires debugLines DEBUG lines of the failure, each stamped with failed_ticks=.
func requireFailureEpisode(t *testing.T, log, failure string, debugLines int, recovery string) {
	t.Helper()
	if got := countLevelLines(log, "WARN", failure); got != 1 {
		t.Errorf("WARN lines of %q = %d, want 1; log: %s", failure, got, log)
	}
	if got := countLevelLines(log, "DEBUG", failure); got != debugLines {
		t.Errorf("DEBUG lines of %q = %d, want %d; log: %s", failure, got, debugLines, log)
	}
	stamped := 0
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, "level=DEBUG") && strings.Contains(line, failure) && strings.Contains(line, "failed_ticks=") {
			stamped++
		}
	}
	if stamped != debugLines {
		t.Errorf("DEBUG lines of %q stamped with failed_ticks= = %d, want %d; log: %s", failure, stamped, debugLines, log)
	}
	if got := countLevelLines(log, "INFO", recovery); got != 1 {
		t.Errorf("INFO lines of %q = %d, want 1; log: %s", recovery, got, log)
	}
}
