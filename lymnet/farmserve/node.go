// node.go holds the farm's code for the npm-lock dependency kind:
// the npm package tarballs an offline install reads by digest.

package farmserve

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/links"
)

// npmLockDependencies is the dependency kind of the npm package tarballs a package-lock.json names.
// Its directory under the farm's dependency root is a shared npm cache that holds a content directory alone.
// There a tarball lies under its SHA-512, where npm's cache reads it by the integrity a lock names.
// Each run gets its own npm cache whose content directory links to the shared one.
// npm's index, temporary and npx files so stay in the run, and the shared tarballs are only read.
type npmLockDependencies struct{ cacheDirName }

// npmRunCacheName is the run's own npm cache, below the run's temp directory.
const npmRunCacheName = "npm-cache"

// npmCacheSetting is the environment entry that names npm's cache directory.
const npmCacheSetting = "npm_config_cache"

// settings implements serverDependencies: none,
// since npm's cache is the run's own and the settings get no run's temp directory.
func (npmLockDependencies) settings(string) []string {
	return nil
}

// cacheItems implements serverDependencies: each tarball is one item, its last use its modification time.
func (d npmLockDependencies) cacheItems(root string) ([]cacheItem, error) {
	return fileItems(d.cache(root))
}

// markUsed implements usageMarker: it sets the modification time of each tarball among files to now.
// A failure is only logged.
func (npmLockDependencies) markUsed(cache string, files []string) {
	paths := make([]string, len(files))
	for i, file := range files {
		paths[i] = filepath.Join(cache, filepath.FromSlash(file))
	}
	markPathsUsed(paths)
}

// prepareRun implements runPreparer.
// It makes the run's own npm cache below temp, with a content directory that links to the shared cache's.
// It returns the entry that names that cache to npm.
func (npmLockDependencies) prepareRun(temp, cache string, _ []farmwire.Dependency) ([]string, error) {
	runCache := filepath.Join(temp, npmRunCacheName)
	link := filepath.Join(runCache, filepath.FromSlash(farmlang.NPMContentDir))
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		return nil, fmt.Errorf("create the run's npm cache: %w", err)
	}
	if err := links.Create(link, filepath.Join(cache, filepath.FromSlash(farmlang.NPMContentDir))); err != nil {
		return nil, fmt.Errorf("link the run's npm cache to the farm's tarballs: %w", err)
	}
	return []string{npmCacheSetting + "=" + runCache}, nil
}
