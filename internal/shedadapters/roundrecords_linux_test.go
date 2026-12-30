// roundrecords_linux_test.go covers round record writes that fail part-way, under a file size limit only Linux sets.

package shedadapters

import (
	"errors"
	"io/fs"
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/fsizekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// roundRecordWriteLimitBytes is a file size limit below the length of every round record.
const roundRecordWriteLimitBytes = 8

// roundRecordWrites holds the first write of each record of round 1, with the path it writes under the run directory.
var roundRecordWrites = []struct {
	name  string
	path  func(runDir string) string
	write func(runDir string) error
}{
	{
		name: "escalation",
		path: func(runDir string) string { return escalationPath(runDir, 1) },
		write: func(runDir string) error {
			return writeEscalation(runDir, 1, EscalationCircling, "brief", "", escalationState{})
		},
	},
	{
		name: "parent-notice",
		path: func(runDir string) string { return parentNoticePath(runDir, 1) },
		write: func(runDir string) error {
			return writeEscalation(runDir, 1, EscalationCircling, "brief", "a parent notice", escalationState{})
		},
	},
	{
		name:  "decision-snapshot",
		path:  func(runDir string) string { return decisionSnapshotPath(runDir, 1) },
		write: func(runDir string) error { return writeDecisionSnapshot(runDir, 1, "") },
	},
	{
		name:  "usage",
		path:  func(runDir string) string { return roundUsagePath(runDir, 1) },
		write: func(runDir string) error { return writeRoundUsage(runDir, 1, roundUsage{}) },
	},
	{
		name:  "facts",
		path:  func(runDir string) string { return factsPath(runDir, 1) },
		write: func(runDir string) error { return writeRoundFacts("bouncer", runDir, 1, false, "", nil) },
	},
	{
		name:  "focus",
		path:  func(runDir string) string { return FocusPath(runDir, 1) },
		write: func(runDir string) error { return writeFocus(FocusPath(runDir, 1), focusFile{Round: 1}) },
	},
	{
		name:  "acceptance",
		path:  func(runDir string) string { return roundAcceptancePath(runDir, 1) },
		write: func(runDir string) error { return writeAcceptance(runDir, 1, "digest") },
	},
}

// init registers every round record write as an operation a child runs under the file size limit.
func init() {
	for _, record := range roundRecordWrites {
		fsizekit.Register("round-record-"+record.name, record.write)
	}
}

func TestRoundRecords_FailedWriteLeavesNoTornRecord(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	for _, record := range roundRecordWrites {
		t.Run(record.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if got := fsizekit.RunUnderLimit(t, "round-record-"+record.name, roundRecordWriteLimitBytes, dir); got == "" {
				t.Fatal("the write under the file size limit = nil; want an error")
			}
			if torn, err := os.ReadFile(record.path(dir)); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the record after the failed write = %q, %v; want none", torn, err)
			}
		})
	}
}
