// trim.go bounds the caches of a root: what they hold, and the trim that removes their least recently used items.
// It also holds the live trim, a trim of what a running run survives losing, which runs while runs hold slots.

package farmserve

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
)

// DefaultCacheBoundMB is the bound, in MB, on the combined size of these items of the RAM root.
// They are every language's caches, the prebuilt binaries and the log.
// They are also the hubs' tree stores, kept builds and data files.
const DefaultCacheBoundMB = 8192

// trimTargetQuarters is how many quarters of the bound a trim brings the caches down to.
const trimTargetQuarters = 3

// lowMarkPercent is the low mark, in percent of the bound, past which a live trim runs beside the runs.
const lowMarkPercent = 80

// buildCacheMarkInterval is how old a build cache file must be before Go's build cache marks a use of it.
// A use within that interval sets no newer modification time.
// So a live trim keeps every file used within that interval before a grant.
const buildCacheMarkInterval = time.Hour

// The kinds of item a trim removes.
const (
	// itemFile is a file, removed whole.
	itemFile = iota
	// itemModuleDir is a dependency a cache holds extracted, such as a Go module, a NuGet package version or a Rust crate.
	// It is removed whole, its read-only directories included.
	itemModuleDir
	// itemLog is the server's log, which stays open and is emptied in place.
	itemLog
	// itemTreeStore is a hub's tree store, removed whole.
	itemTreeStore
	// itemKeptBuild is a hub's kept build of one key, removed whole.
	itemKeptBuild
	// itemHeldParts is a dependency a cache marks as held, such as a Python package version:
	// its marker, removed first, and then the parts it lists, but those used too lately to be taken.
	itemHeldParts
	// itemPrebuilt is a prebuilt binary, which stays while a run holds it.
	itemPrebuilt
	// itemBuildFile is a file of a toolchain's build cache, removed whole.
	// A build that misses it builds that output again, so a live trim may remove it while runs go on.
	itemBuildFile
)

// cacheItem is one thing a trim may remove.
type cacheItem struct {
	path  string
	kind  int
	bytes int64
	// lastUse is the item's modification time.
	// The build cache and the prebuilt binaries mark a use by setting it.
	// A dependency is marked when it is extracted and by each grant that names it, and a tree store by each grant.
	// A data file is marked when it is kept and by each grant whose request lists it.
	lastUse time.Time
	// file names the item when it is one file, the zero id otherwise.
	file fileID
	// inUse marks a binary a live process runs, which a trim never removes.
	inUse bool
	// parts are the files removed with the item, after its path; bytes counts them.
	parts []string
	// as is the identity whose runs write the item, as which it is removed.
	as runIdentity
	// keepSince keeps the item when it turns out to have been used then or later, up to the moment of its removal.
	// The zero time removes it whatever its last use.
	keepSince time.Time
}

// chooseTrim returns the items a trim removes: the least recently used first, never one in use.
// They bring what items hold to three quarters of boundBytes or under, and free shortBytes at least.
// A zero unusedSince lets it choose any other item; otherwise it chooses only the items a live trim may remove.
// It returns none when neither asks for a removal.
func chooseTrim(items []cacheItem, boundBytes, shortBytes int64, unusedSince time.Time) []cacheItem {
	held := totalBytes(items)
	target := min(boundBytes*trimTargetQuarters/4, held-shortBytes)
	ordered := slices.Clone(items)
	slices.SortStableFunc(ordered, func(a, b cacheItem) int { return a.lastUse.Compare(b.lastUse) })
	var chosen []cacheItem
	for _, item := range ordered {
		if held <= target {
			break
		}
		if item.inUse || !unusedSince.IsZero() && !liveTrimmable(item, unusedSince) {
			continue
		}
		chosen = append(chosen, item)
		held -= item.bytes
	}
	return chosen
}

// liveTrimmable reports whether a live trim may remove item while runs hold slots:
// the log, or a build cache file or prebuilt binary no run used since unusedSince.
// A build that misses a build cache file builds it again, and a run holds the prebuilt binary it runs.
// Any other item, such as a dependency or a tree store, may be one a granted run was told the farm holds.
func liveTrimmable(item cacheItem, unusedSince time.Time) bool {
	switch item.kind {
	case itemLog:
		return true
	case itemBuildFile, itemPrebuilt:
		return item.lastUse.Before(unusedSince)
	}
	return false
}

