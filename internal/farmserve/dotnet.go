// dotnet.go is the .NET language of the farm: its SDKs, its NuGet global packages folder and its run settings.

package farmserve

import (
	"errors"
	"io/fs"
	"path/filepath"
	"regexp"

	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// dotnetVersionPattern is the form of a .NET SDK version the server keeps a distribution of.
// It matches a version as `dotnet --version` prints it, a preview's label included.
var dotnetVersionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$`)

// dotnetProgram is the name of the .NET host program, which lies at the root of a distribution.
const dotnetProgram = "dotnet"

// The OS packages of the libraries the .NET runtime loads on Linux that a farm distribution may lack.
const (
	// libunwindPackage holds the unwinder that the runtime of a distribution built from source links against.
	libunwindPackage = "libunwind8"
	// icuPackage brings the release's ICU library, which the runtime's globalization loads.
	// The library's own package carries ICU's version in its name, which differs per release;
	// this package's name is the same on every Debian and Ubuntu release.
	icuPackage = "libicu-dev"
)

// dotnetLanguage is the .NET language of the farm.
type dotnetLanguage struct{}

// validVersion implements language.
func (dotnetLanguage) validVersion(version string) bool {
	return dotnetVersionPattern.MatchString(version)
}

// binaryIn implements language: the host program at the distribution's root.
func (dotnetLanguage) binaryIn(root string) string {
	return filepath.Join(root, dotnetProgram)
}

// prebuilds implements language: a .NET run builds nothing ahead of its commands.
func (dotnetLanguage) prebuilds() bool {
	return false
}

// pathProgram implements language.
func (dotnetLanguage) pathProgram() string {
	return dotnetProgram
}

// cacheDirNames implements language: the NuGet global packages folder.
func (dotnetLanguage) cacheDirNames() []string {
	return []string{lymdirs.FarmNuGetPackagesDirName}
}

// dependencyCache implements language: the NuGet global packages folder.
func (dotnetLanguage) dependencyCache(root string) string {
	return filepath.Join(root, lymdirs.FarmNuGetPackagesDirName)
}

// cachePath implements language: a package file lies in the global packages folder as the caller names it.
func (dotnetLanguage) cachePath(name string) string {
	return name
}

// runSettings implements language.
// Packages come from the global packages folder in the RAM root, which every run shares;
// a restore that needs one it lacks reaches for a feed, which the run's network does not reach.
// The CLI's home, NuGet's other caches and the SDK's first-run files stay in the run.
// No telemetry, notice or developer certificate step runs.
// A build node ends with its build, so none outlives a command.
func (d dotnetLanguage) runSettings(home, temp, root, toolchain string) []string {
	// A host program on PATH is often a link into its distribution, whose directory is the root the host needs.
	resolved, err := filepath.EvalSymlinks(toolchain)
	if err != nil {
		resolved = toolchain
	}
	return []string{
		"DOTNET_ROOT=" + filepath.Dir(resolved),
		"DOTNET_CLI_HOME=" + home,
		"NUGET_PACKAGES=" + d.dependencyCache(root),
		"NUGET_HTTP_CACHE_PATH=" + filepath.Join(temp, "nuget-http"),
		"NUGET_PLUGINS_CACHE_PATH=" + filepath.Join(temp, "nuget-plugins"),
		"DOTNET_CLI_TELEMETRY_OPTOUT=1",
		"DOTNET_NOLOGO=1",
		"DOTNET_SKIP_FIRST_TIME_EXPERIENCE=1",
		"DOTNET_GENERATE_ASPNET_CERTIFICATE=false",
		"DOTNET_ADD_GLOBAL_TOOLS_TO_PATH=false",
		"DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE=1",
		"DOTNET_MULTILEVEL_LOOKUP=0",
		"MSBUILDDISABLENODEREUSE=1",
	}
}

// goFlags implements language: a .NET run sets none.
func (dotnetLanguage) goFlags() []string {
	return nil
}

// systemPackages implements language: the unwinder and ICU, without which `dotnet` fails as it starts.
func (dotnetLanguage) systemPackages() []string {
	return []string{libunwindPackage, icuPackage}
}

// cacheItems implements language: each package version of the global packages folder is one item.
// It lies two levels down, under the package's id.
// Any other file there is one item.
// An item's last use is when its version directory was made, since NuGet marks no later use of it.
func (d dotnetLanguage) cacheItems(root string) ([]cacheItem, error) {
	dir := d.dependencyCache(root)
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
