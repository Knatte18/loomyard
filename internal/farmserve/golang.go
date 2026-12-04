// golang.go is the Go language of the farm: its distributions, its build and module caches and its run settings.

package farmserve

import (
	"errors"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// goVersionPattern is the form of a Go version the server keeps a distribution of.
// It matches a release as `go env GOVERSION` prints it.
var goVersionPattern = regexp.MustCompile(`^go[0-9]+(\.[0-9]+){0,2}((rc|beta)[0-9]+)?$`)

// runGoFlags are appended to the GOFLAGS of every build and command of a Go run.
// They keep module mode read-only, so no run rewrites its tree's go.mod or go.sum.
var runGoFlags = []string{"-mod=readonly"}

// validGoVersion reports whether version is a Go release the server keeps a distribution of.
func validGoVersion(version string) bool {
	return goVersionPattern.MatchString(version)
}

// goLanguage is the Go language of the farm.
type goLanguage struct{}

// validVersion implements language.
func (goLanguage) validVersion(version string) bool {
	return validGoVersion(version)
}

// binaryIn implements language: the go binary at bin/go.
func (goLanguage) binaryIn(root string) string {
	return filepath.Join(root, "bin", farmwire.LanguageGo.Program())
}

// prebuilds implements language: a Go run builds its program under test with go.
func (goLanguage) prebuilds() bool {
	return true
}

// pathProgram implements language.
func (goLanguage) pathProgram() string {
	return farmwire.LanguageGo.Program()
}

// cacheDirNames implements language: the build cache and the module cache.
func (goLanguage) cacheDirNames() []string {
	return []string{lymdirs.FarmGoCacheDirName, lymdirs.FarmGoModCacheDirName}
}

// dependencyCache implements language: the module cache.
func (goLanguage) dependencyCache(root string) string {
	return filepath.Join(root, lymdirs.FarmGoModCacheDirName)
}

// cachePath implements language: a module file lies in the module cache's download directory.
func (goLanguage) cachePath(name string) string {
	return path.Join(farmwire.ModuleDownloadDir, name)
}

// runSettings implements language.
// The Go caches sit in the RAM root, so runs of trees at different paths share them.
// Modules come from the module cache alone, served as a file proxy, with no checksum database and no other toolchain.
// GOTMPDIR stays unset: `t.TempDir` prefers it over TMPDIR,
// so a test that points TMPDIR elsewhere would find its temp directories outside it, unlike on a local run.
// The go command's own temp files follow TMPDIR, which names the run's temp directory.
func (g goLanguage) runSettings(_, _, root, _ string) []string {
	moduleCache := g.dependencyCache(root)
	return []string{
		// No go env file, of the caller's or of this machine, sets a Go setting.
		"GOENV=off",
		"GOCACHE=" + filepath.Join(root, lymdirs.FarmGoCacheDirName),
		"GOMODCACHE=" + moduleCache,
		"GOPROXY=file://" + filepath.Join(moduleCache, filepath.FromSlash(farmwire.ModuleDownloadDir)),
		"GOSUMDB=off",
		"GOTOOLCHAIN=local",
		"GOTELEMETRY=off",
	}
}

// goFlags implements language.
func (goLanguage) goFlags() []string {
	return runGoFlags
}

// systemPackages implements language: a Go toolchain loads no library a farm distribution lacks.
func (goLanguage) systemPackages() []string {
	return nil
}

// cacheItems implements language: each file of the build cache, and the module cache's items.
func (g goLanguage) cacheItems(root string) ([]cacheItem, error) {
	items, err := fileItems(filepath.Join(root, lymdirs.FarmGoCacheDirName))
	if err != nil {
		return nil, err
	}
	modules, err := moduleCacheItems(g.dependencyCache(root))
	if err != nil {
		return nil, err
	}
	return append(items, modules...), nil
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
