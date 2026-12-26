// python.go holds the farm's code for the uv-python toolchain kind and the uv-lock dependency kind:
// a uv-managed CPython, and the wheel root an offline install finds its wheels in.

package farmserve

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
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

// settings implements serverToolchain: none.
// Each of uv's settings is stated outside the toolchain.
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

// uvLockDependencies is the dependency kind of the Python packages a uv.lock names, kept as wheels among a peer's caches.
// Its wheel root is the kind's own directory under the farm's dependency root.
type uvLockDependencies struct{}

// uvLockDirName is the wheel root's path below a peer's caches.
var uvLockDirName = filepath.Join(netdirs.FarmDependencyRootName, string(farmlang.DependenciesUVLock))

// cacheDirNames implements serverDependencies: the wheel root.
func (uvLockDependencies) cacheDirNames() []string {
	return []string{uvLockDirName}
}

// cache implements serverDependencies: the wheel root.
func (uvLockDependencies) cache(root string) string {
	return filepath.Join(root, uvLockDirName)
}

// cachePath implements serverDependencies: a file lies in the wheel root as the caller names it.
func (uvLockDependencies) cachePath(name string) string {
	return name
}

// settings implements serverDependencies.
// The wheel root's wheel directory is uv's find-links directory, so an offline install takes its wheels from there alone.
func (d uvLockDependencies) settings(root string) []string {
	return []string{"UV_FIND_LINKS=" + filepath.Join(d.cache(root), farmlang.WheelDir)}
}

// cacheItems implements serverDependencies.
// A package version's marker and the wheels it lists are one held item.
// Its last use is the latest run that named the package, which the marker's modification time records.
// A wheel that markers of several CPythons list belongs to the one used last.
// The marker goes before its wheels when the item is removed,
// so a run never reads a package as held while its wheels go.
// Any other file, such as a wheel no marker lists, is one item.
func (d uvLockDependencies) cacheItems(root string) ([]cacheItem, error) {
	dir := d.cache(root)
	files, err := fileItems(dir)
	if err != nil {
		return nil, err
	}
	layout := farmlang.LayoutOf(farmlang.DependenciesUVLock)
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
	ownSharedParts(held)
	items = append(items, held...)
	for _, file := range others {
		if !listed[file.path] {
			items = append(items, file)
		}
	}
	return items, nil
}

// markUsed implements usageMarker: it sets the modification time of each marker among files to now.
// It sets that of each wheel such a marker lists too.
// A failure is only logged.
func (uvLockDependencies) markUsed(cache string, files []string) {
	layout := farmlang.LayoutOf(farmlang.DependenciesUVLock)
	var paths []string
	for _, file := range files {
		if !layout.IsHeldMarker(file) {
			continue
		}
		marker := filepath.Join(cache, filepath.FromSlash(file))
		item, err := heldWheelsItem(cache, cacheItem{path: marker})
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			netlog.Warn("farmserve: the wheels of a held Python package were not read", "marker", file, "err", err)
		}
		paths = append(append(paths, marker), item.parts...)
	}
	markPathsUsed(paths)
}

// heldWheelsItem returns the held item of marker, a marker file below the wheel root dir.
// Its parts are the wheels the marker lists,
// and its bytes are the marker's alone.
// A pure-Python wheel fits every CPython, so the markers of two CPythons may list one wheel.
func heldWheelsItem(dir string, marker cacheItem) (cacheItem, error) {
	listing, err := os.ReadFile(marker.path)
	if err != nil {
		return cacheItem{}, err
	}
	item := cacheItem{path: marker.path, kind: itemHeldParts, bytes: marker.bytes, lastUse: marker.lastUse}
	for line := range strings.Lines(string(listing)) {
		name, ok := farmlang.WheelFile(strings.TrimSpace(line))
		if !ok {
			continue
		}
		item.parts = append(item.parts, filepath.Join(dir, filepath.FromSlash(name)))
	}
	return item, nil
}
