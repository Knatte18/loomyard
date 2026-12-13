// housekeeping.go keeps the hub's two object stores compact without letting git compact them under live steps.
// It disables git's automatic gc and maintenance, and after a pair's removal it compacts each store in the foreground.
// Compacting a store deletes the local archive tags past their retention that origin holds at the same commit.
// It then repacks: a full gc when no other pair is live, else a geometric repack that deletes no object.
// A store is compacted once its last compaction is a day old.
// It is also compacted once its last full gc is that old and no other pair is live.
// Between those runs, a removal with no other pair live runs `git gc --auto`.
// After a Bolt realigns onto a rewritten board history, it also expires the reflog entries that name the old history.
// gc deletes only unreachable objects older than a day and expired reflog entries.
// The realign's expiry drops at once the entries a ref's own tip no longer reaches, and for HEAD those no ref reaches.
// It prunes no object.
// So neither step deletes anything the destruction gate protects.

package fabricengine

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
)

// defaultGCAutoThreshold is git's default gc.auto, the loose-object estimate above which `gc --auto` packs.
const defaultGCAutoThreshold = 6700

type namedStore struct {
	name string
	path string
}

func hubStores(l *lymcwd.Location) ([]namedStore, error) {
	recordsPath, err := RecordsRepoRoot(l)
	if err != nil {
		return nil, fmt.Errorf("resolve records repo root: %w", err)
	}
	return []namedStore{{name: "code", path: l.WorktreePath()}, {name: "records", path: recordsPath}}, nil
}

// disableStoreAutoGC sets gc.auto=0 and maintenance.auto=false in the shared config of both stores.
// maintenance.auto=false is needed as well.
// gc.auto does not govern the repack tasks of `git maintenance run --auto`.
// It attempts both stores whatever one returns, and its error joins every failure.
func disableStoreAutoGC(l *lymcwd.Location) error {
	stores, err := hubStores(l)
	if err != nil {
		return err
	}
	var failures []error
	for _, store := range stores {
		for _, setting := range [][2]string{{"gc.auto", "0"}, {"maintenance.auto", "false"}} {
			if _, err := gitexec.Run([]string{"config", setting[0], setting[1]}, store.path); err != nil {
				failures = append(failures, fmt.Errorf("set %s in the %s store: %w", setting[0], store.name, err))
			}
		}
	}
	return errors.Join(failures...)
}

// gcPruneExpire is the age past which gc prunes an unreachable loose object.
const gcPruneExpire = "1.day.ago"

// InFlightProbe answers, for the pair slug being removed, the live reed sessions that belong to other pairs.
// An empty answer means no other pair is mid-step; an error means the answer is unknown.
type InFlightProbe func(slug string) ([]string, error)

// archiveTagListDeadline bounds the read of origin's archive tags, which a removal waits for in the foreground.
const archiveTagListDeadline = 30 * time.Second

// compactionStamp is a store's record of its last daily compactions, kept in the hub's machine-local scratch directory.
type compactionStamp struct {
	// Compacted is when the store was last repacked, by either kind of compaction.
	Compacted time.Time `json:"compacted"`
	// Pruned is when the store last had the full gc, which prunes objects.
	Pruned time.Time `json:"pruned"`
}

// compactionStampPath returns the path of the compaction record of the store named store in the hub at hubPath.
func compactionStampPath(hubPath, store string) string {
	return filepath.Join(fabriclayout.HubScratchDir(hubPath), lymdirs.HousekeepingDirName, store+".json")
}

