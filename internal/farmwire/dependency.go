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
// a Go module, a NuGet package, a Python package, an npm package or a Rust crate.
type Dependency struct {
	Name string `json:"name"`
	// Version is the dependency's version.
	// A Python package's is the version and the CPython tag its wheels fit, as WheelVersion forms it.
	// An npm package's is the version and its tarball's SHA-512, as NPMTarballVersion forms it.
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
// It is a Go module cache's download directory, a NuGet global packages folder or a Python wheel root.
// It is an npm cache or a cargo directory source too.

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
	langtable.DependenciesUVLock:    {heldFiles: wheelHeldFiles, isFile: isWheelRootFile, isMarker: isWheelHeldMarker},
	// A tarball is written whole under its digest, so its content file is its own marker.
	langtable.DependenciesNPMLock:   {heldFiles: npmHeldFiles, isFile: isNPMContentFile, isMarker: isNPMContentFile},
	langtable.DependenciesCargoLock: {heldFiles: crateHeldFiles, isFile: isCrateFile, isMarker: isCrateMarker},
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

// A Python wheel root keeps two directories.
// WheelDir holds every wheel flat, as an offline install's find-links directory reads them.
// The held directory holds one marker per package name, version and CPython tag.
// A marker lists the wheels of its package version that fit its CPython.
const (
	WheelDir      = "wheels"
	wheelHeldDir  = "held"
	wheelFileType = ".whl"
)

// pythonNamePattern is the form of a Python package name once NormalizePythonName has normalized it.
var pythonNamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// pythonVersionPattern is the form of a Python package version as a uv.lock spells it.
var pythonVersionPattern = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.!+_-]*$`)

// pythonTagPattern is the form of a CPython tag, such as cp312.
var pythonTagPattern = regexp.MustCompile(`^cp[0-9]+$`)

// pythonNameSeparators matches each run of the characters a Python package name's normalized form joins into one `-`.
var pythonNameSeparators = regexp.MustCompile(`[-_.]+`)

// NormalizePythonName returns a Python package name in its normalized form.
// That form is lower case, with each run of `-`, `_` and `.` one `-`, so two spellings of one name normalize alike.
func NormalizePythonName(name string) string {
	return pythonNameSeparators.ReplaceAllString(strings.ToLower(name), "-")
}

// WheelVersion returns the Version of the Python dependency that names a package version's wheels for one CPython:
// the package's version and the CPython tag, such as cp312, which its wheels fit.
// A package's wheels that fit one CPython need not fit another, so each CPython holds the package apart.
func WheelVersion(version, pythonTag string) string {
	return version + "/" + pythonTag
}

// WheelHeldFile returns the slash path, under a Python wheel root, of the marker of the package dep.
// The dep's Version is as WheelVersion forms it.
// The marker says the package's wheels for that CPython are whole, and it lists their file names, one per line.
// It reports false for a name, version or CPython tag of another form.
func WheelHeldFile(dep Dependency) (string, bool) {
	name := NormalizePythonName(dep.Name)
	version, pythonTag, found := strings.Cut(dep.Version, "/")
	if !pythonNamePattern.MatchString(name) || !found || !pythonVersionPattern.MatchString(version) ||
		!pythonTagPattern.MatchString(pythonTag) {
		return "", false
	}
	return wheelHeldDir + "/" + name + "/" + version + "/" + pythonTag, true
}

// WheelFile returns the slash path, under a Python wheel root, of the wheel file whose base name is base.
// It reports false for a base name that is no wheel's, or that names a file outside the wheel directory.
func WheelFile(base string) (string, bool) {
	if len(base) <= len(wheelFileType) || !strings.HasSuffix(base, wheelFileType) || strings.ContainsAny(base, `/\`) ||
		!fs.ValidPath(base) {
		return "", false
	}
	return WheelDir + "/" + base, true
}

// wheelHeldFiles returns the marker of the Python package dep for one CPython, below a Python wheel root.
func wheelHeldFiles(dep Dependency) ([]string, bool) {
	marker, ok := WheelHeldFile(dep)
	if !ok {
		return nil, false
	}
	return []string{marker}, true
}

// isWheelRootFile reports whether the slash path name is a file of a Python wheel root: a wheel or a marker.
func isWheelRootFile(name string) bool {
	if dir, base := path.Split(name); dir == WheelDir+"/" {
		_, ok := WheelFile(base)
		return ok
	}
	return isWheelHeldMarker(name)
}

// isWheelHeldMarker reports whether the slash path name is the marker of a Python package name, version and CPython tag.
func isWheelHeldMarker(name string) bool {
	parts := strings.Split(name, "/")
	if len(parts) != 4 || parts[0] != wheelHeldDir {
		return false
	}
	marker, ok := WheelHeldFile(Dependency{Name: parts[1], Version: WheelVersion(parts[2], parts[3])})
	return ok && marker == name
}

// An npm cache keeps each package tarball in its content directory under the tarball's SHA-512 alone.
// npm's cache library cacache lays it out as `sha512/<hex 0-2>/<hex 2-4>/<rest of hex>`.
// npm reads a locked tarball from there by the integrity its lock names, with no index entry.
const (
	// NPMContentDir is the slash path of the content directory under an npm cache.
	NPMContentDir = "_cacache/content-v2"
	// npmDigestDir is the directory of the content directory that holds the files named by their SHA-512.
	npmDigestDir = "sha512"
)

// npmVersionPattern is the form of an npm package version as a package-lock.json spells it.
var npmVersionPattern = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+-]*$`)

