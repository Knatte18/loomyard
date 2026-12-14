// trim.go bounds the caches of the RAM root: what they hold, and the trim that removes their least recently used items.

package farmserve

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// DefaultCacheBoundMB is the bound, in MB, on the combined size of these items.
// They are every language's caches, the prebuilt binaries, the hubs' tree stores and kept builds, and the log.
const DefaultCacheBoundMB = 8192

// trimTargetQuarters is how many quarters of the bound a trim brings the caches down to.
const trimTargetQuarters = 3

// The kinds of item a trim removes.
const (
	// itemFile is a file, removed whole.
	itemFile = iota
	// itemModuleDir is a dependency a cache holds extracted, such as a Go module, a NuGet package version or a Rust crate.
	// It is removed whole once its read-only directories are opened.
	itemModuleDir
	// itemLog is the server's log, which stays open and is emptied in place.
	itemLog
	// itemTreeStore is a hub's tree store, removed whole.
	itemTreeStore
	// itemKeptBuild is a hub's kept build of one key, removed whole.
	itemKeptBuild
	// itemHeldParts is a dependency a cache marks as held: its marker, removed first, and then the parts it lists.
	// A dependency kind that keeps such a marker fills it, as uv-lock does for a Python package version.
	itemHeldParts
	// itemPrebuilt is a prebuilt binary, which stays while a run holds it.
	itemPrebuilt
)

// errItemHeld is the removal of an item that stays because a run holds it or its store is in use.
var errItemHeld = errors.New("the item is held")

// cacheItem is one thing a trim may remove.
type cacheItem struct {
	path  string
	kind  int
	bytes int64
	// lastUse is the item's modification time.
	// The build cache and the prebuilt binaries mark a use by setting it.
	// An extracted dependency is marked when extracted, and a dependency kind that records each use marks it on use.
	lastUse time.Time
	// inUse marks a binary a live process runs, which a trim never removes.
	inUse bool
	// parts are the files removed with the item, after its path; bytes counts them.
	parts []string
}

// chooseTrim returns the items a trim removes to bring what items hold to three quarters of boundBytes or under:
// the least recently used first, never one in use.
// It returns none when they already hold no more than that.
func chooseTrim(items []cacheItem, boundBytes int64) []cacheItem {
	target := boundBytes * trimTargetQuarters / 4
	var held int64
	for _, item := range items {
		held += item.bytes
	}
	ordered := slices.Clone(items)
	slices.SortStableFunc(ordered, func(a, b cacheItem) int { return a.lastUse.Compare(b.lastUse) })
	var chosen []cacheItem
	for _, item := range ordered {
		if held <= target {
			break
		}
		if item.inUse {
			continue
		}
		chosen = append(chosen, item)
		held -= item.bytes
	}
	return chosen
}

// pressure returns why the caches must be trimmed before the next grant, "" when they need not be:
// the root's free space under its floor, or the caches over their bound.
// It returns an error when the root's free space cannot be read.
func (r *ramRoot) pressure() (string, error) {
	free, err := r.freeMB()
	if err != nil {
		return "", err
	}
	if free < minFreeMB {
		return fmt.Sprintf("the RAM root has %d MB free, under its floor of %d MB", free, minFreeMB), nil
	}
	items, err := r.cacheItems(nil)
	if err != nil {
		logger.Warn("farmserve: the caches were not measured, so no trim runs", "err", err)
		return "", nil
	}
	if held := totalBytes(items) >> 20; held > r.boundMB {
		return fmt.Sprintf("the caches hold %d MB, over their bound of %d MB", held, r.boundMB), nil
	}
	return "", nil
}

// trim removes the caches' least recently used items until they hold three quarters of their bound or less.
// It never removes a binary a live process runs, nor a prebuilt binary a run holds.
// No other item takes a held binary's place, so the caches may then stay over that target.
// A removal that fails is logged.
func (r *ramRoot) trim() {
	items, err := r.cacheItems(runningBinaries())
	if err != nil {
		logger.Warn("farmserve: the caches were not listed, so nothing is trimmed", "err", err)
		return
	}
	chosen := chooseTrim(items, r.boundMB<<20)
	var freed int64
	removed := 0
	for _, item := range chosen {
		err := removeItem(item)
		if errors.Is(err, errItemHeld) {
			continue
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			logger.Warn("farmserve: a trim left an item behind", "path", item.path, "err", err)
			continue
		}
		removed++
		freed += item.bytes
	}
	logger.Info("farmserve: trimmed the caches", "items", removed, "freed_mb", freed>>20,
		"held_mb", (totalBytes(items)-freed)>>20, "bound_mb", r.boundMB)
}

