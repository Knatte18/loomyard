// reader.go declares Reader, TypeScript's import reader, and the Import it reads from a source file.

package typescriptimpact

import (
	"path"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/importimpact"
	"github.com/Knatte18/loomyard/internal/langtable"
)

// runnerConfigNames are the base names, before their extensions, of the runner configurations that force a whole run.
var runnerConfigNames = []string{"vitest.config", "vite.config", "vitest.workspace"}

// testDirNames are the names of the directories whose every file is on the test side of a diff.
var testDirNames = []string{"test", "tests", "__tests__"}

// NodeModulesDirName is the directory npm installs a project's packages in, beside its package.json.
const NodeModulesDirName = "node_modules"

// Import is one module specifier a TypeScript file names, with the file that names it.
type Import struct {
	// From is the importing file's slash path from the root of the scanned tree.
	From string
	// Specifier is the module specifier as the file spells it.
	Specifier string
}

// Reader is TypeScript's import reader.
// Its specifiers are the modules a file's import and export statements, `import(...)` and `require(...)` calls name.
// The zero Reader resolves only relative specifiers, tried as written and through extension substitution.
type Reader struct {
	// extensions are the row's source extensions a specifier's path is tried with.
	extensions []string
	// mapping is what a bare specifier resolves through; nil for a tree whose tsconfig sets neither paths nor baseUrl.
	mapping *pathMapping
}

var _ importimpact.Reader[Import] = Reader{}

// Imports returns the specifiers the TypeScript source of file imports, in source order.
func (Reader) Imports(file string, source []byte) []Import {
	var imports []Import
	for _, specifier := range specifiers(source) {
		imports = append(imports, Import{From: file, Specifier: specifier})
	}
	return imports
}

// Resolver returns a function that gives the files TypeScript's bundler resolution finds among files for a specifier.
func (r Reader) Resolver(_ string, files []string) func(Import) []string {
	set := make(map[string]bool, len(files))
	for _, file := range files {
		set[file] = true
	}
	return resolver{files: set, extensions: r.extensions, mapping: r.mapping}.filesOf
}

// ForcesWhole reports whether rel is a runner configuration, which decides what every test run reads.
func (Reader) ForcesWhole(rel string) bool {
	base := path.Base(rel)
	return slices.ContainsFunc(runnerConfigNames, func(name string) bool { return strings.HasPrefix(base, name+".") })
}

// SelectsBelow reports whether a file selects every test file below it, which no TypeScript file does.
func (Reader) SelectsBelow(string) bool {
	return false
}

// TestSide reports whether rel is test-side,
// which it is when row names it a test file, or when it lies under a directory called test, tests or __tests__.
func (Reader) TestSide(row langtable.Row, rel string) bool {
	if row.IsTestFile(rel) {
		return true
	}
	return slices.ContainsFunc(strings.Split(path.Dir(rel), "/"), func(dir string) bool { return slices.Contains(testDirNames, dir) })
}

// DropsFile reports whether a file is one TypeScript's tools write: outside the row's tool paths they write none.
func (Reader) DropsFile(string) bool {
	return false
}

// DropsDir reports whether a directory is one TypeScript's tools write: outside the row's tool paths they write none.
func (Reader) DropsDir(string) bool {
	return false
}
