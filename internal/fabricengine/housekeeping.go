// housekeeping.go keeps the hub's two object stores compact without letting git compact them under live steps.
// It disables git's automatic gc and maintenance, and after a pair's removal it compacts each store in the foreground.
// Compacting a store deletes the local archive tags past their retention that origin holds at the same commit.
// With the origin retention on, compacting the records store also deletes the local copies of the tags origin expired.
// It then repacks: a full gc when no other pair is live, else a geometric repack that deletes no object.
// It also holds the daily expiry of the records store's archive tags on origin, whose leased deletes are irreversible.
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
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/weftname"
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
	return []namedStore{{name: "code", path: l.WorktreePath()}, {name: recordsStoreName, path: recordsPath}}, nil
}

// recordsStoreName names the records store among the hub's stores.
const recordsStoreName = "records"

// autoGCOffSettings are the keys, lower-cased as git lists them, and values that switch off a store's automatic gc.
// maintenance.auto=false is needed as well.
// gc.auto does not govern the repack tasks of `git maintenance run --auto`.
var autoGCOffSettings = [][2]string{{"gc.auto", "0"}, {"maintenance.auto", "false"}}

// disableStoreAutoGC sets gc.auto=0 and maintenance.auto=false in the shared config of both stores.
// A store whose own config already holds a setting's value gets no write of it, so a repeated call starts no git.
// It attempts both stores whatever one returns, and its error joins every failure.
func disableStoreAutoGC(l *lymcwd.Location) error {
	stores, err := hubStores(l)
	if err != nil {
		return err
	}
	var failures []error
	for _, store := range stores {
		held := localConfigValues(store.path)
		for _, setting := range autoGCOffSettings {
			if held[setting[0]] == setting[1] {
				continue
			}
			if _, err := gitexec.Run([]string{"config", setting[0], setting[1]}, store.path); err != nil {
				failures = append(failures, fmt.Errorf("set %s in the %s store: %w", setting[0], store.name, err))
			}
		}
	}
	return errors.Join(failures...)
}

