// language.go holds the farm side's language seam: what the farm keeps and sets for the runs of one farm language.
// A farm language is one whose facts the process was handed.
// The facts hold what can be said as data, and their toolchain kind and dependency kind hold the code.

package farmserve

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
)

// serverToolchain is what the farm keeps and sets for one toolchain kind.
type serverToolchain interface {
	// cacheDirNames returns the directories of a peer's caches that hold the kind's caches, which that peer's runs share.
	cacheDirNames() []string
	// homeDirs returns the directories, by slash path under a run's home, that the kind's program needs before it starts.
	// Every run's home holds them, whatever its language, since a run of one language may start another's program.
	homeDirs() []string
	// settings returns the entries the kind sets over every build and command of a run.
	// temp is the run's temp directory, root its peer's caches and toolchain the toolchain program the run uses.
	settings(temp, root, toolchain string) []string
	// crashReportPattern returns the glob, below a run's temp directory, of the crash reports the kind's runtime writes.
	// It is empty for a kind whose runtime writes none.
	crashReportPattern() string
	// cacheItems returns the items of the kind's caches in the peer's caches at root, which a trim may remove.
	cacheItems(root string) ([]cacheItem, error)
}

// serverToolchains holds the farm's code for every toolchain kind.
var serverToolchains = map[farmlang.ToolchainKind]serverToolchain{
	farmlang.ToolchainGoEnv:     goEnvToolchain{},
	farmlang.ToolchainDotnetSDK: dotnetSDKToolchain{},
	farmlang.ToolchainUVPython:  bareToolchain{},
	farmlang.ToolchainNodeDist:  bareToolchain{},
	farmlang.ToolchainRustup:    bareToolchain{},
}

// bareToolchain is a toolchain kind the farm keeps and sets nothing for.
// Any cache its programs keep lies in the run's own directories, and its settings are stated outside the toolchain.
// A kind that keeps or sets something embeds it and declares what differs.
type bareToolchain struct{}

// cacheDirNames implements serverToolchain: none.
func (bareToolchain) cacheDirNames() []string { return nil }

// homeDirs implements serverToolchain: none.
func (bareToolchain) homeDirs() []string { return nil }

// settings implements serverToolchain: none.
func (bareToolchain) settings(string, string, string) []string { return nil }

// crashReportPattern implements serverToolchain: none.
func (bareToolchain) crashReportPattern() string { return "" }

// cacheItems implements serverToolchain: none.
func (bareToolchain) cacheItems(string) ([]cacheItem, error) { return nil, nil }

// serverDependencies is what the farm keeps and sets for one dependency kind.
type serverDependencies interface {
	// cacheDirNames returns the directories of a peer's caches that hold the kind's dependency cache.
	cacheDirNames() []string
	// cache returns the kind's dependency cache in the peer's caches at root.
	cache(root string) string
	// cachePath returns where, below the dependency cache, lies the file that the dependency file root names as name.
	cachePath(name string) string
	// settings returns the entries the kind sets over every build and command of a run, given its peer's caches.
	settings(root string) []string
	// cacheItems returns the items of the kind's dependency cache in the peer's caches at root, which a trim may remove.
	cacheItems(root string) ([]cacheItem, error)
}

// serverDependencyKinds holds the farm's code for every dependency kind.
var serverDependencyKinds = map[farmlang.DependencyKind]serverDependencies{
	farmlang.DependenciesNone:      noDependencies{},
	farmlang.DependenciesGoSum:     goSumDependencies{netdirs.FarmGoModCacheDirName},
	farmlang.DependenciesNuGetLock: nugetLockDependencies{netdirs.FarmNuGetPackagesDirName},
	farmlang.DependenciesUVLock:    uvLockDependencies{ownCacheDir(farmlang.DependenciesUVLock)},
	farmlang.DependenciesNPMLock:   npmLockDependencies{ownCacheDir(farmlang.DependenciesNPMLock)},
	farmlang.DependenciesCargoLock: cargoLockDependencies{ownCacheDir(farmlang.DependenciesCargoLock)},
}

// cacheDirName is the path, below a peer's caches, of the one directory that holds a dependency kind's cache.
// A kind embeds it for the methods that follow from that path.
type cacheDirName string

// ownCacheDir returns the cache directory of a kind that has its own directory under the farm's dependency root.
func ownCacheDir(kind farmlang.DependencyKind) cacheDirName {
	return cacheDirName(filepath.Join(netdirs.FarmDependencyRootName, string(kind)))
}

// cacheDirNames implements serverDependencies: the one directory.
func (n cacheDirName) cacheDirNames() []string { return []string{string(n)} }

// cache implements serverDependencies: the one directory.
func (n cacheDirName) cache(root string) string { return filepath.Join(root, string(n)) }

// cachePath implements serverDependencies: a file lies in the cache as the caller names it.
func (cacheDirName) cachePath(name string) string { return name }

// language is one farm language: its facts and the code behind its kinds.
type language struct {
	name         farmwire.Language
	farm         farmlang.Facts
	toolchain    serverToolchain
	dependencies serverDependencies
	layout       farmlang.DependencyLayout
}

