// reader.go declares Reader, Python's import reader, and the module index that resolves an import to files.

package pythonimpact

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/importimpact"
	"github.com/Knatte18/loomyard/internal/langtable"
)

// ConftestName is the base name of the pytest file whose fixtures reach every test file in its directory and below.
const ConftestName = "conftest.py"

// packageFileName is the base name of the file that runs when its directory is imported as a package.
const packageFileName = "__init__.py"

// venvMarker is the file whose presence makes a directory a virtual environment.
const venvMarker = "pyvenv.cfg"

// compiledExtension is the extension of a compiled Python module, which the interpreter writes.
const compiledExtension = ".pyc"

// Reader is Python's import reader.
// Its specifiers are the modules a file's import statements, `pytest_plugins` and a package's `__all__` name.
type Reader struct{}

var _ importimpact.Reader[Import] = Reader{}

// Imports returns the modules the Python source of file imports, in source order.
func (Reader) Imports(file string, source []byte) []Import {
	return importsOf(file, source)
}

// Resolver returns a function that gives the files an import names:
// its module's files and those of each package above it.
func (Reader) Resolver(dir string, files []string) func(Import) []string {
	return newModuleIndex(dir, files).filesOf
}

// ForcesWhole reports whether a file forces a whole run: no Python source file does.
func (Reader) ForcesWhole(string) bool {
	return false
}

// SelectsBelow reports whether file is a conftest file, whose fixtures reach every test file below it.
func (Reader) SelectsBelow(file string) bool {
	return path.Base(file) == ConftestName
}

// TestSide reports whether rel is test-side: row names it a test file, or it is a conftest file.
// It is too when it lies under a test directory of row.
// A test directory is one whose name ends in one of row's test directory suffixes, or one called __snapshots__.
// Every file under it counts.
func (Reader) TestSide(row langtable.Row, rel string) bool {
	if row.IsTestFile(rel) || path.Base(rel) == ConftestName {
		return true
	}
	return slices.ContainsFunc(strings.Split(path.Dir(rel), "/"), func(dir string) bool {
		return dir == importimpact.SnapshotDirName || slices.ContainsFunc(row.Plan.TestFiles.DirSuffixes, func(suffix string) bool { return strings.HasSuffix(dir, suffix) })
	})
}

// DropsFile reports whether rel is a compiled module, which the interpreter writes.
func (Reader) DropsFile(rel string) bool {
	return path.Ext(rel) == compiledExtension
}

// DropsDir reports whether dir is a virtual environment, a directory that holds its marker.
func (Reader) DropsDir(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, venvMarker))
	return err == nil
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
		if path.Base(file) == packageFileName {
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
	// An anchored import, a relative one or an `__all__` item, counts as running the `__init__.py` of the tree's root.
	if imported.Anchored {
		files = append(files, index.byPath["."]...)
	}
	return files
}