// housekeepStores disables auto gc in both stores, then compacts each in the foreground.
// A store whose last compaction is a day old or more, or never ran, gets the daily compaction.
// So does one whose last full gc is that old, while no other pair is live.
// Any other is gc'ed with `git gc --auto` while no other pair is live.
// Another pair counts as live when t's in-flight probe reports one of its sessions or fails:
// a live step may hold objects no ref reaches yet, so no object is pruned then.
// It never prunes a worktree's admin entry, which stays under the destruction gate.
// It is best-effort: a failure is logged as a warning and never fails the caller.
func housekeepStores(l *lymcwd.Location, reader *snapshotReader, slug string, t *Topology) {
	if err := disableStoreAutoGC(l); err != nil {
		logger.Warn("fabricengine: disabling store auto gc failed (non-fatal)", "error", err)
	}
	othersLive := otherPairsLive(slug, t.inFlight)

	stores, err := hubStores(l)
	if err != nil {
		logger.Warn("fabricengine: store housekeeping skipped (non-fatal)", "error", err)
		return
	}
	now := time.Now()
	for _, store := range stores {
		stampPath := compactionStampPath(l.HubPath, store.name)
		stamp, found, err := state.ReadJSON[compactionStamp](stampPath, stampPath+".lock")
		if err != nil {
			logger.Warn("fabricengine: the store's compaction record is unreadable; compacting it (non-fatal)", "store", store.name, "error", err)
			found = false
		}
		kind := fabriccore.StoreCompactionFor(stamp.Compacted, stamp.Pruned, found, othersLive, now)
		switch kind {
		case fabriccore.CompactionAutoGC:
			runAutoGC(store, t.gcAutoThreshold)
		case fabriccore.CompactionGeometric, fabriccore.CompactionFullGC:
			geometric := kind == fabriccore.CompactionGeometric
			if !compactStore(reader, store, geometric, t.cfg.ArchiveTagRetention(), now) {
				continue
			}
			setCompacted, setPruned := kind.RecordedTimes()
			if setCompacted {
				stamp.Compacted = now
			}
			if setPruned {
				stamp.Pruned = now
			}
			if err := state.WriteJSON(stampPath, stampPath+".lock", stamp); err != nil {
				logger.Warn("fabricengine: recording the store's compaction failed (non-fatal)", "store", store.name, "error", err)
			}
		}
	}
}

// otherPairsLive reports whether a pair other than slug may be mid-step: probe reports one of its sessions, or fails.
// A nil probe reports none.
func otherPairsLive(slug string, probe InFlightProbe) bool {
	if probe == nil {
		return false
	}
	sessions, err := probe(slug)
	if err != nil {
		logger.Warn("fabricengine: the live sessions of other pairs are unknown; housekeeping prunes no object (non-fatal)", "slug", slug, "error", err)
		return true
	}
	if len(sessions) > 0 {
		logger.Info("fabricengine: other pairs have live sessions; housekeeping prunes no object", "slug", slug, "sessions", sessions)
		return true
	}
	return false
}

// compactStore deletes the store's expired archive tags that origin holds, then repacks the store.
// It reports whether the repack succeeded.
// With geometric it runs a geometric repack, which rolls loose objects and small packs into larger packs.
// That repack writes a multi-pack index and deletes no object, so concurrent git work loses nothing.
// Otherwise it runs a full gc, which also prunes unreachable objects older than a day.
func compactStore(reader *snapshotReader, store namedStore, geometric bool, retention time.Duration, now time.Time) bool {
	dropExpiredArchiveTags(reader, store, retention, now)

	args := []string{
		"-c", "gc.worktreePruneExpire=never",
		"-c", "gc.pruneExpire=" + gcPruneExpire,
		"gc", "--quiet",
	}
	if geometric {
		args = []string{"repack", "-d", "--geometric=2", "--write-midx", "--quiet"}
	}
	logger.Info("fabricengine: compacting store", "store", store.name, "path", store.path, "prunes", !geometric)
	if _, err := gitexec.Run(args, store.path); err != nil {
		logger.Warn("fabricengine: store compaction failed (non-fatal)", "store", store.name, "path", store.path, "error", err)
		return false
	}
	logger.Info("fabricengine: store compaction finished", "store", store.name, "path", store.path)
	return true
}

