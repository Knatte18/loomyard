// resolve.go resolves a TypeScript module specifier to the files it names, as TypeScript's bundler resolution does.

package typescriptimpact

import (
	"path"
	"slices"
	"strings"
)

// substitution is one JavaScript ending a specifier may spell and the TypeScript extensions it also tries.
type substitution struct {
	javaScript string
	typeScript []string
}

// substitutions are TypeScript's extension substitutions for a relative specifier.
var substitutions = []substitution{
	{".js", []string{".ts", ".tsx"}},
	{".jsx", []string{".tsx"}},
	{".mjs", []string{".mts"}},
	{".cjs", []string{".cts"}},
}

// declarationInfix turns a source extension into its declaration file's, as `.ts` into `.d.ts`.
const declarationInfix = ".d"

// indexName is the base name, before its extension, of the file a directory specifier names.
const indexName = "index"

// globWildcards are the characters that open a wildcard, a set, a group or an escape of a glob pattern.
const globWildcards = "*?[{(\\"

// resolver resolves the specifiers of a scanned tree's files to the files they name.
type resolver struct {
	// files holds the tree's files by slash path from its root.
	files map[string]bool
	// extensions are the source extensions a specifier's path is tried with.
	extensions []string
	// mapping is what a bare specifier resolves through; nil for a tree whose tsconfig sets neither paths nor baseUrl.
	mapping *pathMapping
}

// filesOf returns the files imported names.
// A relative specifier resolves against the importing file's directory, and a bare one through the mapping.
// A glob pattern names every file below the directory its fixed part spells.
func (r resolver) filesOf(imported Import) []string {
	if imported.Glob {
		return r.filesBelow(globDir(imported))
	}
	if isRelative(imported.Specifier) {
		return r.candidates(path.Join(path.Dir(imported.From), imported.Specifier))
	}
	if r.mapping == nil {
		return nil
	}
	var found []string
	for _, target := range r.mapping.targets(imported.Specifier) {
		found = append(found, r.candidates(target)...)
	}
	return found
}

// filesBelow returns every file of the tree below dir, a slash path from the tree's root.
func (r resolver) filesBelow(dir string) []string {
	var found []string
	for file := range r.files {
		if dir == "." || strings.HasPrefix(file, dir+"/") {
			found = append(found, file)
		}
	}
	return found
}

// globDir returns the slash directory, from the tree's root, that holds every file of the tree the glob pattern matches.
// It is the part of the pattern before its first wildcard or escape, cut at a slash.
// A relative pattern starts from the importing file's directory, and one that opens with a slash from the tree's root.
// For any other pattern, such as one through an alias, it is the tree's root.
// It is the root too for a pattern that leaves the tree, and for one that holds `..` after its first wildcard.
func globDir(imported Import) string {
	pattern := imported.Specifier
	fixed := pattern
	if wildcard := strings.IndexAny(pattern, globWildcards); wildcard >= 0 {
		// A `..` may stand inside a group, where it is no whole path segment.
		if strings.Contains(pattern[wildcard:], "..") {
			return "."
		}
		fixed = pattern[:wildcard]
	}
	fixed = fixed[:strings.LastIndex(fixed, "/")+1]
	dir := "."
	if isRelative(pattern) {
		dir = path.Join(path.Dir(imported.From), fixed)
	} else if rooted, ok := strings.CutPrefix(fixed, "/"); ok {
		dir = path.Clean(rooted)
	}
	if strings.HasPrefix(dir, "..") {
		return "."
	}
	return dir
}

// isRelative reports whether specifier is a path relative to the file that names it.
func isRelative(specifier string) bool {
	return specifier == "." || specifier == ".." || strings.HasPrefix(specifier, "./") || strings.HasPrefix(specifier, "../")
}

// candidates returns every file of the tree that target, a slash path from the tree's root, names.
// Those are the path as written, its extension substitutions, the path with each source extension and its index file.
// The last three also cover their declaration files.
// A target outside the tree names no file.
func (r resolver) candidates(target string) []string {
	target = path.Clean(target)
	if target == ".." || strings.HasPrefix(target, "../") {
		return nil
	}
	tries := []string{target}
	for _, sub := range substitutions {
		if stem, ok := strings.CutSuffix(target, sub.javaScript); ok {
			for _, extension := range sub.typeScript {
				tries = append(tries, stem+extension, stem+declarationInfix+extension)
			}
		}
	}
	for _, extension := range r.extensions {
		tries = append(tries, target+extension, target+declarationInfix+extension,
			path.Join(target, indexName+extension), path.Join(target, indexName+declarationInfix+extension))
	}
	var found []string
	for _, try := range tries {
		if r.files[try] && !slices.Contains(found, try) {
			found = append(found, try)
		}
	}
	return found
}

// pathMapping is the compilerOptions paths and baseUrl a bare specifier resolves through.
type pathMapping struct {
	patterns []pathPattern
	// baseURL is the slash directory, from the tree's root, a bare specifier also resolves against; set when hasBaseURL is.
	baseURL    string
	hasBaseURL bool
}

// pathPattern is one compilerOptions paths pattern.
type pathPattern struct {
	// prefix and suffix are the pattern's text before and after its `*`.
	// A pattern with no `*` has wildcard false and its whole text as prefix.
	prefix, suffix string
	wildcard       bool
	// targets are the pattern's target paths, slash paths from the tree's root that may hold one `*`.
	targets []string
}

// targets returns the paths, from the tree's root, a bare specifier resolves to.
// The pattern it matches exactly wins, else the wildcard pattern with the longest prefix it matches,
// and each of that pattern's targets takes the text the `*` matched.
// With a baseUrl, the specifier joined to it is a target too.
func (m *pathMapping) targets(specifier string) []string {
	var best *pathPattern
	for i := range m.patterns {
		pattern := &m.patterns[i]
		if !pattern.wildcard {
			if pattern.prefix == specifier {
				best = pattern
				break
			}
			continue
		}
		matches := len(specifier) >= len(pattern.prefix)+len(pattern.suffix) &&
			strings.HasPrefix(specifier, pattern.prefix) && strings.HasSuffix(specifier, pattern.suffix)
		if matches && (best == nil || len(pattern.prefix) > len(best.prefix)) {
			best = pattern
		}
	}
	var targets []string
	if best != nil {
		matched := ""
		if best.wildcard {
			matched = specifier[len(best.prefix) : len(specifier)-len(best.suffix)]
		}
		for _, target := range best.targets {
			targets = append(targets, strings.Replace(target, "*", matched, 1))
		}
	}
	if m.hasBaseURL {
		targets = append(targets, path.Join(m.baseURL, specifier))
	}
	return targets
}
