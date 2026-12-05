// dependency.go declares the language of a farm run, its toolchains, and the dependencies a run may need.
// It also holds where each dependency kind's cache keeps a dependency's files, which both ends agree on.

package farmwire

import (
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// Language names the programming language of a hub's runs: a row of the language table that owns a farm block.
// It decides the toolchain a farm provisions, the dependency cache it keeps and the environment its runs get.
type Language string

// LanguageGo is Go's farm language, the one language the Hello's list of Go versions alone is of.
const LanguageGo Language = "go"

// Toolchain is one version of a language's toolchain.
type Toolchain struct {
	Language Language `json:"language"`
	// Version is the version the toolchain's own command prints: `go env GOVERSION` or `dotnet --version`.
	// Empty names no version, and a run then uses the toolchain on the farm server's PATH.
	Version string `json:"version"`
}

// Dependency is one version of a library a run's builds may need from the farm's dependency cache:
// a Go module or a NuGet package.
type Dependency struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	// MetadataOnly says the run needs the version's metadata alone, as a go.sum line of a Go module's go.mod names it.
	MetadataOnly bool `json:"metadata_only"`
	// Language is the language whose dependency cache holds the dependency; empty for the language of the run that names it.
	Language Language `json:"language,omitempty"`
}

// LanguageIn returns the language of the dependency within a run of the language run: its own, or run when it names none.
func (d Dependency) LanguageIn(run Language) Language {
	if d.Language == "" {
		return run
	}
	return d.Language
}

// The dependency file root of a dependency kind is the directory its dependency files lie below.
// Both ends name its files by the same slash paths.
// It is a Go module cache's download directory, or a NuGet global packages folder.

// DependencyLayout is how one dependency kind's file root lays out a dependency's files.
type DependencyLayout struct {
	// heldFiles returns the files a run needs of a dependency.
	// It reports false for one that would name a file outside its own directory.
	heldFiles func(dep Dependency) ([]string, bool)
	// isFile reports whether a slash path is a dependency file of the kind.
	isFile func(name string) bool
	// isMarker reports whether a slash path is a file that marks a dependency whole.
	isMarker func(name string) bool
}

// dependencyLayouts holds the layout of every dependency kind.
var dependencyLayouts = map[langtable.DependencyKind]DependencyLayout{
	langtable.DependenciesNone:      {heldFiles: noHeldFiles, isFile: never, isMarker: never},
	langtable.DependenciesGoSum:     {heldFiles: moduleHeldFiles, isFile: IsModuleFile, isMarker: never},
	langtable.DependenciesNuGetLock: {heldFiles: packageHeldFiles, isFile: IsNuGetPackageFile, isMarker: isNuGetMarker},
}

// LayoutOf returns the layout of the dependency kind kind, which both ends of a farm run read.
func LayoutOf(kind langtable.DependencyKind) DependencyLayout {
	return dependencyLayouts[kind]
}

// HeldFiles returns the slash paths, below the kind's dependency file root, of the files a run needs of dep.
// A cache that holds each of them holds dep.
// It reports false for a dependency whose name or version would name a file outside its own directory there.
// It also reports false for every dependency of a kind that keeps none.
func (l DependencyLayout) HeldFiles(dep Dependency) ([]string, bool) {
	return l.heldFiles(dep)
}

// IsDependencyFile reports whether a caller may send the file at the slash path name.
// The path is relative to the kind's dependency file root.
func (l DependencyLayout) IsDependencyFile(name string) bool {
	return l.isFile(name)
}

// IsHeldMarker reports whether the file at the slash path name tells the language's tools that its dependency is whole.
// A cache that receives such a file writes it after every other file of the dependency,
// so a run that reads the cache meanwhile never takes a part of one for the whole.
func (l DependencyLayout) IsHeldMarker(name string) bool {
	return l.isMarker(name)
}

// moduleHeldFiles returns the files of the Go module dep that a build needs, below a module cache's download directory.
func moduleHeldFiles(dep Dependency) ([]string, bool) {
	var files []string
	for _, suffix := range ModuleNeededSuffixes(dep) {
		name, ok := ModuleCacheFile(dep, suffix)
		if !ok {
			return nil, false
		}
		files = append(files, name)
	}
	return files, true
}

// packageHeldFiles returns the file that marks the NuGet package dep installed, below a global packages folder.
func packageHeldFiles(dep Dependency) ([]string, bool) {
	dir, ok := NuGetPackageDir(dep)
	if !ok {
		return nil, false
	}
	return []string{dir + "/" + NuGetMetadataName}, true
}

// never reports false for every name.
// A kind that keeps no dependency has no dependency file, and a Go module has no file that marks it whole.
func never(string) bool {
	return false
}

// noHeldFiles reports false for every dependency: a kind that keeps no dependency cache holds none.
func noHeldFiles(Dependency) ([]string, bool) {
	return nil, false
}

