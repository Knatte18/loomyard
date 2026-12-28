// reportfiles_test.go covers the names of the files a driver leaves in a run's drive-reports directory.

package sheddriver

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

//testtiming:keep pins the drive-reports file names, a timestamp ahead of four hex characters that differ within one second; the covering driver tests only use a path
func TestDriveReportsFilesOfOneSecondGetNamesOfTheirOwn(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "drive-reports")
	now := time.Date(2026, 9, 20, 12, 0, 0, 0, time.UTC)

	reportName := regexp.MustCompile(`^drive-report-20260920-120000-[0-9a-f]{4}\.md$`)
	paths := map[string]bool{}
	// Sixteen equal random suffixes in a row never happen, while one equal pair can.
	for range 16 {
		path := NewReportPath(dir, now)
		if filepath.Dir(path) != dir || !reportName.MatchString(filepath.Base(path)) {
			t.Errorf("NewReportPath() = %q; want a file of %s matching %s", path, dir, reportName)
		}
		paths[path] = true
	}
	if len(paths) == 1 {
		t.Errorf("NewReportPath() gave 16 reports of one second the same path: %v", paths)
	}

	path, err := SaveEnvelope(dir, now, []byte(`{"ok":true}`))
	if err != nil {
		t.Fatalf("SaveEnvelope() = %v; want nil", err)
	}
	envelopeName := regexp.MustCompile(`^drive-envelope-20260920-120000-[0-9a-f]{4}\.json$`)
	if filepath.Dir(path) != dir || !envelopeName.MatchString(filepath.Base(path)) {
		t.Errorf("SaveEnvelope() = %q; want a file of %s matching %s", path, dir, envelopeName)
	}
	if saved, err := os.ReadFile(path); err != nil || string(saved) != `{"ok":true}` {
		t.Errorf("saved envelope = %q, %v; want the raw envelope", saved, err)
	}
}
