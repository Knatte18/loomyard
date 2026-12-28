// breach_test.go pins when reading a part of a file is a breach, and for which reason.

package batchingnudge_test

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shuttleengine/batchingnudge"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSliceReason(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	read := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	long := func(modTime, lastReadAt time.Time) batchingnudge.SliceFacts {
		return batchingnudge.SliceFacts{LinesKnown: true, Lines: 20, Statted: true, ModTime: modTime, LastReadAt: lastReadAt}
	}
	const short = "a file under 20 lines"
	const unchanged = "a file you already read that has not changed since"
	tests := []struct {
		name  string
		facts batchingnudge.SliceFacts
		want  string
	}{
		{"ShortFile", batchingnudge.SliceFacts{LinesKnown: true, Lines: 5, Statted: true, ModTime: read}, short},
		{"ShortFileWhoseStatFailed", batchingnudge.SliceFacts{LinesKnown: true, Lines: 5}, short},
		{"UnreadFileAtExactlyTheSliceLines", long(read, time.Time{}), ""},
		{"UnreadLongFile", batchingnudge.SliceFacts{LinesKnown: true, Lines: 40, Statted: true, ModTime: read}, ""},
		{"UnchangedFileReadBefore", long(read.Add(-time.Minute), read), unchanged},
		{"FileModifiedAsItWasRead", long(read, read), unchanged},
		{"FileChangedSince", long(read.Add(time.Minute), read), ""},
		// An earlier read whose message carries no timestamp leaves LastReadAt zero.
		{"EarlierReadOfUnknownTime", long(time.Time{}, time.Time{}), ""},
		{"UnreadableFile", batchingnudge.SliceFacts{Statted: true, ModTime: read, LastReadAt: read}, ""},
		{"UnstattedLongFile", batchingnudge.SliceFacts{LinesKnown: true, Lines: 20, LastReadAt: read}, ""},
	}
	settings := batchingnudge.Config{SliceLines: 20}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := settings.SliceReason(tt.facts); got != tt.want {
				t.Errorf("SliceReason(%+v) = %q; want %q", tt.facts, got, tt.want)
			}
		})
	}
}
