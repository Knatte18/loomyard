// rowfiles.go tells which files of a repository are a row's tests, code and build configuration.

package langtable

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// DeclaresTestFiles reports whether the row names any test-file pattern.
func (r Row) DeclaresTestFiles() bool {
	files := r.Plan.TestFiles
	return len(files.NamePrefixes) > 0 || len(files.NameSuffixes) > 0 || len(files.DirSuffixes) > 0
}

// IsTestFile reports whether p, a slash-separated repository-relative path, is a test file of the row's language.
// Such a file's base name ends in a name suffix.
// A file with one of the row's source extensions whose base name opens with a name prefix is one too.
// So is such a file under a directory whose name ends in a directory suffix.
// A row that names no pattern reads every path as a test file.
// That over-covers rather than lets a test edit through.
func (r Row) IsTestFile(p string) bool {
	if !r.DeclaresTestFiles() || r.NamesTestFile(p) {
		return true
	}
	if !slices.Contains(r.Files.SourceExtensions, path.Ext(p)) {
		return false
	}
	return slices.ContainsFunc(strings.Split(path.Dir(p), "/"), func(dir string) bool { return hasSuffixIn(dir, r.Plan.TestFiles.DirSuffixes) })
}

// NamesTestFile reports whether the base name of p, a slash-separated path, names a test file of the row's language.
// It does when the base name ends in a name suffix.
// It does too when p has one of the row's source extensions and its base name opens with a name prefix.
// The directories that hold p count for nothing, so a test runner's own name rule reads the same.
// A row that names no pattern names no file.
func (r Row) NamesTestFile(p string) bool {
	base := path.Base(p)
	if hasSuffixIn(base, r.Plan.TestFiles.NameSuffixes) {
		return true
	}
	return slices.Contains(r.Files.SourceExtensions, path.Ext(p)) &&
		slices.ContainsFunc(r.Plan.TestFiles.NamePrefixes, func(prefix string) bool { return strings.HasPrefix(base, prefix) })
}

// IsCodeFile reports whether p, a slash-separated repository-relative path, has a source or runner extension of the row.
// A file under one of the row's fixture directories is none.
func (r Row) IsCodeFile(p string) bool {
	return slices.Contains(slices.Concat(r.Files.SourceExtensions, r.Files.RunnerExtensions), path.Ext(p)) &&
		!slices.ContainsFunc(strings.Split(path.Dir(p), "/"), func(dir string) bool { return slices.Contains(r.Files.FixtureDirs, dir) })
}

// IsBuildConfig reports whether p, a slash-separated repository-relative path, is a build configuration file of the row.
func (r Row) IsBuildConfig(p string) bool {
	return slices.Contains(r.Files.BuildConfig.BaseNames, path.Base(p)) || slices.Contains(r.Files.BuildConfig.Extensions, path.Ext(p))
}

// IsFixCapConfig reports whether an unreviewed merge fix may not touch p as a configuration file of the row.
// p is a slash-separated repository-relative path.
// Such a file is a build configuration file, or one the row names for the fix cap alone, whose letter case is ignored.
func (r Row) IsFixCapConfig(p string) bool {
	config := r.Files.FixCap.Config
	return r.IsBuildConfig(p) || slices.Contains(config.Extensions, strings.ToLower(path.Ext(p))) ||
		slices.ContainsFunc(config.BaseNames, func(name string) bool { return strings.EqualFold(name, path.Base(p)) }) ||
		hasSuffixIn(strings.ToLower(path.Base(p)), r.Files.FixCap.ConfigNameSuffixes)
}

// MayHoldInlineTests reports whether p, a slash-separated path, is a source file that may hold tests beside its code.
// It is none in a row that names no inline test pattern.
func (r Row) MayHoldInlineTests(p string) bool {
	return r.Files.FixCap.InlineTestPattern != "" && slices.Contains(r.Files.SourceExtensions, path.Ext(p))
}

// HoldsInlineTests reports whether source, the text of the file at p, holds tests beside its code.
// It may also hold for a file that only mentions a test attribute.
// That over-covers rather than lets a test edit through.
func (r Row) HoldsInlineTests(p string, source []byte) bool {
	return r.MayHoldInlineTests(p) && regexp.MustCompile(r.Files.FixCap.InlineTestPattern).Match(source)
}

// hasSuffixIn reports whether name ends in one of suffixes.
func hasSuffixIn(name string, suffixes []string) bool {
	return slices.ContainsFunc(suffixes, func(suffix string) bool { return strings.HasSuffix(name, suffix) })
}
