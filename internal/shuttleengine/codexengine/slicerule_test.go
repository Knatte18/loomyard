// slicerule_test.go pins when a line-range read is a breach, and for which reason.

package codexengine

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSliceReason(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	read := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	long := func(modTime, lastReadAt time.Time) sliceFacts {
		return sliceFacts{recorded: true, resolved: true, linesKnown: true, lines: 20, statted: true, modTime: modTime, lastReadAt: lastReadAt}
	}
	const short = "a file under 20 lines"
	const unchanged = "a file you already read that has not changed since"
	tests := []struct {
		name  string
		facts sliceFacts
		want  string
	}{
		{"UnrecordedRead", sliceFacts{resolved: true, linesKnown: true, lines: 5}, ""},
		{"UnresolvedPath", sliceFacts{recorded: true, linesKnown: true, lines: 5}, ""},
		{"UnreadableFile", sliceFacts{recorded: true, resolved: true, statted: true, modTime: read, lastReadAt: read}, ""},
		{"ShortFile", sliceFacts{recorded: true, resolved: true, linesKnown: true, lines: 5}, short},
		{"UnstattedLongFile", sliceFacts{recorded: true, resolved: true, linesKnown: true, lines: 20, lastReadAt: read}, ""},
		{"UnreadFileAtExactlyTheSliceLines", long(read, time.Time{}), ""},
		{"UnchangedFileReadBefore", long(read.Add(-time.Minute), read), unchanged},
		{"FileModifiedAsItWasRead", long(read, read), unchanged},
		{"FileChangedSince", long(read.Add(time.Minute), read), ""},
		// An earlier read whose cell carries no timestamp leaves lastReadAt zero.
		{"EarlierReadOfUnknownTime", long(time.Time{}, time.Time{}), ""},
	}
	settings := BatchingNudgeConfig{SliceLines: 20}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := sliceReason(settings, tt.facts); got != tt.want {
				t.Errorf("sliceReason(%+v) = %q; want %q", tt.facts, got, tt.want)
			}
		})
	}
}
