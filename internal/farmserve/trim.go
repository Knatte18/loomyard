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

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// DefaultCacheBoundMB is the bound, in MB, on the combined size of these items.
// They are the Go caches, the prebuilt binaries, the hubs' tree stores and the log.
const DefaultCacheBoundMB = 8192

// trimTargetQuarters is how many quarters of the bound a trim brings the caches down to.
const trimTargetQuarters = 3

// The kinds of item a trim removes.
const (
	// itemFile is a file, removed whole.
	itemFile = iota
	// itemModuleDir is a module the module cache holds extracted, removed whole once its read-only directories are opened.
	itemModuleDir
	// itemLog is the server's log, which stays open and is emptied in place.
	itemLog
	// itemTreeStore is a hub's tree store, removed whole.
	itemTreeStore
)

// cacheItem is one thing a trim may remove.
type cacheItem struct {
	path  string
	kind  int
	bytes int64
	// lastUse is the item's modification time.
	// The build cache and the prebuilt binaries mark a use by setting it; an extracted module is marked when extracted.
	lastUse time.Time
	// inUse marks a binary a live process runs, which a trim never removes.
	inUse bool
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
// It never removes a binary a live process runs.
// A removal that fails is logged.
func (r *ramRoot) trim() {
	items, err := r.cacheItems(runningBinaries())
	if err != nil {
		logger.Warn("farmserve: the caches were not listed, so nothing is trimmed", "err", err)
		return
	}
	chosen := chooseTrim(items, r.boundMB<<20)
	var freed int64
	for _, item := range chosen {
		if err := removeItem(item); err != nil && !errors.Is(err, fs.ErrNotExist) {
			logger.Warn("farmserve: a trim left an item behind", "path", item.path, "err", err)
			continue
		}
		freed += item.bytes
	}
	logger.Info("farmserve: trimmed the caches", "items", len(chosen), "freed_mb", freed>>20,
		"held_mb", (totalBytes(items)-freed)>>20, "bound_mb", r.boundMB)
}

// cacheItems returns what the caches hold.
// Its items are each file of the Go build cache, of the prebuilt binaries and of the module cache's downloads.
// They also include each module the module cache holds extracted, each hub's tree store, and the log.
// running names the binaries live processes run, which are marked in use.
func (r *ramRoot) cacheItems(running map[string]bool) ([]cacheItem, error) {
	var items []cacheItem
	for _, name := range []string{lymdirs.FarmGoCacheDirName, lymdirs.FarmPrebuiltDirName} {
		files, err := fileItems(filepath.Join(r.dir, name))
		if err != nil {
			return nil, err
		}
		items = append(items, files...)
	}
	modules, err := moduleCacheItems(filepath.Join(r.dir, lymdirs.FarmGoModCacheDirName))
	if err != nil {
		return nil, err
	}
	items = append(items, modules...)
	stores, err := treeStoreItems(filepath.Join(r.dir, lymdirs.FarmTreeStoreDirName))
	if err != nil {
		return nil, err
	}
	items = append(items, stores...)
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
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		items = append(items, cacheItem{path: path, kind: itemFile, bytes: info.Size(), lastUse: info.ModTime()})
		return nil
	})
	return items, err
}

// moduleCacheItems returns the items of the module cache at dir:
// a module it holds extracted is one item.
// It lies in a directory outside the download directory whose name holds `@`.
// Any other file, each file of the download directory included, is one item.
// Each file of an extracted module is read together with it, since one missing file would break the module.
func moduleCacheItems(dir string) ([]cacheItem, error) {
	var items []cacheItem
	downloads := filepath.Join(dir, filepath.FromSlash(farmwire.ModuleDownloadDir))
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		belowDownloads := path == downloads || strings.HasPrefix(path, downloads+string(filepath.Separator))
		if entry.IsDir() && path != dir && strings.Contains(entry.Name(), "@") && !belowDownloads {
			info, err := entry.Info()
			if err != nil {
				return err
			}
			files, err := fileItems(path)
			if err != nil {
				return err
			}
			items = append(items, cacheItem{path: path, kind: itemModuleDir, bytes: totalBytes(files), lastUse: info.ModTime()})
			return filepath.SkipDir
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		items = append(items, cacheItem{path: path, kind: itemFile, bytes: info.Size(), lastUse: info.ModTime()})
		return nil
	})
	return items, err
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
	case itemTreeStore:
		return os.RemoveAll(item.path)
	case itemModuleDir:
		// Go extracts a module read-only, and a directory must be writable for its entries to be removed.
		_ = filepath.WalkDir(item.path, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && entry.IsDir() {
				_ = os.Chmod(path, 0o755)
			}
			return nil
		})
		return os.RemoveAll(item.path)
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