// localConfigValues maps each key the repository config of the checkout at dir sets to the value git reads for it.
// Only the repository's own file counts, the one `git config <key> <value>` writes.
// A config that cannot be read yields an empty map, so the caller writes every setting.
func localConfigValues(dir string) map[string]string {
	entries, err := gitexec.RepositoryConfig(nil, dir)
	if err != nil {
		logger.Debug("fabricengine: read the store config before switching off auto gc", "dir", dir, "err", err)
		return map[string]string{}
	}
	values := map[string]string{}
	for _, entry := range entries {
		if entry.Scope == dotgit.ConfigScopeLocal {
			values[entry.Key] = entry.Value
		}
	}
	return values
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
	originRetention, originOn := t.cfg.OriginArchiveTagRetention()
	for _, store := range stores {
		tags := archiveTagDrop{retention: t.cfg.ArchiveTagRetention(), hubPath: l.HubPath, removedSlug: slug}
		if store.name == recordsStoreName {
			tags.originRetention, tags.originOn = originRetention, originOn
		}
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
			if !compactStore(reader, store, geometric, tags, now) {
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

// compactStore deletes the store's expired archive tags that tags allows, then repacks the store.
// It reports whether the repack succeeded.
// With geometric it runs a geometric repack, which rolls loose objects and small packs into larger packs.
// That repack writes a multi-pack index and deletes no object, so concurrent git work loses nothing.
// Otherwise it runs a full gc, which also prunes unreachable objects older than a day.
func compactStore(reader *snapshotReader, store namedStore, geometric bool, tags archiveTagDrop, now time.Time) bool {
	dropExpiredArchiveTags(reader, store, tags, now)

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

// archiveTagDrop is what a store's compaction reads to choose the local archive tags it deletes.
type archiveTagDrop struct {
	// retention is how long a local tag origin holds at the same commit is kept.
	retention time.Duration
	// originRetention is how long origin keeps the records store's tags, read only with originOn.
	originRetention time.Duration
	// originOn is set for the records store while the origin retention is on.
	originOn bool
	// hubPath is the hub's path, and removedSlug the slug of the pair whose removal runs the compaction.
	hubPath, removedSlug string
}

// dropExpiredArchiveTags deletes the store's local archive tags dated past tags' retention.
// It deletes only a tag origin holds at the same commit, so the tag stays fetchable from origin.
// With tags.originOn it also deletes the local tags dated past the origin retention that origin no longer holds.
// A pending or running teardown, the removal itself or an origin records branch of their slug keeps such tags.
// It reads origin only when a tag is past a retention, and an origin it cannot read keeps every tag.
func dropExpiredArchiveTags(reader *snapshotReader, store namedStore, tags archiveTagDrop, now time.Time) {
	local, err := localArchiveTagCopies(reader.repo(store.path))
	if err != nil {
		logger.Warn("fabricengine: listing the store's archive tags failed; none dropped (non-fatal)", "store", store.name, "error", err)
		return
	}
	expired := fabriccore.ExpiredArchiveTags(local, now, tags.retention)
	var pastOrigin []fabriccore.ArchiveTagCopy
	if tags.originOn {
		pastOrigin = fabriccore.ExpiredArchiveTags(local, now, tags.originRetention)
	}
	if len(expired) == 0 && len(pastOrigin) == 0 {
		return
	}
	onOrigin, err := remoteTagsUnder(reader, store.path, fabriclayout.ArchiveTagPrefix, archiveTagListDeadline)
	if err != nil {
		logger.Warn("fabricengine: origin's archive tags are unknown; every local one kept (non-fatal)", "store", store.name, "error", err)
		return
	}
	drops := fabriccore.DroppableArchiveTags(expired, onOrigin)
	if len(pastOrigin) > 0 {
		keeps := archiveCopyKeeps(reader, store.path, tags.hubPath, tags.removedSlug, pastOrigin, onOrigin)
		drops = append(drops, fabriccore.OrphanedArchiveTagCopies(local, now, tags.originRetention, keeps)...)
	}
	dropped := 0
	for _, tag := range drops {
		// The expected old value makes git refuse a tag that moved since it was read.
		if _, err := gitexec.Run([]string{"update-ref", "-d", "refs/tags/" + tag.Name, tag.Commit}, store.path); err != nil {
			logger.Warn("fabricengine: deleting a local archive tag failed (non-fatal)", "store", store.name, "tag", tag.Name, "error", err)
			continue
		}
		dropped++
	}
	logger.Info("fabricengine: local archive tags past retention dropped", "store", store.name,
		"expired", len(expired), "past_origin_retention", len(pastOrigin), "dropped", dropped)
}

// localArchiveTagCopies lists the archive tags of repo, each dated by its commit.
func localArchiveTagCopies(repo *gitrepo.Repo) ([]fabriccore.ArchiveTagCopy, error) {
	refs, err := repo.TagRefs(fabriclayout.ArchiveTagPrefix)
	if err != nil {
		return nil, err
	}
	local := make([]fabriccore.ArchiveTagCopy, 0, len(refs))
	for _, ref := range refs {
		local = append(local, fabriccore.ArchiveTagCopy{Name: ref.Name, Commit: ref.Commit, Dated: ref.Committed})
	}
	return local, nil
}

// archiveCopyKeeps reads what keeps the local archive tags of the records store at dir that origin no longer holds.
// pastOrigin are the local tags past the origin retention: only their slugs' teardown locks are probed.
// onOrigin maps origin's archive tags, already listed, by name to their commits.
// A failed read of origin's records branches or of the pending teardowns leaves the keeps unread, which keeps every tag.
func archiveCopyKeeps(reader *snapshotReader, dir, hubPath, removedSlug string, pastOrigin []fabriccore.ArchiveTagCopy, onOrigin map[string]string) fabriccore.ArchiveTagKeeps {
	keeps := fabriccore.ArchiveTagKeeps{OnOrigin: onOrigin, RemovedSlug: removedSlug, LockedSlugs: map[string]bool{}}
	stems, err := originRecordsBranchStems(reader, dir, archiveTagListDeadline)
	if err != nil {
		logger.Warn("fabricengine: origin's records branches are unknown; every local archive tag kept (non-fatal)", "dir", dir, "error", err)
		return keeps
	}
	pending, err := pendingTeardownSlugs(hubPath)
	if err != nil {
		logger.Warn("fabricengine: the pending teardowns are unknown; every local archive tag kept (non-fatal)", "hub", hubPath, "error", err)
		return keeps
	}
	for _, tag := range pastOrigin {
		if slug, named := fabriclayout.ArchiveTagSlug(tag.Name); named && !keeps.LockedSlugs[slug] && teardownLockHeld(hubPath, slug) {
			keeps.LockedSlugs[slug] = true
		}
	}
	keeps.OriginRead, keeps.Stems, keeps.PendingSlugs = true, stems, pending
	return keeps
}

// teardownLockHeld reports whether a process holds slug's teardown lock exclusive.
// It probes the lock shared, and only when its file exists, so no lock file is made for a long-gone slug.
// A probe that fails reads as held.
func teardownLockHeld(hubPath, slug string) bool {
	path := fabriclayout.TeardownLockPath(hubPath, slug)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return false
	} else if err != nil {
		return true
	}
	held, acquired, err := lock.TryAcquireReadLock(path)
	if err != nil || !acquired {
		return true
	}
	_ = held.Release()
	return false
}

// originRecordsBranchStems lists the records branches origin holds for the records store at dir.
// Each is named with its records suffix removed.
// A positive deadline bounds the read of origin.
func originRecordsBranchStems(reader *snapshotReader, dir string, deadline time.Duration) ([]string, error) {
	repo := reader.repo(dir)
	ns, err := originNamespaceAt(repo, dir)
	if err != nil {
		return nil, err
	}
	listing, err := repo.ListRemote(originRemoteName, gitrepo.RemoteQuery{Patterns: []string{ns.Branch("*")}, Deadline: deadline})
	if err != nil {
		return nil, err
	}
	var branches []string
	for _, advertised := range listing.Refs {
		local, mapped := ns.LocalRef(advertised.Name)
		if branch, isBranch := strings.CutPrefix(local, "refs/heads/"); mapped && isBranch && !advertised.Peeled {
			branches = append(branches, branch)
		}
	}
	return fabriccore.RecordsBranchStems(branches, weftname.Suffix), nil
}

// originDiscardedArchiveTags returns the full ref names of the local archive tags that origin's expiry discarded.
// They are the tags of the records store at dir past the origin retention that origin no longer holds.
// A tag a teardown or a records branch keeps is left out.
// A retention that is off or cannot be read, or an origin or store that cannot be read, discards none.
func originDiscardedArchiveTags(reader *snapshotReader, hubPath, prime, dir string, now time.Time) []string {
	l, err := lymcwd.NamedWorktree(hubPath, prime)
	if err != nil {
		return nil
	}
	cfg, err := LoadConfig(ConfigDirs(l))
	if err != nil {
		return nil
	}
	retention, on := cfg.OriginArchiveTagRetention()
	if !on {
		return nil
	}
	local, err := localArchiveTagCopies(reader.repo(dir))
	if err != nil {
		return nil
	}
	pastOrigin := fabriccore.ExpiredArchiveTags(local, now, retention)
	if len(pastOrigin) == 0 {
		return nil
	}
	onOrigin, err := remoteTagsUnder(reader, dir, fabriclayout.ArchiveTagPrefix, archiveTagListDeadline)
	if err != nil {
		return nil
	}
	keeps := archiveCopyKeeps(reader, dir, hubPath, "", pastOrigin, onOrigin)
	var names []string
	for _, tag := range fabriccore.OrphanedArchiveTagCopies(local, now, retention, keeps) {
		names = append(names, tagRefPrefix+tag.Name)
	}
	return names
}

// originArchiveTagDeleteBatch is how many tags one leased delete of the origin expiry carries.
// It bounds how many queued pushes one call adds to the push round and waits on.
const originArchiveTagDeleteBatch = 32

// originArchiveCommitFetchBatch is how many commits one fetch of the origin expiry names.
// It keeps one fetch's command line within Windows' command-line limit.
const originArchiveCommitFetchBatch = 256

// OriginArchiveTagExpiry is what one expiry of the records store's archive tags on origin did.
type OriginArchiveTagExpiry struct {
	// Listed reports whether origin's archive tags and records branches were both listed.
	Listed bool
	// Stopped reports whether the caller's proceed check stopped the expiry before a batch of deletes.
	Stopped bool
	// Deleted counts the tags deleted on origin.
	Deleted int
	// Kept counts the tags left on origin by the rule, those whose date could not be read and those a stop left.
	Kept int
	// Refused counts the tags whose delete origin refused, such as one that moved since it was read, or that failed.
	Refused int
}

// ExpireOriginArchiveTags deletes, on origin, the records store's archive tags dated before now less retention.
// A tag's date is the committer date of the commit it names; a commit only origin holds is fetched by its SHA to read it.
// It lists origin's archive tags, then its records branches.
// It keeps every tag of a slug with a records branch there, whatever prefix that branch was made under.
// A tag whose date cannot be read is kept, and a failed read of one tag's date keeps that tag alone.
// The deletes go out in leased batches through the records store's push round.
// Origin refuses a tag that moved since it was read, and a refused tag fails no other.
// proceed runs before each batch, and an error from it stops the expiry and is returned.
// An origin that cannot be listed deletes nothing and returns the error, with Listed false.
// A records store with no origin lists nothing and deletes nothing.
// The deletes are irreversible: a run whose tag goes keeps its records only where a local copy remains.
func ExpireOriginArchiveTags(l *lymcwd.Location, now time.Time, retention time.Duration, proceed func() error) (OriginArchiveTagExpiry, error) {
	var result OriginArchiveTagExpiry
	recordsRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return result, fmt.Errorf("resolve the records repository: %w", err)
	}
	reader := newSnapshotReader(l.HubPath, nil)
	repo := reader.repo(recordsRoot)
	if _, err := repo.RemoteURL(originRemoteName); err != nil {
		if errors.Is(err, gitrepo.ErrRemoteNotConfigured) {
			result.Listed = true
			return result, nil
		}
		return result, fmt.Errorf("read the origin of %s: %w", recordsRoot, err)
	}
	// The tags are listed first, so a teardown elsewhere that pushed a tag before this read is seen with its branch.
	originRefs, onOrigin, err := remoteTagRefsUnder(reader, recordsRoot, fabriclayout.ArchiveTagPrefix, 0)
	if err != nil {
		return result, fmt.Errorf("list origin's archive tags of %s: %w", recordsRoot, err)
	}
	stems, err := originRecordsBranchStems(reader, recordsRoot, 0)
	if err != nil {
		return result, fmt.Errorf("list origin's records branches of %s: %w", recordsRoot, err)
	}
	result.Listed = true

	dated := dateOriginArchiveTags(repo, onOrigin)
	expire := fabriccore.OriginArchiveTagsToExpire(dated, stems, now, retention)
	result.Kept = len(dated) - len(expire)
	ns, err := archiveTagNamespaceAt(reader, recordsRoot)
	if err != nil {
		result.Kept += len(expire)
		return result, fmt.Errorf("read the origin layout of %s: %w", recordsRoot, err)
	}
	for start := 0; start < len(expire); start += originArchiveTagDeleteBatch {
		if err := proceed(); err != nil {
			result.Stopped = true
			result.Kept += len(expire) - start
			return result, err
		}
		batch := expire[start:min(start+originArchiveTagDeleteBatch, len(expire))]
		leases := make([]gitrepo.TagLease, len(batch))
		for i, tag := range batch {
			leases[i] = gitrepo.TagLease{Name: tag.Name, Expect: originRefs[tag.Name]}
		}
		for i, deleteErr := range repo.DeleteRemoteTagsLeased(originRemoteName, leases, ns) {
			if deleteErr != nil {
				logger.Warn("fabricengine: origin kept an expired archive tag (non-fatal)", "tag", batch[i].Name, "error", deleteErr)
				result.Refused++
				continue
			}
			result.Deleted++
		}
	}
	logger.Info("fabricengine: origin's expired archive tags deleted", "records", recordsRoot,
		"deleted", result.Deleted, "kept", result.Kept, "refused", result.Refused)
	return result, nil
}

// dateOriginArchiveTags dates each of origin's archive tags by its commit's committer time, in name order.
// It fetches the commits repo lacks by their SHAs, in fetches of a bounded count of commits that write no ref.
// A tag whose commit its fetch failed to bring, or whose commit cannot be read, keeps a zero date.
func dateOriginArchiveTags(repo *gitrepo.Repo, onOrigin map[string]string) []fabriccore.ArchiveTagCopy {
	names := make([]string, 0, len(onOrigin))
	var missing []string
	for name, commit := range onOrigin {
		names = append(names, name)
		if !repo.SHAExists(commit) {
			missing = append(missing, commit)
		}
	}
	slices.Sort(names)
	slices.Sort(missing)
	missing = slices.Compact(missing)
	for chunk := range slices.Chunk(missing, originArchiveCommitFetchBatch) {
		// --no-tags keeps git from following origin's tags into local ones, which the fetch must never write.
		if _, err := repo.FetchWithArgs(append([]string{"--no-tags", originRemoteName}, chunk...)...); err != nil {
			logger.Warn("fabricengine: fetching the commits of origin's archive tags failed; their tags kept (non-fatal)", "commits", len(chunk), "error", err)
		}
	}
	dated := make([]fabriccore.ArchiveTagCopy, 0, len(names))
	for _, name := range names {
		tag := fabriccore.ArchiveTagCopy{Name: name, Commit: onOrigin[name]}
		if repo.SHAExists(tag.Commit) {
			logged, err := repo.Log(tag.Commit, gitrepo.LogQuery{Limit: 1})
			if err == nil && len(logged) > 0 {
				tag.Dated = logged[0].Committed
			} else {
				logger.Warn("fabricengine: an archive tag's commit cannot be read; the tag kept (non-fatal)", "tag", name, "error", err)
			}
		}
		dated = append(dated, tag)
	}
	return dated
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
