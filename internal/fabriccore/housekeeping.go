// housekeeping.go holds the rules of a store's compaction after a pair's removal:
// which kind a store gets, which times a success records, and which local archive tags a daily compaction drops.

package fabriccore

import "time"

// CompactionInterval is the least time between two compactions of one kind of one store.
const CompactionInterval = 24 * time.Hour

// StoreCompaction is the kind of compaction a store gets after a pair's removal.
type StoreCompaction int

// The kinds of store compaction.
const (
	// CompactionNone leaves the store as it is.
	CompactionNone StoreCompaction = iota
	// CompactionAutoGC runs `git gc --auto`, which packs only once the loose objects pass a threshold.
	CompactionAutoGC
	// CompactionGeometric is a daily compaction by a geometric repack, which deletes no object.
	CompactionGeometric
	// CompactionFullGC is a daily compaction by a full gc, which also prunes unreachable objects.
	CompactionFullGC
)

// StoreCompactionFor returns the kind of compaction a store gets at now.
// compacted is when the store was last repacked by either daily kind, and pruned is when it last had the full gc.
// found reports whether the store has a record of those times at all.
// othersLive reports whether another pair may be mid-step, which holds off every kind that deletes an object.
// With no other pair live, a store whose last full gc or last repack is a day old or more gets the full gc,
// and any other gets `git gc --auto`.
// With another pair live, a store whose last repack is that old gets the geometric repack, and any other nothing.
func StoreCompactionFor(compacted, pruned time.Time, found, othersLive bool, now time.Time) StoreCompaction {
	repackDue := compactionDue(compacted, found, now)
	if othersLive {
		if repackDue {
			return CompactionGeometric
		}
		return CompactionNone
	}
	if repackDue || compactionDue(pruned, found, now) {
		return CompactionFullGC
	}
	return CompactionAutoGC
}

// RecordedTimes reports which times a successful compaction of this kind sets to now:
// the last repack after either daily kind, and the last full gc after the full gc only.
func (c StoreCompaction) RecordedTimes() (compacted, pruned bool) {
	return c == CompactionGeometric || c == CompactionFullGC, c == CompactionFullGC
}

// compactionDue reports whether a store last compacted at last is due another compaction at now.
// A store with no record of a compaction, found false, is due.
// So is one whose record lies in the future, since a clock set back would otherwise hold it off.
func compactionDue(last time.Time, found bool, now time.Time) bool {
	return !found || last.After(now) || now.Sub(last) >= CompactionInterval
}

// ArchiveTagCopy is a local archive tag, the commit it names and its date.
// A lightweight tag carries no date of its own, so the date is the committer time of that commit.
type ArchiveTagCopy struct {
	// Name is the tag's short name, such as archive/<slug>/<sha>.
	Name string
	// Commit is the full hex name of the commit the tag names.
	Commit string
	// Dated is the tag's date.
	Dated time.Time
}

// ExpiredArchiveTags returns the tags of local dated before now less retention, in their order.
// A tag dated exactly at the cut stays.
func ExpiredArchiveTags(local []ArchiveTagCopy, now time.Time, retention time.Duration) []ArchiveTagCopy {
	cut := now.Add(-retention)
	var expired []ArchiveTagCopy
	for _, tag := range local {
		if tag.Dated.Before(cut) {
			expired = append(expired, tag)
		}
	}
	return expired
}

// DroppableArchiveTags returns the tags of expired that origin holds at the same commit.
// onOrigin maps each of origin's archive tags by name to its commit.
// Only those may be deleted locally: a tag origin lacks, or holds at another commit, may be the only copy of its tip.
func DroppableArchiveTags(expired []ArchiveTagCopy, onOrigin map[string]string) []ArchiveTagCopy {
	var droppable []ArchiveTagCopy
	for _, tag := range expired {
		if commit, held := onOrigin[tag.Name]; held && commit == tag.Commit {
			droppable = append(droppable, tag)
		}
	}
	return droppable
}
