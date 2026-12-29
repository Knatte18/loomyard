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

// mocksDirName is the directory vitest loads a mocked module's stand-in from, by the module's place and name alone.
const mocksDirName = "__mocks__"

// testDirNames are the names of the directories whose every file is on the test side of a diff.
var testDirNames = []string{"test", "tests", "__tests__", importimpact.SnapshotDirName, mocksDirName}

// NodeModulesDirName is the directory npm installs a project's packages in, beside its package.json.
const NodeModulesDirName = "node_modules"

// Import is one module specifier or glob pattern a TypeScript file names, with the file that names it.
type Import struct {
	// From is the importing file's slash path from the root of the scanned tree.
	From string
	// Specifier is the module specifier or the pattern as the file spells it.
	Specifier string
	// Glob is set when Specifier is a pattern of an `import.meta.glob(...)` call.
	Glob bool
}

// Reader is TypeScript's import reader.
// Its specifiers are the modules a file's import and export statements name, and those its loading calls name.
// Such calls are `import(...)`, `require(...)`, `vi.importActual(...)`, `vi.importMock(...)` and `import.meta.glob(...)`.
// The zero Reader resolves only relative specifiers, tried as written and through extension substitution.
type Reader struct {
	// extensions are the row's source extensions a specifier's path is tried with.
	extensions []string
	// mapping is what a bare specifier resolves through; nil for a tree whose tsconfig sets neither paths nor baseUrl.
	mapping *pathMapping
}

var _ importimpact.Reader[Import] = Reader{}

// Imports returns the module specifiers of the TypeScript source of file, in source order, and then its glob patterns.
func (Reader) Imports(file string, source []byte) []Import {
	tokens := tokenList(lex(source))
	var imports []Import
	for _, specifier := range tokens.specifiers() {
		imports = append(imports, Import{From: file, Specifier: specifier})
	}
	for _, pattern := range tokens.globPatterns() {
		imports = append(imports, Import{From: file, Specifier: pattern, Glob: true})
	}
	return imports
}

// Resolver returns a function that gives the files TypeScript's bundler resolution finds among files for a specifier.
// For a glob pattern it gives at least the files that match.
func (r Reader) Resolver(_ string, files []string) func(Import) []string {
	set := make(map[string]bool, len(files))
	for _, file := range files {
		set[file] = true
	}
	return resolver{files: set, extensions: r.extensions, mapping: r.mapping}.filesOf
}

// ForcesWhole reports whether rel is a runner configuration or lies below a `__mocks__` directory.
// The first decides what every test run reads, and a test loads the second without naming it.
func (Reader) ForcesWhole(rel string) bool {
	base := path.Base(rel)
	return slices.Contains(strings.Split(path.Dir(rel), "/"), mocksDirName) || slices.ContainsFunc(runnerConfigNames, func(name string) bool { return strings.HasPrefix(base, name+".") })
}

// SelectsBelow reports whether a file selects every test file below it, which no TypeScript file does.
func (Reader) SelectsBelow(string) bool {
	return false
}

// TestSide reports whether rel is test-side: row names it a test file, or it lies under a directory only tests use.
// Such a directory is called test, tests, __tests__, __snapshots__ or __mocks__.
func (Reader) TestSide(row langtable.Row, rel string) bool {
	if row.IsTestFile(rel) {
		return true
	}
	return slices.ContainsFunc(strings.Split(path.Dir(rel), "/"), func(dir string) bool { return slices.Contains(testDirNames, dir) })
}

// DropsFile reports false for every file: the row's tool paths and ignore rules keep tool output from counting as source.
func (Reader) DropsFile(string) bool {
	return false
}

// DropsDir reports false for every directory:
// the row's tool paths and ignore rules keep tool output from counting as source.
func (Reader) DropsDir(string) bool {
	return false
}