// cacheItems returns what the caches hold.
// Its items are each file of the prebuilt binaries but their hold files.
// They are also the items of every language's caches and each hub's tree store.
// They are also each kept build and the log.
// running names the binaries live processes run, which are marked in use.
func (r *ramRoot) cacheItems(running map[string]bool) ([]cacheItem, error) {
	items, err := fileItems(filepath.Join(r.dir, lymdirs.FarmPrebuiltDirName))
	if err != nil {
		return nil, err
	}
	// A hold file goes only with its binary: removing one that a run holds would leave the binary unheld.
	items = slices.DeleteFunc(items, func(item cacheItem) bool { return strings.HasSuffix(item.path, gaterun.PrebuiltHoldSuffix) })
	for i := range items {
		items[i].kind = itemPrebuilt
	}
	for _, lang := range servedLanguages() {
		held, err := lang.cacheItems(r.dir)
		if err != nil {
			return nil, err
		}
		items = append(items, held...)
	}
	stores, err := treeStoreItems(filepath.Join(r.dir, lymdirs.FarmTreeStoreDirName))
	if err != nil {
		return nil, err
	}
	items = append(items, stores...)
	builds, err := buildStoreItems(filepath.Join(r.dir, lymdirs.FarmBuildStoreDirName))
	if err != nil {
		return nil, err
	}
	items = append(items, builds...)
	if info, err := os.Stat(filepath.Join(r.dir, lymdirs.FarmLogName)); err == nil {
		items = append(items, cacheItem{
			path: filepath.Join(r.dir, lymdirs.FarmLogName), kind: itemLog, bytes: info.Size(), lastUse: info.ModTime(),
		})
	}
	for i := range items {
		items[i].inUse = running[items[i].path]
	}
	return items, nil
}

// fileItems returns an item of each regular file below dir, none for a dir that does not exist.
// A file removed while the walk runs is left out.
func fileItems(dir string) ([]cacheItem, error) {
	var items []cacheItem
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		item, ok, err := regularFileItem(path, entry)
		if ok {
			items = append(items, item)
		}
		return err
	})
	return items, err
}

// regularFileItem returns the item of the walked entry at path when it is a regular file.
// It reports false for any other entry, and for a file removed while the walk runs.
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
	return cacheItem{path: path, kind: itemFile, bytes: info.Size(), lastUse: info.ModTime()}, true, nil
}

// dirItem returns the walked directory at path as one item of an extracted dependency, removed whole.
// Each file below it is read together with it, since one missing file would break the dependency.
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
func removeItem(item cacheItem) error {
	switch item.kind {
	case itemLog:
		return os.Truncate(item.path, 0)
	case itemPrebuilt:
		if !gaterun.RemoveUnheldPrebuilt(item.path) {
			return errItemHeld
		}
		return nil
	case itemTreeStore, itemKeptBuild:
		return os.RemoveAll(item.path)
	case itemModuleDir:
		// Go extracts a module read-only, and a directory must be writable for its entries to be removed.
		// A NuGet package version may hold read-only directories too.
		_ = filepath.WalkDir(item.path, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && entry.IsDir() {
				_ = os.Chmod(path, 0o755)
			}
			return nil
		})
		return os.RemoveAll(item.path)
	case itemHeldParts:
		// The marker goes first, and the parts stay while it does, so no run reads the dependency as held with its parts gone.
		if err := os.Remove(item.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		var err error
		for _, part := range item.parts {
			if removeErr := os.Remove(part); !errors.Is(removeErr, fs.ErrNotExist) {
				err = errors.Join(err, removeErr)
			}
		}
		return err
	}
	return os.Remove(item.path)
}

// runningBinaries returns the executables of the live processes the server can see, as their links in /proc name them.
// A process that ended, or whose link may not be read, is left out.
func runningBinaries() map[string]bool {
	running := map[string]bool{}
	links, err := filepath.Glob("/proc/[0-9]*/exe")
	if err != nil {
		return running
	}
	for _, link := range links {
		if target, err := os.Readlink(link); err == nil {
			running[target] = true
		}
	}
	return running
}