// isNuGetMarker reports whether the slash path name is a file that marks a NuGet package installed.
func isNuGetMarker(name string) bool {
	base := path.Base(name)
	return base == NuGetMetadataName || strings.HasSuffix(base, nugetHashSuffix)
}

// ModuleDownloadDir is the slash path, under a Go module cache, of its download directory.
// It holds the downloaded module versions laid out as a module proxy serves them.
const ModuleDownloadDir = "cache/download"

// moduleVersionDir is the directory of a module's versions under a module cache's download directory.
const moduleVersionDir = "@v"

// The suffixes of the files a module cache's download directory keeps of one module version.
const (
	ModuleInfoSuffix    = ".info"
	ModuleModSuffix     = ".mod"
	ModuleZipSuffix     = ".zip"
	ModuleZipHashSuffix = ".ziphash"
)

// ModuleFileSuffixes returns the suffixes of the files of one module version that travel to a farm.
func ModuleFileSuffixes() []string {
	return []string{ModuleInfoSuffix, ModuleModSuffix, ModuleZipSuffix, ModuleZipHashSuffix}
}

// ModuleNeededSuffixes returns the suffixes of the files of the Go module module that a build needs: the go.mod,
// and the zip too unless the go.mod alone is needed.
func ModuleNeededSuffixes(module Dependency) []string {
	if module.MetadataOnly {
		return []string{ModuleModSuffix}
	}
	return []string{ModuleModSuffix, ModuleZipSuffix}
}

// ModuleCacheFile returns the slash path, under a module cache's download directory, of the Go module's file with suffix.
// An upper-case letter of the path or version is written as `!` and its lower case, as Go lays the cache out.
// It reports false for a module whose path or version would name a file outside its own directory there.
func ModuleCacheFile(module Dependency, suffix string) (string, bool) {
	if module.Name == "" || module.Version == "" || strings.ContainsAny(module.Name+module.Version, `!\`) ||
		strings.Contains(module.Version, "/") {
		return "", false
	}
	name := escapeModuleText(module.Name) + "/" + moduleVersionDir + "/" + escapeModuleText(module.Version) + suffix
	if !fs.ValidPath(name) {
		return "", false
	}
	return name, true
}

// IsModuleFile reports whether the slash path name is a module version's file under a download directory:
// a valid path below a module's version directory, with a name that ends in one of ModuleFileSuffixes.
func IsModuleFile(name string) bool {
	if !fs.ValidPath(name) {
		return false
	}
	dir, base := path.Split(name)
	dir = strings.TrimSuffix(dir, "/")
	if path.Base(dir) != moduleVersionDir || path.Dir(dir) == "." {
		return false
	}
	return slices.ContainsFunc(ModuleFileSuffixes(), func(suffix string) bool {
		return len(base) > len(suffix) && strings.HasSuffix(base, suffix)
	})
}

// escapeModuleText writes each upper-case ASCII letter of text as `!` and its lower case.
func escapeModuleText(text string) string {
	var escaped strings.Builder
	for _, r := range text {
		if 'A' <= r && r <= 'Z' {
			escaped.WriteByte('!')
			r += 'a' - 'A'
		}
		escaped.WriteRune(r)
	}
	return escaped.String()
}

// NuGetMetadataName is the file NuGet writes last into a package's directory of a global packages folder.
// NuGet takes a package whose directory holds it as installed.
const NuGetMetadataName = ".nupkg.metadata"

// nugetHashSuffix ends the name of the hash file that marked a package installed before NuGetMetadataName did.
const nugetHashSuffix = ".nupkg.sha512"

// nugetIDPattern is the form of a NuGet package id.
var nugetIDPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

// nugetVersionPattern is the form of a normalized NuGet package version.
var nugetVersionPattern = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+-]*$`)

// NuGetPackageDir returns the slash path, under a NuGet global packages folder, of the package's directory:
// its id and its version, each in lower case.
// It reports false for an id or version of another form.
func NuGetPackageDir(pkg Dependency) (string, bool) {
	if !nugetIDPattern.MatchString(pkg.Name) || !nugetVersionPattern.MatchString(pkg.Version) {
		return "", false
	}
	dir := strings.ToLower(pkg.Name) + "/" + strings.ToLower(pkg.Version)
	if !fs.ValidPath(dir) {
		return "", false
	}
	return dir, true
}

// IsNuGetPackageFile reports whether the slash path name is a package's file under a global packages folder:
// a valid path below a lower-case id and version.
func IsNuGetPackageFile(name string) bool {
	if !fs.ValidPath(name) {
		return false
	}
	parts := strings.SplitN(name, "/", 3)
	if len(parts) != 3 {
		return false
	}
	dir, ok := NuGetPackageDir(Dependency{Name: parts[0], Version: parts[1]})
	return ok && dir == parts[0]+"/"+parts[1]
}
