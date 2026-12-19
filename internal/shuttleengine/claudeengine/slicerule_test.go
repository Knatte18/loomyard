// slicerule_test.go pins when a sliced Read is a breach, and for which reason.

package claudeengine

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
		return sliceFacts{linesKnown: true, lines: 20, statted: true, modTime: modTime, lastReadAt: lastReadAt}
	}
	const short = "a file under 20 lines"
	const unchanged = "a file you already read that has not changed since"
	tests := []struct {
		name  string
		facts sliceFacts
		want  string
	}{
		{"ShortFile", sliceFacts{linesKnown: true, lines: 5, statted: true, modTime: read}, short},
		{"ShortFileWhoseStatFailed", sliceFacts{linesKnown: true, lines: 5}, short},
		{"UnreadFileAtExactlyTheSliceLines", long(read, time.Time{}), ""},
		{"UnreadLongFile", sliceFacts{linesKnown: true, lines: 40, statted: true, modTime: read}, ""},
		{"UnchangedFileReadBefore", long(read.Add(-time.Minute), read), unchanged},
		{"FileModifiedAsItWasRead", long(read, read), unchanged},
		{"FileChangedSince", long(read.Add(time.Minute), read), ""},
		// An earlier read whose message carries no timestamp leaves lastReadAt zero.
		{"EarlierReadOfUnknownTime", long(time.Time{}, time.Time{}), ""},
		{"UnreadableFile", sliceFacts{statted: true, modTime: read, lastReadAt: read}, ""},
		{"UnstattedLongFile", sliceFacts{linesKnown: true, lines: 20, lastReadAt: read}, ""},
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
