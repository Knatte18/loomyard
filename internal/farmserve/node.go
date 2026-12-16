// node.go holds the farm's code for the node-dist toolchain kind and the npm-lock dependency kind:
// an official Node.js Linux distribution, and the npm package tarballs an offline install reads by digest.

package farmserve

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// nodeDistToolchain is an official Node.js Linux distribution, kept with node and npm alone.
// Its farm block's program_path finds its node, and its version_pattern names the versions a farm keeps.
// It keeps no cache and no home directory of its own.
type nodeDistToolchain struct{}

// cacheDirNames implements serverToolchain: none.
func (nodeDistToolchain) cacheDirNames() []string {
	return nil
}

// homeDirs implements serverToolchain: none.
func (nodeDistToolchain) homeDirs() []string {
	return nil
}

// settings implements serverToolchain: none.
func (nodeDistToolchain) settings(string, string, string) []string {
	return nil
}

// crashReportPattern implements serverToolchain: none.
func (nodeDistToolchain) crashReportPattern() string {
	return ""
}

// cacheItems implements serverToolchain: none.
func (nodeDistToolchain) cacheItems(string) ([]cacheItem, error) {
	return nil, nil
}

// npmLockDependencies is the dependency kind of the npm package tarballs a package-lock.json names.
// Its directory under the farm's dependency root is a shared npm cache that holds a content directory alone.
// There a tarball lies under its SHA-512, where npm's cache reads it by the integrity a lock names.
// Each run gets its own npm cache whose content directory links to the shared one.
// npm's index, temporary and npx files so stay in the run, and the shared tarballs are only read.
type npmLockDependencies struct{}

// npmLockDirName is the shared npm cache's path below a peer's caches.
var npmLockDirName = filepath.Join(lymdirs.FarmDependencyRootName, langtable.DependenciesNPMLock.String())

// npmRunCacheName is the run's own npm cache, below the run's temp directory.
const npmRunCacheName = "npm-cache"

// npmCacheSetting is the environment entry that names npm's cache directory.
const npmCacheSetting = "npm_config_cache"

// cacheDirNames implements serverDependencies: the shared npm cache.
func (npmLockDependencies) cacheDirNames() []string {
	return []string{npmLockDirName}
}

// cache implements serverDependencies: the shared npm cache.
func (npmLockDependencies) cache(root string) string {
	return filepath.Join(root, npmLockDirName)
}

// cachePath implements serverDependencies: a tarball lies in the shared npm cache as the caller names it.
func (npmLockDependencies) cachePath(name string) string {
	return name
}

// settings implements serverDependencies: none.
// npm's cache is the run's own, which prepareRun makes and names, since the settings get no run's temp directory.
func (npmLockDependencies) settings(string) []string {
	return nil
}

// cacheItems implements serverDependencies: each tarball is one item, its last use its modification time.
func (d npmLockDependencies) cacheItems(root string) ([]cacheItem, error) {
	return fileItems(d.cache(root))
}

// markUsed implements usageMarker: it sets the modification time of each tarball among files to now.
// A grant calls it while its run holds slots, so no trim runs meanwhile.
// A tarball that cannot be touched keeps its time, and is then evicted as if used no later.
func (npmLockDependencies) markUsed(cache string, files []string) {
	now := time.Now()
	for _, file := range files {
		if err := os.Chtimes(filepath.Join(cache, filepath.FromSlash(file)), now, now); err != nil {
			logger.Warn("farmserve: a held npm tarball's last use was not recorded", "tarball", file, "err", err)
		}
	}
}

// prepareRun implements runPreparer.
// It makes the run's own npm cache below temp, with a content directory that links to the shared cache's.
// It returns the entry that names that cache to npm.
func (npmLockDependencies) prepareRun(temp, cache string, _ []farmwire.Dependency) ([]string, error) {
	runCache := filepath.Join(temp, npmRunCacheName)
	link := filepath.Join(runCache, filepath.FromSlash(farmwire.NPMContentDir))
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		return nil, fmt.Errorf("create the run's npm cache: %w", err)
	}
	if err := fslink.CreateDirLink(link, filepath.Join(cache, filepath.FromSlash(farmwire.NPMContentDir))); err != nil {
		return nil, fmt.Errorf("link the run's npm cache to the farm's tarballs: %w", err)
	}
	return []string{npmCacheSetting + "=" + runCache}, nil
}