// pressure returns how the root weighs on the next grant beside active runs that hold slots.
// It holds the grant for the root's free space under its floor, or for the caches over their bound.
// It marks a live trim due for either, and for caches past their low mark.
// It first mounts the root again at the size it is to have.
func (r *storageRoot) pressure(active int) (rootPressure, error) {
	r.fitSize()
	free, err := r.freeMB()
	if err != nil {
		return rootPressure{}, err
	}
	size, err := r.sizeMB()
	if err != nil {
		return rootPressure{}, err
	}
	facts := pressureFacts{freeMB: free, sizeMB: size, promisedMB: r.temps.promisedMB(), active: active}
	if pressure, under := floorPressure(facts); under {
		return pressure, nil
	}
	items, err := r.cacheItems(nil)
	if err != nil {
		netlog.Warn("farmserve: the caches were not measured, so no trim runs", "err", err)
		return rootPressure{}, nil
	}
	return cachePressure(pressureFacts{freeMB: free, heldMB: totalBytes(items) >> 20, boundMB: r.boundMB}), nil
}

// trim removes the caches' least recently used items until shortMB of them are gone.
// It also goes on until they hold three quarters of their bound or less.
// It never removes a binary a live process runs, nor a prebuilt binary a run holds.
// No other item takes a held binary's place, so the caches may then stay over that target.
// A removal that fails is logged.
func (r *storageRoot) trim(shortMB int64) {
	r.removeLeastRecentlyUsed(time.Time{}, shortMB)
}

// trimLive removes the least recently used of the items a running run survives losing.
// It stops once the caches hold three quarters of their bound or less and shortMB of them are gone,
// or no such item is left.
// It keeps every item a run may have used since since, the grant of the oldest run that holds slots.
// Like a trim it never removes a binary a live process runs, nor a prebuilt binary a run holds.
func (r *storageRoot) trimLive(since time.Time, shortMB int64) {
	r.removeLeastRecentlyUsed(since.Add(-buildCacheMarkInterval), shortMB)
}

// removeLeastRecentlyUsed removes the caches' least recently used items, never one in use, and logs what it freed.
// It goes on until shortMB of them are gone and they hold three quarters of their bound or less,
// or no item it may remove is left.
// A zero unusedSince lets it remove any other item; otherwise it removes only what a live trim may remove.
// A live trim keeps a build cache file used since unusedSince, up to the moment of its removal, and one it cannot stat.
func (r *storageRoot) removeLeastRecentlyUsed(unusedSince time.Time, shortMB int64) {
	items, err := r.cacheItems(runningBinaries())
	if err != nil {
		netlog.Warn("farmserve: the caches were not listed, so nothing is trimmed", "err", err)
		return
	}
	chosen := chooseTrim(items, r.boundMB<<20, shortMB<<20, unusedSince)
	for i := range chosen {
		if chosen[i].kind == itemBuildFile {
			chosen[i].keepSince = unusedSince
		}
	}
	removed, freed := r.removeItems(chosen, nil)
	netlog.Info("farmserve: trimmed the caches", "live", !unusedSince.IsZero(), "items", removed, "freed_mb", freed>>20,
		"held_mb", (totalBytes(items)-freed)>>20, "bound_mb", r.boundMB)
}

// removeItems removes chosen, items of the root, and returns how many went and the bytes they held.
// An item stays when it was used at its keepSince or later, or when a run holds it.
// oldest, unless nil, returns when the oldest run with slots was granted them, zero for none.
// What such a run may use stays too.
// A removal that fails is logged.
func (r *storageRoot) removeItems(chosen []cacheItem, oldest func() time.Time) (removed int, freed int64) {
	// Each identity's items are removed in one turn, since a turn takes a thread of its own.
	owned := map[runIdentity][]cacheItem{}
	for _, item := range chosen {
		owned[item.as] = append(owned[item.as], item)
	}
	for as, items := range owned {
		err := as.act(func() error {
			for _, item := range items {
				if bytes, gone := r.removeUnused(item, oldest); gone {
					removed++
					freed += bytes
				}
			}
			return nil
		})
		if err != nil {
			netlog.Warn("farmserve: a trim left a peer's caches as they are", "err", err)
		}
	}
	return removed, freed
}

// removeUnused removes item unless it was used at its keepSince or later.
// It reports whether the item is gone, and returns the bytes that freed.
// No grant looks up or marks an item meanwhile.
// oldest is as removeItems takes it.
func (r *storageRoot) removeUnused(item cacheItem, oldest func() time.Time) (freed int64, gone bool) {
	r.uses.Lock()
	defer r.uses.Unlock()
	if oldest != nil {
		// A run granted since the items were chosen keeps what it may use.
		if granted := oldest(); !granted.IsZero() {
			if kept := granted.Add(-buildCacheMarkInterval); kept.Before(item.keepSince) {
				item.keepSince = kept
			}
		}
	}
	if !item.keepSince.IsZero() && usedSince(item.markPath(), item.keepSince) {
		return 0, false
	}
	if item.kind == itemPrebuilt {
		// One that stays is held by a run or its store is in use.
		return item.bytes, r.jobs.RemovePrebuilt(item.path)
	}
	if err := removeItem(item); err != nil && !errors.Is(err, fs.ErrNotExist) {
		netlog.Warn("farmserve: a trim left an item behind", "path", item.path, "err", err)
		return 0, false
	}
	freed = item.bytes
	for _, part := range item.parts {
		if info, err := os.Stat(part); err == nil {
			freed -= info.Size()
		}
	}
	return freed, true
}

