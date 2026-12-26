// dotnet.go holds the farm's code for the dotnet-sdk toolchain kind and the nuget-lock dependency kind:
// the root a .NET host needs, and the NuGet global packages folder.

package farmserve

import (
	"errors"
	"io/fs"
	"path/filepath"

	"github.com/Knatte18/lymnet/netdirs"
)

// dotnetSharedMemoryDir is the directory, by slash path under HOME, that holds a .NET runtime's named-mutex files.
// The runtime uses it when XDG_RUNTIME_DIR is unset, as in a farm run.
// It is the runtime's own layout, so a newer runtime may move it.
const dotnetSharedMemoryDir = ".dotnet/corefx/Runtime/SharedMemory/.dotnet/shm"

// dotnetSDKToolchain is a .NET SDK, whose host needs the root of its distribution.
type dotnetSDKToolchain struct{}

// cacheDirNames returns none: a .NET SDK keeps no cache of its own among a peer's caches.
func (dotnetSDKToolchain) cacheDirNames() []string {
	return nil
}

// homeDirs returns the runtime's shared-memory directory.
// Every `dotnet` command creates a named mutex, and a runtime that creates the directory itself can lose it.
// Two runtimes that start at once in a home without it race to create it.
// One's cleanup of a failed create can remove the directory the other has opened,
// and that one then fails its command with ENOENT.
func (dotnetSDKToolchain) homeDirs() []string {
	return []string{dotnetSharedMemoryDir}
}

// dotnetCrashDumpPrefix opens the name of each dump a crashed .NET runtime of a run writes in the run's temp directory.
// The runtime puts the crashed process's pid after it, and names the crash report of the dump `<dump>.crashreport.json`.
const dotnetCrashDumpPrefix = "dotnet-crash-"

// settings returns the run's DOTNET_ROOT and the settings of the runtime's crash report.
// DOTNET_ROOT is the directory of the host program the run uses.
// A host program on PATH is often a link into its distribution, whose directory is the root the host needs.
// A runtime that crashes, as on an internal CLR error, writes a JSON crash report of its threads' stacks in temp.
// It writes no dump beside it; a runtime too old for the report-only setting writes a mini dump too.
func (dotnetSDKToolchain) settings(temp, _, toolchain string) []string {
	resolved, err := filepath.EvalSymlinks(toolchain)
	if err != nil {
		resolved = toolchain
	}
	return []string{
		"DOTNET_ROOT=" + filepath.Dir(resolved),
		"DOTNET_DbgEnableMiniDump=1",
		"DOTNET_DbgMiniDumpType=1",
		"DOTNET_DbgMiniDumpName=" + filepath.Join(temp, dotnetCrashDumpPrefix+"%p"),
		"DOTNET_EnableCrashReport=1",
		"DOTNET_EnableCrashReportOnly=1",
	}
}

// crashReportPattern returns a pattern that matches the crash report of each dump the runtime's settings name.
func (dotnetSDKToolchain) crashReportPattern() string {
	return dotnetCrashDumpPrefix + "*.crashreport.json"
}

// cacheItems returns none.
func (dotnetSDKToolchain) cacheItems(string) ([]cacheItem, error) {
	return nil, nil
}

// nugetLockDependencies is the dependency kind of NuGet packages, kept in a global packages folder among a peer's caches.
type nugetLockDependencies struct{}

// cacheDirNames returns the name of the NuGet global packages folder.
func (nugetLockDependencies) cacheDirNames() []string {
	return []string{netdirs.FarmNuGetPackagesDirName}
}

// cache returns the NuGet global packages folder under root.
func (nugetLockDependencies) cache(root string) string {
	return filepath.Join(root, netdirs.FarmNuGetPackagesDirName)
}

// cachePath returns name as it is: a package file lies in the global packages folder as the caller names it.
func (nugetLockDependencies) cachePath(name string) string {
	return name
}

// settings returns the run's NUGET_PACKAGES setting.
// Packages come from the global packages folder among the peer's caches, which that peer's runs share;
// a restore that needs one it lacks reaches for a feed, which the run's network does not reach.
func (d nugetLockDependencies) settings(root string) []string {
	return []string{"NUGET_PACKAGES=" + d.cache(root)}
}

// markUsed implements usageMarker: it marks a use of each package version among files.
func (nugetLockDependencies) markUsed(cache string, files []string) {
	markDependencyDirsUsed(cache, files)
}

// cacheItems returns the cache items under root: each package version of the global packages folder is one item.
// It lies two levels down, under the package's id.
// Any other file there is one item.
// An item's last use is the modification time of its version directory, which each grant that names the package sets.
func (d nugetLockDependencies) cacheItems(root string) ([]cacheItem, error) {
	dir := d.cache(root)
	var items []cacheItem
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if entry.IsDir() && filepath.Dir(filepath.Dir(path)) == dir {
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