// sha512HexPattern is the form of a SHA-512 digest in lower-case hex.
var sha512HexPattern = regexp.MustCompile(`^[0-9a-f]{128}$`)

// NPMTarballVersion returns the Version of the npm dependency that names one locked tarball:
// the package's version and the tarball's SHA-512 in lower-case hex.
// npm's cache finds a tarball by its digest alone, so the digest names the file a cache holds.
func NPMTarballVersion(version, sha512Hex string) string {
	return version + "/" + sha512Hex
}

// NPMContentFile returns the slash path, under an npm cache, of the tarball of the npm dependency dep.
// The dep's Version is as NPMTarballVersion forms it.
// It reports false for a dep with no name, or a version or digest of another form.
func NPMContentFile(dep Dependency) (string, bool) {
	version, digest, found := strings.Cut(dep.Version, "/")
	if dep.Name == "" || !found || !npmVersionPattern.MatchString(version) || !sha512HexPattern.MatchString(digest) {
		return "", false
	}
	return NPMContentDir + "/" + npmDigestDir + "/" + digest[:2] + "/" + digest[2:4] + "/" + digest[4:], true
}

// npmHeldFiles returns the tarball of the npm dependency dep, below an npm cache.
func npmHeldFiles(dep Dependency) ([]string, bool) {
	file, ok := NPMContentFile(dep)
	if !ok {
		return nil, false
	}
	return []string{file}, true
}

// isNPMContentFile reports whether the slash path name is a tarball's file of an npm cache's content directory.
func isNPMContentFile(name string) bool {
	rest, ok := strings.CutPrefix(name, NPMContentDir+"/"+npmDigestDir+"/")
	if !ok {
		return false
	}
	parts := strings.Split(rest, "/")
	return len(parts) == 3 && len(parts[0]) == 2 && len(parts[1]) == 2 && sha512HexPattern.MatchString(strings.Join(parts, ""))
}

// A cargo directory source keeps each crate unpacked in a directory of its own, `<name>-<version>`, beside the others.
// cargo reads every directory there that holds a manifest, whatever its name.
// CrateChecksumName in a crate's directory names the SHA-256 of the crate's archive, which cargo checks against the lock.
const CrateChecksumName = ".cargo-checksum.json"

// crateNamePattern is the form of a crate name as crates.io accepts one.
var crateNamePattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]*$`)

// crateVersionPattern is the form of a crate version as a Cargo.lock spells it.
var crateVersionPattern = regexp.MustCompile(`^[0-9][0-9A-Za-z.+-]*$`)

// crateDirPattern is the form of a crate's directory name in a directory source.
var crateDirPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.+-]*$`)

// CrateDir returns the slash path, under a cargo directory source, of the directory of the crate dep.
// It reports false for a name or version of another form.
func CrateDir(dep Dependency) (string, bool) {
	if !crateNamePattern.MatchString(dep.Name) || !crateVersionPattern.MatchString(dep.Version) {
		return "", false
	}
	dir := dep.Name + "-" + dep.Version
	if !fs.ValidPath(dir) {
		return "", false
	}
	return dir, true
}

// crateHeldFiles returns the checksum file that marks the crate dep unpacked whole, below a cargo directory source.
func crateHeldFiles(dep Dependency) ([]string, bool) {
	dir, ok := CrateDir(dep)
	if !ok {
		return nil, false
	}
	return []string{dir + "/" + CrateChecksumName}, true
}

// isCrateFile reports whether the slash path name is a file of a crate's directory under a cargo directory source.
func isCrateFile(name string) bool {
	dir, rest, nested := strings.Cut(name, "/")
	return nested && rest != "" && fs.ValidPath(name) && crateDirPattern.MatchString(dir)
}

// isCrateMarker reports whether the slash path name is the checksum file of a crate's directory.
func isCrateMarker(name string) bool {
	dir, base, nested := strings.Cut(name, "/")
	return nested && base == CrateChecksumName && crateDirPattern.MatchString(dir)
}