// markPath returns the path whose modification time is the item's last use.
func (i cacheItem) markPath() string {
	if i.kind == itemTreeStore {
		// A store that never held a tree whole has no list.
		list := filepath.Join(i.path, netdirs.FarmTreeListName)
		if _, err := os.Stat(list); err == nil {
			return list
		}
	}
	return i.path
}

// usedSince reports whether the file at path was modified at unusedSince or later, or is gone.
func usedSince(path string, unusedSince time.Time) bool {
	info, err := os.Stat(path)
	return err != nil || !info.ModTime().Before(unusedSince)
}

// cacheItems returns what the caches hold: the items of every peer's directory, and the log.
// running names the binaries live processes run, which are marked in use.
func (r *storageRoot) cacheItems(running map[fileID]bool) ([]cacheItem, error) {
	items, err := r.peerItems(running)
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(r.logPath()); err == nil {
		items = append(items, cacheItem{path: r.logPath(), kind: itemLog, bytes: info.Size(), lastUse: info.ModTime()})
	}
	return items, nil
}

// peerItems returns the items of every peer's directory.
// running names the binaries live processes run, which are marked in use.
func (r *storageRoot) peerItems(running map[fileID]bool) ([]cacheItem, error) {
	peers, err := r.peers()
	if err != nil {
		return nil, err
	}
	var items []cacheItem
	for _, p := range peers {
		held, err := p.cacheItems()
		if err != nil {
			return nil, err
		}
		items = append(items, held...)
	}
	for i := range items {
		items[i].inUse = running[items[i].file]
	}
	return items, nil
}

// cacheItems returns what the peer's directory holds that a trim may remove.
// Its items are each file of the prebuilt binaries but their hold files, and the items of every language's caches.
// They are also each hub's tree store, each kept build and each data file.
func (p *peerRoot) cacheItems() ([]cacheItem, error) {
	var items []cacheItem
	err := p.as.act(func() error {
		var err error
		items, err = p.storeItems()
		return err
	})
	if err != nil {
		return nil, err
	}
	for i := range items {
		items[i].as = p.as
	}
	trees, err := treeStoreItems(filepath.Join(p.dir, netdirs.FarmTreeStoreDirName))
	if err != nil {
		return nil, err
	}
	builds, err := buildStoreItems(filepath.Join(p.dir, netdirs.FarmBuildStoreDirName))
	if err != nil {
		return nil, err
	}
	dataFiles, err := fileItems(filepath.Join(p.dir, netdirs.FarmDataStoreDirName))
	if err != nil {
		return nil, err
	}
	return slices.Concat(items, trees, builds, dataFiles), nil
}

// storeItems returns the items of the caches the peer's runs write.
func (p *peerRoot) storeItems() ([]cacheItem, error) {
	items, err := fileItems(prebuiltStoreDir(p.stores))
	if err != nil {
		return nil, err
	}
	// A hold file goes only with its binary: removing one that a run holds would leave the binary unheld.
	items = slices.DeleteFunc(items, func(item cacheItem) bool { return p.jobs.IsPrebuiltHold(item.path) })
	for i := range items {
		items[i].kind = itemPrebuilt
	}
	for _, lang := range servedLanguages() {
		held, err := lang.cacheItems(p.stores)
		if err != nil {
			return nil, err
		}
		items = append(items, held...)
	}
	return items, nil
}

// fileItems returns an item of each regular file below dir, none for a dir that does not exist.
// A file removed during the call is left out.
func fileItems(dir string) ([]cacheItem, error) {
	return itemsBelow(dir, func(string) bool { return false })
}

// itemsBelow returns the items below dir, none for a dir that does not exist.
// Each directory below dir whose path isWhole reports true of is one item, with every file below it.
// Any other regular file is an item of its own.
// A file or a directory removed during the call is left out.
func itemsBelow(dir string, isWhole func(path string) bool) ([]cacheItem, error) {
	var items []cacheItem
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if entry.IsDir() && path != dir && isWhole(path) {
			item, err := dirItem(path, entry)
			if errors.Is(err, fs.ErrNotExist) {
				return filepath.SkipDir
			}
			if err != nil {
				return err
			}
			items = append(items, item)
			return filepath.SkipDir
		}
		item, ok, err := regularFileItem(path, entry)
		if ok {
			items = append(items, item)
		}
		return err
	})
	return items, err
}