// dropExpiredArchiveTags deletes the store's local archive tags dated past retention.
// It deletes only a tag origin holds at the same commit.
// A deleted tag stays fetchable from origin.
// It reads origin only when a tag is past retention, and an origin it cannot read keeps every tag.
func dropExpiredArchiveTags(reader *snapshotReader, store namedStore, retention time.Duration, now time.Time) {
	refs, err := reader.repo(store.path).TagRefs(fabriclayout.ArchiveTagPrefix)
	if err != nil {
		logger.Warn("fabricengine: listing the store's archive tags failed; none dropped (non-fatal)", "store", store.name, "error", err)
		return
	}
	local := make([]fabriccore.ArchiveTagCopy, 0, len(refs))
	for _, ref := range refs {
		local = append(local, fabriccore.ArchiveTagCopy{Name: ref.Name, Commit: ref.Commit, Dated: ref.Committed})
	}
	expired := fabriccore.ExpiredArchiveTags(local, now, retention)
	if len(expired) == 0 {
		return
	}
	onOrigin, err := remoteTagsUnder(reader, store.path, fabriclayout.ArchiveTagPrefix, archiveTagListDeadline)
	if err != nil {
		logger.Warn("fabricengine: origin's archive tags are unknown; every local one kept (non-fatal)", "store", store.name, "error", err)
		return
	}
	dropped := 0
	for _, tag := range fabriccore.DroppableArchiveTags(expired, onOrigin) {
		// The expected old value makes git refuse a tag that moved since it was read.
		if _, err := gitexec.Run([]string{"update-ref", "-d", "refs/tags/" + tag.Name, tag.Commit}, store.path); err != nil {
			logger.Warn("fabricengine: deleting a local archive tag failed (non-fatal)", "store", store.name, "tag", tag.Name, "error", err)
			continue
		}
		dropped++
	}
	logger.Info("fabricengine: local archive tags past retention dropped", "store", store.name, "expired", len(expired), "dropped", dropped)
}

// expireRealignedReflogs expires the reflog entries of the board checkout at boltDir that its tips no longer reach.
// It covers the board branch, its tracking ref and the checkout's HEAD.
// In the two-repository layout it also covers the symbolic ref origin's HEAD, whose own log is empty.
// It drops only entries the ref's current tip no longer reaches, and for HEAD only entries no ref reaches,
// so the entry naming each tip stays for the next realign's read.
// It prunes no object: the compaction of housekeepStores does, with its prune expiry.
// It is best-effort: a failure is logged as a warning and never fails the realign.
// The checkout stands on a branch, since a realign has a base only on one.
func expireRealignedReflogs(repo *gitrepo.Repo, boltDir string) {
	branch, _, err := repo.HeadRef()
	if err != nil {
		logger.Warn("fabricengine: reading the board's branch failed; its reflogs kept (non-fatal)", "dir", boltDir, "error", err)
		return
	}
	namespace, err := originNamespaceAt(repo, boltDir)
	if err != nil {
		logger.Warn("fabricengine: reading the board store's layout failed; its reflogs kept (non-fatal)", "dir", boltDir, "error", err)
		return
	}
	refs := []string{"refs/heads/" + branch, originRefPrefix + branch}
	if namespace == (gitrepo.RefNamespace{}) {
		refs = append(refs, originRefPrefix+"HEAD")
	}
	for _, ref := range refs {
		_, held, err := repo.RefObject(ref)
		if err != nil {
			logger.Warn("fabricengine: reading a board ref failed; its reflog kept (non-fatal)", "dir", boltDir, "ref", ref, "error", err)
			continue
		}
		if !held {
			continue
		}
		if err := repo.ExpireUnreachableReflog(ref); err != nil {
			logger.Warn("fabricengine: expiring a board reflog failed (non-fatal)", "dir", boltDir, "ref", ref, "error", err)
		}
	}
	if err := repo.ExpireUnreachableReflog("HEAD"); err != nil {
		logger.Warn("fabricengine: expiring the board checkout's HEAD reflog failed (non-fatal)", "dir", boltDir, "error", err)
	}
}

// runAutoGC runs `git gc --auto` in the foreground in store, packing once its loose objects pass gcAutoThreshold.
func runAutoGC(store namedStore, gcAutoThreshold int) {
	args := []string{
		"-c", "gc.auto=" + strconv.Itoa(gcAutoThreshold),
		"-c", "gc.autoDetach=false",
		"-c", "gc.worktreePruneExpire=never",
		"-c", "gc.pruneExpire=" + gcPruneExpire,
		"gc", "--auto", "--quiet",
	}
	logger.Info("fabricengine: running foreground gc", "store", store.name, "path", store.path)
	if _, err := gitexec.Run(args, store.path); err != nil {
		logger.Warn("fabricengine: store gc failed (non-fatal)", "store", store.name, "path", store.path, "error", err)
		return
	}
	logger.Info("fabricengine: foreground gc finished", "store", store.name, "path", store.path)
}