// farmLanguages returns a language for each entry of table, in the table's order.
func farmLanguages(table farmlang.Table) []*language {
	languages := make([]*language, 0, len(table))
	for _, facts := range table {
		languages = append(languages, &language{
			name: farmwire.Language(facts.Name), farm: facts,
			toolchain: serverToolchains[facts.Toolchain], dependencies: serverDependencyKinds[facts.Dependencies],
			layout: farmlang.LayoutOf(facts.Dependencies),
		})
	}
	return languages
}

// handedLanguages holds the languages the process was handed; nil before it was handed any.
var handedLanguages []*language

// UseLanguages hands the process the facts of the languages the farm runs.
// Call it once, ahead of any mode of the farm: nothing that asks for a language works before.
func UseLanguages(languages farmlang.Table) {
	handedLanguages = farmLanguages(languages)
}

// servedLanguages returns the languages the server runs.
func servedLanguages() []*language {
	if handedLanguages == nil {
		panic("farmserve: no languages were handed in; way forward: call UseLanguages ahead of any farm mode")
	}
	return handedLanguages
}

// languageOf returns the language named name, and false for one the farm does not run.
func languageOf(name farmwire.Language) (*language, bool) {
	served := servedLanguages()
	index := slices.IndexFunc(served, func(lang *language) bool { return lang.name == name })
	if index < 0 {
		return nil, false
	}
	return served[index], true
}

// validVersion reports whether version is a toolchain release the farm keeps a distribution of.
func (l *language) validVersion(version string) bool {
	return l.farm.VersionPattern.MatchString(version)
}

// binaryIn returns the toolchain program of the distribution whose root is root.
func (l *language) binaryIn(root string) string {
	return filepath.Join(root, filepath.FromSlash(l.farm.ProgramPath))
}

// pathProgram returns the toolchain program that a run naming no version looks up on the server's PATH.
func (l *language) pathProgram() string {
	return l.farm.Programs[0]
}

// cacheDirNames returns the directories of a peer's caches that hold the language's caches,
// which that peer's runs share.
func (l *language) cacheDirNames() []string {
	return slices.Concat(l.toolchain.cacheDirNames(), l.dependencies.cacheDirNames())
}

// dependencyCache returns the language's dependency cache in the peer's caches at root.
func (l *language) dependencyCache(root string) string {
	return l.dependencies.cache(root)
}

// cachePath returns where, below the dependency cache, lies the file that the dependency file root names as name.
func (l *language) cachePath(name string) string {
	return l.dependencies.cachePath(name)
}

// runSettings returns the entries the language sets over every build and command of a run.
// home and temp are the run's own, root is its peer's caches and toolchain the toolchain program the run uses.
// None of them points outside the run or the shared caches.
func (l *language) runSettings(home, temp, root, toolchain string) []string {
	return slices.Concat(l.toolchain.settings(temp, root, toolchain), l.dependencies.settings(root), l.farm.Settings(home, temp, root, toolchain))
}

// prepareRun readies a run of the language before its first command, as its dependency kind asks.
// temp is the run's temp directory, root its peer's caches and dependencies the run's dependencies of the language.
// It returns the entries the kind sets over every build and command of the run, none for a kind that prepares nothing.
func (l *language) prepareRun(temp, root string, dependencies []farmwire.Dependency) ([]string, error) {
	preparer, ok := l.dependencies.(runPreparer)
	if !ok {
		return nil, nil
	}
	return preparer.prepareRun(temp, l.dependencyCache(root), dependencies)
}

// goFlags returns what is appended to GOFLAGS of every build and command of a run; empty for none.
func (l *language) goFlags() []string {
	return l.farm.GoFlags
}

// prebuilds reports whether a run of the language may ask for its program under test to be built once.
// That build runs before the run's commands.
func (l *language) prebuilds() bool {
	return l.farm.Prebuilds
}

// cacheItems returns the items of the language's caches in the peer's caches at root, which a trim may remove.
func (l *language) cacheItems(root string) ([]cacheItem, error) {
	items, err := l.toolchain.cacheItems(root)
	if err != nil {
		return nil, err
	}
	dependencies, err := l.dependencies.cacheItems(root)
	if err != nil {
		return nil, err
	}
	return append(items, dependencies...), nil
}

// systemPackages returns the OS packages of the libraries the language's toolchain loads at run time.
// A hub whose farm runs the language needs them in the farm machine's distribution.
// Installing them there is a root step: the peer setup script that `lym peer start` writes and prints on that machine.
func (l *language) systemPackages() []string {
	return l.farm.SystemPackages
}

// noDependencies is the dependency kind of a language whose runs name no dependency: it keeps no dependency cache.
type noDependencies struct{}

// cacheDirNames implements serverDependencies: none.
func (noDependencies) cacheDirNames() []string { return nil }

// cache implements serverDependencies: none.
func (noDependencies) cache(string) string { return "" }

// cachePath implements serverDependencies.
func (noDependencies) cachePath(name string) string { return name }

// settings implements serverDependencies: none.
func (noDependencies) settings(string) []string { return nil }