// regularFileItem returns the item of the directory entry at path when it is a regular file.
// It reports false for any other entry, and for a file removed since its entry was read.
func regularFileItem(path string, entry fs.DirEntry) (cacheItem, bool, error) {
	if !entry.Type().IsRegular() {
		return cacheItem{}, false, nil
	}
	info, err := entry.Info()
	if errors.Is(err, fs.ErrNotExist) {
		return cacheItem{}, false, nil
	}
	if err != nil {
		return cacheItem{}, false, err
	}
	return cacheItem{path: path, kind: itemFile, bytes: info.Size(), lastUse: info.ModTime(), file: fileIDOf(info)}, true, nil
}

// dirItem returns the directory at path as one item of an extracted dependency, removed whole.
// Every file below it belongs to the item, since one missing file would break the dependency.
func dirItem(path string, entry fs.DirEntry) (cacheItem, error) {
	info, err := entry.Info()
	if err != nil {
		return cacheItem{}, err
	}
	files, err := fileItems(path)
	if err != nil {
		return cacheItem{}, err
	}
	return cacheItem{path: path, kind: itemModuleDir, bytes: totalBytes(files), lastUse: info.ModTime()}, nil
}

// ownSharedParts gives each part that several of the held items list to the one used last.
// A trim then removes such a part only with the last marker that lists it, since that marker is removed after the rest.
// It sets each item's parts to the parts it owns, and its bytes to its marker's and those parts'.
// A listed part that is missing adds no bytes.
func ownSharedParts(items []cacheItem) {
	owner := map[string]int{}
	for i, item := range items {
		for _, part := range item.parts {
			if previous, listed := owner[part]; !listed || !item.lastUse.Before(items[previous].lastUse) {
				owner[part] = i
			}
		}
	}
	for i := range items {
		listed := items[i].parts
		items[i].parts = nil
		for _, part := range listed {
			if owner[part] != i {
				continue
			}
			items[i].parts = append(items[i].parts, part)
			if info, err := os.Stat(part); err == nil {
				items[i].bytes += info.Size()
			}
		}
	}
}

// totalBytes returns what items hold together.
func totalBytes(items []cacheItem) int64 {
	var total int64
	for _, item := range items {
		total += item.bytes
	}
	return total
}

// removeItem removes item as its kind says.
// It takes no prebuilt binary, which a run may hold.
func removeItem(item cacheItem) error {
	switch item.kind {
	case itemLog:
		return os.Truncate(item.path, 0)
	case itemTreeStore:
		return os.RemoveAll(item.path)
	case itemKeptBuild, itemModuleDir:
		return removeNameFirst(item.path)
	case itemHeldParts:
		// The marker goes first, and the parts stay while it does, so no run reads the dependency as held with its parts gone.
		if err := os.Remove(item.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		var err error
		for _, part := range item.parts {
			// A part another marker lists may have been marked used since the items were listed.
			if !item.keepSince.IsZero() && usedSince(part, item.keepSince) {
				continue
			}
			if removeErr := os.Remove(part); !errors.Is(removeErr, fs.ErrNotExist) {
				err = errors.Join(err, removeErr)
			}
		}
		return err
	}
	return os.Remove(item.path)
}

// goneMark opens the name of a directory a trim is removing.
// No build key, crate, module or package version opens with a dot, so no run finds a directory of that name.
const goneMark = ".gone-"

// removeNameFirst removes the directory at path, its read-only directories included.
// The directory loses its name before any of its files, so a removal stopped midway leaves no part under path.
// What such a removal left is a directory a later call may be given.
func removeNameFirst(path string) error {
	parent, base := filepath.Split(path)
	if strings.HasPrefix(base, goneMark) {
		return removeTree(path)
	}
	gone := filepath.Join(parent, goneMark+base)
	// A directory left there by a stopped removal would refuse the rename.
	if err := removeTree(gone); err != nil {
		return err
	}
	if err := os.Rename(path, gone); err != nil {
		return err
	}
	return removeTree(gone)
}

// runningBinaries returns the executables of the live processes the server can see.
// A run's process reaches its executable through another path than the server does, so the files themselves are named.
// A process that ended, or whose link may not be followed, is left out.
func runningBinaries() map[fileID]bool {
	running := map[fileID]bool{}
	links, err := filepath.Glob("/proc/[0-9]*/exe")
	if err != nil {
		return running
	}
	for _, link := range links {
		if info, err := os.Stat(link); err == nil {
			running[fileIDOf(info)] = true
		}
	}
	delete(running, fileID{})
	return running
}
