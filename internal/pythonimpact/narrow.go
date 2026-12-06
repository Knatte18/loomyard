// narrow.go declares the import closure, which selects the test files a narrowed run takes from the scanned sources.

package pythonimpact

import (
	"maps"
	"path"
	"slices"
	"strings"
)

// Scope is the answer of a derivation.
type Scope struct {
	// Whole is set when the derivation cannot narrow the run, and Fallback says why.
	Whole    bool
	Fallback string
	// Files are the selected test files, relative to the tier's dir, sorted.
	Files []string
	// NoTestFile is set when a non-empty change selected no test file.
	NoTestFile bool
}

// ConftestName is the base name of the pytest file whose fixtures reach every test file in its directory and below.
const ConftestName = "conftest.py"

// isTestFile reports whether the slash-separated path names a file pytest collects under its default `python_files`.
func isTestFile(file string) bool {
	base := path.Base(file)
	return path.Ext(base) == ".py" && (strings.HasPrefix(base, "test_") || strings.HasSuffix(base, "_test.py"))
}

// moduleIndex finds the files an imported module names, by the module path each file's path spells.
type moduleIndex struct {
	// bySuffix maps each trailing part, cut at a slash, of a file's worktree-relative module path to such files.
	bySuffix map[string][]string
	// byPath maps a file's module path from the root of the scanned tree to the files that spell it.
	byPath map[string][]string
}

// newModuleIndex indexes files, slash-separated `.py` paths from the root of the scanned tree.
// dir is that root's slash-separated path relative to the worktree, "." for the worktree itself.
// A file `a/b.py` spells module path `a/b`, and `a/b/__init__.py` spells `a/b`.
// The `__init__.py` of the tree's root spells module path "." from that root, and the trailing parts of dir.
// The indexed files are named as files names them.
func newModuleIndex(dir string, files []string) moduleIndex {
	index := moduleIndex{bySuffix: map[string][]string{}, byPath: map[string][]string{}}
	for _, file := range files {
		module := strings.TrimSuffix(file, ".py")
		if path.Base(file) == "__init__.py" {
			module = path.Dir(file)
		}
		index.byPath[module] = append(index.byPath[module], file)
		fromWorktree := path.Join(dir, module)
		if fromWorktree == "." {
			continue
		}
		for suffix := fromWorktree; ; {
			index.bySuffix[suffix] = append(index.bySuffix[suffix], file)
			_, rest, found := strings.Cut(suffix, "/")
			if !found {
				break
			}
			suffix = rest
		}
	}
	return index
}

// filesOf returns the files that imported names: the module's own file and those of each package above it.
// Importing a submodule runs every enclosing package's `__init__.py`.
func (index moduleIndex) filesOf(imported Import) []string {
	var files []string
	for module := imported.Module; module != "." && module != ""; module = path.Dir(module) {
		if imported.Anchored {
			files = append(files, index.byPath[module]...)
		} else {
			files = append(files, index.bySuffix[module]...)
		}
	}
	// A relative import runs the `__init__.py` of the tree's root too.
	if imported.Anchored {
		files = append(files, index.byPath["."]...)
	}
	return files
}

// narrow returns the Scope of seeds over sources.
// dir is the tier's directory, slash-separated and relative to the worktree.
// sources maps each scanned `.py` file, relative to the tier's dir, to its text.
// seeds are the changed `.py` files relative to the tier's dir, deleted and renamed-away paths included.
// The closure starts from the seeds and adds every source file that imports a file already in it, until nothing changes.
// A seed absent from sources still names its module, so a file that imports it joins the closure.
// A test file of sources in the closure is selected.
// So is every test file of sources in the directory, or below it, of a `conftest.py` in the closure.
func narrow(dir string, sources map[string][]byte, seeds []string) Scope {
	files := slices.Sorted(maps.Keys(sources))
	known := slices.Clone(files)
	for _, seed := range seeds {
		if _, scanned := sources[seed]; !scanned {
			known = append(known, seed)
		}
	}
	index := newModuleIndex(dir, known)
	importers := map[string][]string{}
	for _, file := range files {
		for _, imported := range Imports(file, sources[file]) {
			for _, target := range index.filesOf(imported) {
				importers[target] = append(importers[target], file)
			}
		}
	}

	closure := map[string]bool{}
	queue := slices.Clone(seeds)
	for len(queue) > 0 {
		file := queue[0]
		queue = queue[1:]
		if closure[file] {
			continue
		}
		closure[file] = true
		queue = append(queue, importers[file]...)
	}

	var selected []string
	for _, file := range files {
		if isTestFile(file) && (closure[file] || underClosedConftest(file, closure)) {
			selected = append(selected, file)
		}
	}
	if len(selected) == 0 {
		return Scope{NoTestFile: true}
	}
	return Scope{Files: selected}
}

// underClosedConftest reports whether a `conftest.py` of closure lies in the directory of file or a directory above it.
func underClosedConftest(file string, closure map[string]bool) bool {
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		if closure[path.Join(dir, ConftestName)] {
			return true
		}
		if dir == "." {
			return false
		}
	}
}