// cacheItems implements serverDependencies: none.
func (noDependencies) cacheItems(string) ([]cacheItem, error) { return nil, nil }

// toolchainDir returns the directory under parent that holds the toolchain distributions of the language name.
func toolchainDir(parent string, name farmwire.Language) string {
	return filepath.Join(parent, netdirs.FarmToolchainDirName(string(name)))
}

// languageCacheDirNames returns the cache directories of every language among a peer's caches.
func languageCacheDirNames() []string {
	var names []string
	for _, lang := range servedLanguages() {
		names = append(names, lang.cacheDirNames()...)
	}
	return names
}

// languageHomeDirs returns the directories, by slash path under a run's home, that every language's toolchain needs.
func languageHomeDirs() []string {
	var dirs []string
	for _, lang := range servedLanguages() {
		dirs = append(dirs, lang.toolchain.homeDirs()...)
	}
	return dirs
}

// missingDependencies returns each dependency of wanted that is not in the dependency cache of its language.
// A dependency that names no language of its own is of the run's language name.
// The caches are the peer's, at root.
// A dependency whose name or version names no file there counts as missing.
// So does every dependency of a language the farm does not run.
func missingDependencies(name farmwire.Language, root string, wanted []farmwire.Dependency) []farmwire.Dependency {
	var missing []farmwire.Dependency
	for _, dep := range wanted {
		lang, ok := languageOf(dep.LanguageIn(name))
		if !ok {
			missing = append(missing, dep)
			continue
		}
		files, ok := lang.layout.HeldFiles(dep)
		if !ok {
			missing = append(missing, dep)
			continue
		}
		cache := lang.dependencyCache(root)
		for _, file := range files {
			if !isRegularFile(filepath.Join(cache, filepath.FromSlash(lang.cachePath(file)))) {
				missing = append(missing, dep)
				break
			}
		}
	}
	return missing
}

// usageMarker is a dependency kind that records, in its cache, each use of a dependency it holds.
type usageMarker interface {
	// markUsed records a use of the dependency whose files, by slash path below the dependency file root, are files.
	// cache is the kind's dependency cache.
	markUsed(cache string, files []string)
}

// runPreparer is a dependency kind that readies each run before its first command, in the run's own directories.
// A kind whose settings alone point a run at its cache has none.
type runPreparer interface {
	// prepareRun readies the run whose temp directory is temp, given the kind's dependency cache at cache.
	// dependencies are the run's dependencies of the kind's language.
	// It returns the entries it sets over every build and command of the run.
	prepareRun(temp, cache string, dependencies []farmwire.Dependency) ([]string, error)
}

// markPathsUsed sets the modification time of each of paths to now, which counts as the last use of what lies there.
// A path that does not exist is left out, and any other failure is only logged.
func markPathsUsed(paths []string) {
	now := time.Now()
	for _, path := range paths {
		if err := os.Chtimes(path, now, now); err != nil && !errors.Is(err, fs.ErrNotExist) {
			netlog.Warn("farmserve: a held dependency's last use was not recorded", "path", path, "err", err)
		}
	}
}

// markDependencyDirsUsed marks a use of the directory of cache that holds each of files, slash paths below cache.
func markDependencyDirsUsed(cache string, files []string) {
	dirs := make([]string, len(files))
	for i, file := range files {
		dirs[i] = filepath.Join(cache, filepath.FromSlash(path.Dir(file)))
	}
	markPathsUsed(dirs)
}

// useDependencies returns those of wanted that p's caches in the root lack.
// It marks a use of what the caches hold of each of wanted.
// name is the language of the run that wants them.
// No item of the root is removed meanwhile, so a dependency reported held stays until it goes unused again.
func (r *storageRoot) useDependencies(p *peerRoot, name farmwire.Language, wanted []farmwire.Dependency) ([]farmwire.Dependency, error) {
	r.uses.Lock()
	defer r.uses.Unlock()
	var missing []farmwire.Dependency
	err := p.as.act(func() error {
		missing = missingDependencies(name, p.stores, wanted)
		markDependenciesUsed(name, p.stores, wanted)
		return nil
	})
	return missing, err
}

// markDependenciesUsed records a use of what the caches hold of each dependency of wanted, a partly held one included.
// Only a language whose dependency kind keeps a record of use gets one.
// The caches are the peer's, at root.
func markDependenciesUsed(name farmwire.Language, root string, wanted []farmwire.Dependency) {
	for _, dep := range wanted {
		lang, ok := languageOf(dep.LanguageIn(name))
		if !ok {
			continue
		}
		marker, ok := lang.dependencies.(usageMarker)
		if !ok {
			continue
		}
		if files, ok := lang.layout.HeldFiles(dep); ok {
			marker.markUsed(lang.dependencyCache(root), files)
		}
	}
}

// homeSettings returns the entries every run sets whatever its language:
// HOME and the XDG directories under it, and the temp directory temp.
func homeSettings(home, temp string) []string {
	return []string{
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
		"XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"),
		"XDG_STATE_HOME=" + filepath.Join(home, ".local", "state"),
		"TMPDIR=" + temp,
	}
}
