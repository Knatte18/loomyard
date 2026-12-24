// driverreport.go composes the path of one loom driver attempt's drive report.
// It also holds the one production entropy source that path composes over.

package loomcli

import (
	"crypto/rand"
	"fmt"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// driverReportPath composes the path to one loom driver attempt's drive report.
// The path is in the drive-reports directory of run runID.
// The file name has the form "drive-report-<compact-timestamp>-<4-hex>.md".
//
// The time and the random part come from now and rand, so no real clock or entropy source is needed.
// The timestamp, from now(), keeps a directory listing of past attempts in chronological order.
// The random part, from rand(), keeps a same-second relaunch legal.
// An output file that already exists is rejected,
// so a relaunch after a driver stopped must not name the report the first attempt wrote.
//
// The directory is durable, so the reports can be committed and survive teardown.
func driverReportPath(l *lymcwd.Location, runID string, now func() time.Time, rand func() string) string {
	return filepath.Join(shedrun.DriveReportsDir(l, runID), sheddriver.ReportFileName(now(), rand()))
}

// newDriverReportRand returns the production random source for a drive report's file name.
// Each call of that source gives four lowercase hex characters.
func newDriverReportRand() func() string {
	return func() string {
		var b [2]byte
		// A read failure is not handled here: rand.Read on crypto/rand's global reader practically never fails.
		// The suffix only avoids collisions, not guesses,
		// so a zeroed buffer printing "0000" risks only a same-second collision, which the timestamp already makes unlikely.
		_, _ = rand.Read(b[:])
		return fmt.Sprintf("%04x", b)
	}
}
