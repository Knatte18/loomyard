// housekeeping_test.go tests the rules of a store's compaction: which kind a store gets and which archive tags it drops.

package fabriccore_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStoreCompactionFor(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	hourAgo := now.Add(-time.Hour)
	dayAgo := now.Add(-24 * time.Hour)
	tests := []struct {
		name          string
		compacted     time.Time
		pruned        time.Time
		found         bool
		othersLive    bool
		want          fabriccore.StoreCompaction
		wantCompacted bool
		wantPruned    bool
	}{
		{"NeverCompactedLive", time.Time{}, time.Time{}, false, true, fabriccore.CompactionGeometric, true, false},
		{"NeverCompactedIdle", time.Time{}, time.Time{}, false, false, fabriccore.CompactionFullGC, true, true},
		{"CompactedAnHourAgoLive", hourAgo, dayAgo, true, true, fabriccore.CompactionNone, false, false},
		{"CompactedADayAgoLive", dayAgo, hourAgo, true, true, fabriccore.CompactionGeometric, true, false},
		{"CompactedAnHourAgoIdlePrunedADayAgo", hourAgo, dayAgo, true, false, fabriccore.CompactionFullGC, true, true},
		{"CompactedAndPrunedAnHourAgoIdle", hourAgo, hourAgo, true, false, fabriccore.CompactionAutoGC, false, false},
		{"RecordInTheFutureLive", now.Add(time.Hour), now.Add(time.Hour), true, true, fabriccore.CompactionGeometric, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := fabriccore.StoreCompactionFor(tt.compacted, tt.pruned, tt.found, tt.othersLive, now)
			if got != tt.want {
				t.Errorf("StoreCompactionFor(%v, %v, %v, %v, %v) = %v; want %v",
					tt.compacted, tt.pruned, tt.found, tt.othersLive, now, got, tt.want)
			}
			if compacted, pruned := got.RecordedTimes(); compacted != tt.wantCompacted || pruned != tt.wantPruned {
				t.Errorf("%v.RecordedTimes() = (%v, %v); want (%v, %v)", got, compacted, pruned, tt.wantCompacted, tt.wantPruned)
			}
		})
	}
}

func TestExpiredAndDroppableArchiveTags(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	retention := 30 * 24 * time.Hour
	old := fabriccore.ArchiveTagCopy{Name: "archive/old/aaaaaaaaaaaa", Commit: "aaaa", Dated: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)}
	atCut := fabriccore.ArchiveTagCopy{Name: "archive/at-cut/bbbbbbbbbbbb", Commit: "bbbb", Dated: time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)}
	young := fabriccore.ArchiveTagCopy{Name: "archive/young/cccccccccccc", Commit: "cccc", Dated: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	unpushed := fabriccore.ArchiveTagCopy{Name: "archive/unpushed/dddddddddddd", Commit: "dddd", Dated: time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC)}
	moved := fabriccore.ArchiveTagCopy{Name: "archive/moved/eeeeeeeeeeee", Commit: "eeee", Dated: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)}

	expired := fabriccore.ExpiredArchiveTags([]fabriccore.ArchiveTagCopy{old, atCut, young, unpushed, moved}, now, retention)
	if want := []fabriccore.ArchiveTagCopy{old, unpushed, moved}; !reflect.DeepEqual(expired, want) {
		t.Errorf("ExpiredArchiveTags() = %v; want %v, the tags dated before the cut", expired, want)
	}

	onOrigin := map[string]string{old.Name: old.Commit, young.Name: young.Commit, moved.Name: "ffff"}
	droppable := fabriccore.DroppableArchiveTags(expired, onOrigin)
	if want := []fabriccore.ArchiveTagCopy{old}; !reflect.DeepEqual(droppable, want) {
		t.Errorf("DroppableArchiveTags() = %v; want %v, the expired tags origin holds at the same commit", droppable, want)
	}
}
