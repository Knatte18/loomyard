// golang.go holds the farm's code for the go-env toolchain kind and the go-sum dependency kind:
// the build cache, the module cache and the settings that point a run at them.

package farmserve

import (
	"errors"
	"io/fs"
	"path"
	"path/filepath"
	"strings"

	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/netdirs"
)

// goEnvToolchain is the Go toolchain `go env` describes, with its build cache among a peer's caches.
type goEnvToolchain struct{}

// cacheDirNames implements serverToolchain: the build cache.
func (goEnvToolchain) cacheDirNames() []string {
	return []string{netdirs.FarmGoCacheDirName}
}

// homeDirs implements serverToolchain: none.
func (goEnvToolchain) homeDirs() []string {
	return nil
}

// settings implements serverToolchain.
// The build cache sits among the peer's caches at root, so that peer's runs of trees at different paths share it.
func (goEnvToolchain) settings(_, root, _ string) []string {
	return []string{"GOCACHE=" + filepath.Join(root, netdirs.FarmGoCacheDirName)}
}

// crashReportPattern implements serverToolchain: none.
func (goEnvToolchain) crashReportPattern() string {
	return ""
}

// cacheItems implements serverToolchain: each file of the build cache, a build file.
func (goEnvToolchain) cacheItems(root string) ([]cacheItem, error) {
	items, err := fileItems(filepath.Join(root, netdirs.FarmGoCacheDirName))
	for i := range items {
		items[i].kind = itemBuildFile
	}
	return items, err
}

// goSumDependencies is the dependency kind of Go modules, kept in a module cache among a peer's caches.
type goSumDependencies struct{}

// cacheDirNames implements serverDependencies: the module cache.
func (goSumDependencies) cacheDirNames() []string {
	return []string{netdirs.FarmGoModCacheDirName}
}

// cache implements serverDependencies: the module cache.
func (goSumDependencies) cache(root string) string {
	return filepath.Join(root, netdirs.FarmGoModCacheDirName)
}

// cachePath implements serverDependencies: a module file lies in the module cache's download directory.
func (goSumDependencies) cachePath(name string) string {
	return path.Join(farmlang.ModuleDownloadDir, name)
}

// settings implements serverDependencies.
// Modules come from the module cache alone, served as a file proxy.
func (g goSumDependencies) settings(root string) []string {
	moduleCache := g.cache(root)
	return []string{
		"GOMODCACHE=" + moduleCache,
		"GOPROXY=file://" + filepath.Join(moduleCache, filepath.FromSlash(farmlang.ModuleDownloadDir)),
	}
}

// cacheItems implements serverDependencies: the module cache's items.
func (g goSumDependencies) cacheItems(root string) ([]cacheItem, error) {
	return moduleCacheItems(g.cache(root))
}

// markUsed implements usageMarker.
// It marks each file that travels to a farm of the version each of files belongs to, and the module extracted.
// A failure to record a use is only logged.
func (goSumDependencies) markUsed(cache string, files []string) {
	marked := map[string]bool{}
	for _, file := range files {
		// A file is `<module>/@v/<version>.<suffix>`, and the extracted module is `<module>@<version>`.
		stem := strings.TrimSuffix(file, path.Ext(file))
		if marked[stem] {
			continue
		}
		marked[stem] = true
		module, version, _ := strings.Cut(stem, "/@v/")
		var paths []string
		for _, suffix := range farmlang.ModuleFileSuffixes() {
			paths = append(paths, filepath.Join(cache, filepath.FromSlash(path.Join(farmlang.ModuleDownloadDir, stem+suffix))))
		}
		markPathsUsed(append(paths, filepath.Join(cache, filepath.FromSlash(module+"@"+version))))
	}
}

// moduleCacheItems returns the items of the module cache at dir:
// a module it holds extracted is one item.
// It lies in a directory outside the download directory whose name holds `@`.
// Any other file, each file of the download directory included, is one item.
// Each file of an extracted module is read together with it, since one missing file would break the module.
func moduleCacheItems(dir string) ([]cacheItem, error) {
	var items []cacheItem
	downloads := filepath.Join(dir, filepath.FromSlash(farmlang.ModuleDownloadDir))
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		belowDownloads := path == downloads || strings.HasPrefix(path, downloads+string(filepath.Separator))
		if entry.IsDir() && path != dir && strings.Contains(entry.Name(), "@") && !belowDownloads {
			item, err := dirItem(path, entry)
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
