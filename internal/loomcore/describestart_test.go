// describestart_test.go covers which change descriptions may be the text of a Describe session.

package loomcore_test

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDescribeMayHaveRewritten(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	at := func(minute, second, nanosecond int) time.Time {
		return time.Date(2026, 3, 4, 10, minute, second, nanosecond, time.UTC)
	}
	writer := loomcore.DescribeStartEntry{At: "2026-03-04T10:01:00Z", WriterSpawn: true}
	verify := loomcore.DescribeStartEntry{At: "2026-03-04T10:02:00Z"}
	describe := loomcore.DescribeStartEntry{At: "2026-03-04T10:08:00Z", Describe: true}
	sentBack := loomcore.DescribeStartEntry{At: "2026-03-04T10:05:00Z", Goto: true}
	laterWriter := loomcore.DescribeStartEntry{At: "2026-03-04T10:09:00Z", WriterSpawn: true}
	reached := []loomcore.DescribeStartEntry{writer, verify, describe}

	tests := []struct {
		name    string
		history []loomcore.DescribeStartEntry
		written []time.Time
		want    bool
	}{
		{"AFileOlderThanTheCutOff", reached, []time.Time{at(1, 30, 0)}, false},
		{"AFileNewerThanTheCutOff", reached, []time.Time{at(1, 30, 0), at(3, 0, 0)}, true},
		{"AFileWrittenInTheCutOffsOwnSecond", reached, []time.Time{at(2, 0, 900_000_000)}, false},
		{"WithNoDescribeOrGotoTheLastEntryIsTheCutOff", []loomcore.DescribeStartEntry{writer, verify}, []time.Time{at(1, 30, 0)}, false},
		{"AGotoAheadOfTheFirstDescribeSetsTheCutOff", []loomcore.DescribeStartEntry{writer, sentBack, describe}, []time.Time{at(3, 0, 0)}, true},
		{"AWriterSpawnHidesAnEarlierDescribe", []loomcore.DescribeStartEntry{writer, verify, describe, laterWriter}, []time.Time{at(8, 30, 0)}, false},
		{"AnUnparsableTime", []loomcore.DescribeStartEntry{{At: "yesterday", WriterSpawn: true}}, []time.Time{at(0, 0, 0)}, true},
		{"NoTimeAheadOfTheDescribe", []loomcore.DescribeStartEntry{describe}, []time.Time{at(0, 0, 0)}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.DescribeMayHaveRewritten(tt.history, tt.written); got != tt.want {
				t.Errorf("DescribeMayHaveRewritten(%v, %v) = %v; want %v", tt.history, tt.written, got, tt.want)
			}
		})
	}
}
