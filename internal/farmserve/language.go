// language.go holds the farm side's language seam: what the farm keeps and sets for the runs of one language.
// Each language owns its toolchain's form, its shared caches in the RAM root, its dependency cache and its run settings.

package farmserve

import (
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// language is what the farm keeps and sets for the runs of one programming language.
type language interface {
	// validVersion reports whether version is a toolchain release the farm keeps a distribution of.
	validVersion(version string) bool
	// binaryIn returns the toolchain program of the distribution whose root is root.
	binaryIn(root string) string
	// pathProgram is the toolchain program that a run naming no version looks up on the server's PATH.
	pathProgram() string
	// cacheDirNames are the directories under the RAM root that hold the language's caches, which every run shares.
	cacheDirNames() []string
	// dependencyCache returns the language's dependency cache in the RAM root at root.
	dependencyCache(root string) string
	// cachePath returns where, below the dependency cache, lies the file that the dependency file root names as name.
	cachePath(name string) string
	// runSettings returns the entries the language sets over every build and command of a run.
	// home and temp are the run's own, root is the RAM root and toolchain the toolchain program the run uses.
	// None of them points outside the run or the shared caches.
	runSettings(home, temp, root, toolchain string) []string
	// goFlags returns what is appended to GOFLAGS of every build and command of a run; nil for none.
	goFlags() []string
	// prebuilds reports whether a run of the language may ask for its program under test to be built once.
	// That build runs before the run's commands.
	prebuilds() bool
	// cacheItems returns the items of the language's caches in the RAM root at root, which a trim may remove.
	cacheItems(root string) ([]cacheItem, error)
	// systemPackages returns the OS packages of the libraries the language's toolchain loads at run time.
	// The farm installs them for a caller of the language beside the packages the caller names; nil for none.
	systemPackages() []string
}

// languages holds every language the farm runs.
var languages = map[farmwire.Language]language{
	farmwire.LanguageGo:     goLanguage{},
	farmwire.LanguageDotnet: dotnetLanguage{},
}

// languageOf returns the language named name, and false for one the farm does not run.
func languageOf(name farmwire.Language) (language, bool) {
	lang, ok := languages[name]
	return lang, ok
}

// toolchainDir returns the directory under parent that holds the toolchain distributions of the language name.
func toolchainDir(parent string, name farmwire.Language) string {
	return filepath.Join(parent, lymdirs.FarmToolchainDirName(string(name)))
}

// languageCacheDirNames returns the cache directories of every language under the RAM root.
func languageCacheDirNames() []string {
	var names []string
	for _, name := range farmwire.Languages() {
		names = append(names, languages[name].cacheDirNames()...)
	}
	return names
}

// missingDependencies returns each dependency of wanted that is not in the dependency cache of its language.
// A dependency that names no language of its own is of the run's language name.
// The caches lie in the RAM root at root.
// A dependency whose name or version names no file there counts as missing.
// So does every dependency of a language the farm does not run.
func missingDependencies(name farmwire.Language, root string, wanted []farmwire.Dependency) []farmwire.Dependency {
	var missing []farmwire.Dependency
	for _, dep := range wanted {
		depLanguage := dep.LanguageIn(name)
		lang, ok := languageOf(depLanguage)
		if !ok {
			missing = append(missing, dep)
			continue
		}
		files, ok := depLanguage.HeldFiles(dep)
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
