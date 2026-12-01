// module.go declares a module version a run may need, and where a Go module cache keeps that version's files.

package farmwire

import (
	"io/fs"
	"path"
	"slices"
	"strings"
)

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

// Module is one module version a run's builds may need from the farm's module cache.
type Module struct {
	Path    string `json:"path"`
	Version string `json:"version"`
	// GoModOnly says the run needs the version's go.mod alone, as a go.sum line of the go.mod names it.
	GoModOnly bool `json:"go_mod_only"`
}

// NeededSuffixes returns the suffixes of the module's files a build needs: the go.mod,
// and the zip too unless the go.mod alone is needed.
func (m Module) NeededSuffixes() []string {
	if m.GoModOnly {
		return []string{ModuleModSuffix}
	}
	return []string{ModuleModSuffix, ModuleZipSuffix}
}

// CacheFile returns the slash path, under a module cache's download directory, of the module's file with suffix.
// An upper-case letter of the path or version is written as `!` and its lower case, as Go lays the cache out.
// It reports false for a module whose path or version would name a file outside its own directory there.
func (m Module) CacheFile(suffix string) (string, bool) {
	if m.Path == "" || m.Version == "" || strings.ContainsAny(m.Path+m.Version, `!\`) || strings.Contains(m.Version, "/") {
		return "", false
	}
	name := escapeModuleText(m.Path) + "/" + moduleVersionDir + "/" + escapeModuleText(m.Version) + suffix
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
