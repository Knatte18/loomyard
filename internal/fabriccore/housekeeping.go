// housekeeping.go holds the rules of a store's compaction after a pair's removal:
// which kind a store gets, which times a success records, and which local archive tags a daily compaction drops.
// It also holds which of origin's archive tags the daily origin expiry deletes.

package fabriccore

import (
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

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

// ArchiveTagCopy is an archive tag, local or on origin, the commit it names and its date.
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

// RecordsBranchStems returns the names of branches that end in recordsSuffix, with that suffix removed, in their order.
// branches are origin's branch names under its records namespace.
// recordsSuffix is the suffix every records branch ends in.
func RecordsBranchStems(branches []string, recordsSuffix string) []string {
	var stems []string
	for _, branch := range branches {
		if stem, isRecords := strings.CutSuffix(branch, recordsSuffix); isRecords && stem != "" {
			stems = append(stems, stem)
		}
	}
	return stems
}

// slugHasRecordsBranch reports whether one of stems, a records branch name with its suffix removed, ends in slug.
// A branch made under any prefix counts, since the prefix may change while pairs are live.
func slugHasRecordsBranch(slug string, stems []string) bool {
	for _, stem := range stems {
		if strings.HasSuffix(stem, slug) {
			return true
		}
	}
	return false
}

// OriginArchiveTagsToExpire returns the tags of origin that an expiry deletes there at now, in their order.
// origin holds origin's archive tags, each dated by its commit; a zero date is one that could not be read.
// stems are origin's records branch names with their records suffix removed.
// A tag is chosen only when its slug parses, its date was read and lies before now less retention,
// and no records branch of its slug stands on origin.
// A tag dated exactly at the cut stays.
func OriginArchiveTagsToExpire(origin []ArchiveTagCopy, stems []string, now time.Time, retention time.Duration) []ArchiveTagCopy {
	cut := now.Add(-retention)
	var chosen []ArchiveTagCopy
	for _, tag := range origin {
		slug, named := fabriclayout.ArchiveTagSlug(tag.Name)
		if !named || tag.Dated.IsZero() || !tag.Dated.Before(cut) || slugHasRecordsBranch(slug, stems) {
			continue
		}
		chosen = append(chosen, tag)
	}
	return chosen
}

// ArchiveTagKeeps are the facts that keep a local archive tag origin no longer holds.
type ArchiveTagKeeps struct {
	// OriginRead reports whether origin's archive tags and records branches were both listed.
	// Unread, every local tag is kept.
	OriginRead bool
	// OnOrigin maps each of origin's archive tags by name to its commit.
	OnOrigin map[string]string
	// Stems are origin's records branch names with their records suffix removed.
	Stems []string
	// RemovedSlug is the slug of the pair whose removal runs the compaction.
	RemovedSlug string
	// PendingSlugs holds each slug with a pending-teardown record on this machine.
	PendingSlugs map[string]bool
	// LockedSlugs holds each slug whose teardown lock a process holds exclusive, or whose probe failed.
	LockedSlugs map[string]bool
}

// OrphanedArchiveTagCopies returns the tags of local that origin's expiry discarded, in their order.
// These are the tags dated before now less retention, the origin retention, that origin no longer holds by name.
// A tag dated exactly at the cut stays.
// Every tag is kept when origin was not read.
// A tag is also kept when its slug does not parse or is the removed one.
// So is one whose slug has a pending teardown, a held teardown lock or a records branch on origin.
// Such a tag may be the only copy of a tip a teardown still has to push, or one a standing branch still needs.
func OrphanedArchiveTagCopies(local []ArchiveTagCopy, now time.Time, retention time.Duration, keeps ArchiveTagKeeps) []ArchiveTagCopy {
	if !keeps.OriginRead {
		return nil
	}
	var orphaned []ArchiveTagCopy
	for _, tag := range ExpiredArchiveTags(local, now, retention) {
		if _, held := keeps.OnOrigin[tag.Name]; held {
			continue
		}
		slug, named := fabriclayout.ArchiveTagSlug(tag.Name)
		if !named || slug == keeps.RemovedSlug || keeps.PendingSlugs[slug] || keeps.LockedSlugs[slug] || slugHasRecordsBranch(slug, keeps.Stems) {
			continue
		}
		orphaned = append(orphaned, tag)
	}
	return orphaned
}
