// python.go holds the farm's code for the uv-python toolchain kind and the uv-lock dependency kind:
// a uv-managed CPython, and the wheel root an offline install finds its wheels in.

package farmserve

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// uvPythonToolchain is a uv-managed CPython install, with the caller's uv in its bin directory.
type uvPythonToolchain struct{}

// cacheDirNames implements serverToolchain: uv's cache lies in each run's temporary directory, so none is shared.
func (uvPythonToolchain) cacheDirNames() []string {
	return nil
}

// homeDirs implements serverToolchain: none.
func (uvPythonToolchain) homeDirs() []string {
	return nil
}

// settings implements serverToolchain: none, since the python row's run settings state each of uv's settings.
func (uvPythonToolchain) settings(string, string, string) []string {
	return nil
}

// crashReportPattern implements serverToolchain: none.
func (uvPythonToolchain) crashReportPattern() string {
	return ""
}

// cacheItems implements serverToolchain: none.
func (uvPythonToolchain) cacheItems(string) ([]cacheItem, error) {
	return nil, nil
}

// uvLockDependencies is the dependency kind of the Python packages a uv.lock names, kept as wheels in the RAM root.
type uvLockDependencies struct{}

// cacheDirNames implements serverDependencies: the wheel root.
func (uvLockDependencies) cacheDirNames() []string {
	return []string{lymdirs.FarmPythonWheelsDirName}
}

// cache implements serverDependencies: the wheel root.
func (uvLockDependencies) cache(root string) string {
	return filepath.Join(root, lymdirs.FarmPythonWheelsDirName)
}

// cachePath implements serverDependencies: a file lies in the wheel root as the caller names it.
func (uvLockDependencies) cachePath(name string) string {
	return name
}

// settings implements serverDependencies: none, since the python row's run settings name the wheel directory.
func (uvLockDependencies) settings(string) []string {
	return nil
}

// cacheItems implements serverDependencies.
// A package version's marker and the wheels it lists are one item.
// Its last use is the latest run that named the package, which markUsed records in the marker's modification time.
// A wheel that markers of several CPythons list belongs to the one used last.
// A trim removes the marker first, so a run never reads a package as held while its wheels go.
// Any other file, such as a wheel no marker lists, is one item.
func (d uvLockDependencies) cacheItems(root string) ([]cacheItem, error) {
	dir := d.cache(root)
	files, err := fileItems(dir)
	if err != nil {
		return nil, err
	}
	layout := farmwire.LayoutOf(langtable.DependenciesUVLock)
	var items, held, others []cacheItem
	listed := map[string]bool{}
	for _, file := range files {
		relative, err := filepath.Rel(dir, file.path)
		if err != nil {
			return nil, err
		}
		if !layout.IsHeldMarker(filepath.ToSlash(relative)) {
			others = append(others, file)
			continue
		}
		item, err := heldWheelsItem(dir, file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, wheel := range item.parts {
			listed[wheel] = true
		}
		held = append(held, item)
	}
	ownSharedWheels(held)
	items = append(items, held...)
	for _, file := range others {
		if !listed[file.path] {
			items = append(items, file)
		}
	}
	return items, nil
}

// markUsed implements usageMarker: it sets the modification time of each marker among files to now.
// A grant calls it while its run holds slots, so no trim runs meanwhile.
// A marker that cannot be touched keeps its time, and the package is then evicted as if used no later.
func (uvLockDependencies) markUsed(cache string, files []string) {
	layout := farmwire.LayoutOf(langtable.DependenciesUVLock)
	now := time.Now()
	for _, file := range files {
		if !layout.IsHeldMarker(file) {
			continue
		}
		if err := os.Chtimes(filepath.Join(cache, filepath.FromSlash(file)), now, now); err != nil {
			logger.Warn("farmserve: a held Python package's last use was not recorded", "marker", file, "err", err)
		}
	}
}

// ownSharedWheels gives each wheel that several of the held-wheels items list to the one used last.
// A pure-Python wheel fits every CPython, so the markers of two CPythons list one file.
// A trim then removes such a wheel only with the last marker that lists it, since that marker is removed after the rest.
// It sets each item's parts to the wheels it owns, and its bytes to its marker's and those wheels'.
// A listed wheel that is missing adds no bytes.
func ownSharedWheels(items []cacheItem) {
	owner := map[string]int{}
	for i, item := range items {
		for _, wheel := range item.parts {
			if previous, listed := owner[wheel]; !listed || !item.lastUse.Before(items[previous].lastUse) {
				owner[wheel] = i
			}
		}
	}
	for i := range items {
		listed := items[i].parts
		items[i].parts = nil
		for _, wheel := range listed {
			if owner[wheel] != i {
				continue
			}
			items[i].parts = append(items[i].parts, wheel)
			if info, err := os.Stat(wheel); err == nil {
				items[i].bytes += info.Size()
			}
		}
	}
}

// heldWheelsItem returns the item of marker, a marker file below the wheel root dir: the marker with the wheels it lists.
// The item's bytes are the marker's alone.
func heldWheelsItem(dir string, marker cacheItem) (cacheItem, error) {
	listing, err := os.ReadFile(marker.path)
	if err != nil {
		return cacheItem{}, err
	}
	item := cacheItem{path: marker.path, kind: itemHeldWheels, bytes: marker.bytes, lastUse: marker.lastUse}
	for line := range strings.Lines(string(listing)) {
		name, ok := farmwire.WheelFile(strings.TrimSpace(line))
		if !ok {
			continue
		}
		item.parts = append(item.parts, filepath.Join(dir, filepath.FromSlash(name)))
	}
	return item, nil
}
