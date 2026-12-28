// golang.go holds the farm's code for the go-env toolchain kind and the go-sum dependency kind:
// the build cache, the module cache and the settings that point a run at them.

package farmserve

import (
	"path"
	"path/filepath"
	"strings"

	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/netdirs"
)

// goEnvToolchain is the Go toolchain `go env` describes, with its build cache among a peer's caches.
type goEnvToolchain struct{ bareToolchain }

// cacheDirNames implements serverToolchain: the build cache.
func (goEnvToolchain) cacheDirNames() []string {
	return []string{netdirs.FarmGoCacheDirName}
}

// settings implements serverToolchain.
// The build cache sits among the peer's caches at root, so that peer's runs of trees at different paths share it.
func (goEnvToolchain) settings(_, root, _ string) []string {
	return []string{"GOCACHE=" + filepath.Join(root, netdirs.FarmGoCacheDirName)}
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
type goSumDependencies struct{ cacheDirName }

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

// cacheItems implements serverDependencies.
// A module the cache holds extracted is one item.
// It lies in a directory outside the download directory whose name holds `@`.
// Any other file, each file of the download directory included, is one item.
func (g goSumDependencies) cacheItems(root string) ([]cacheItem, error) {
	dir := g.cache(root)
	downloads := filepath.Join(dir, filepath.FromSlash(farmlang.ModuleDownloadDir))
	return itemsBelow(dir, func(path string) bool {
		belowDownloads := path == downloads || strings.HasPrefix(path, downloads+string(filepath.Separator))
		return strings.Contains(filepath.Base(path), "@") && !belowDownloads
	})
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
