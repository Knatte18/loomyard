// changedtests.go finds the test functions a diff adds or changes, from the file contents of both sides of the diff.

package testreach

import (
	"go/ast"
	"maps"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/impactset"
)

// testFuncPrefix opens the name of every function `go test` runs as a test.
const testFuncPrefix = "Test"

// testMainName is the one Test-prefixed function `go test` runs as the binary's main, never as a test.
const testMainName = "TestMain"

// Module names the Go module whose test files a diff is read in.
type Module struct {
	// Dir is the absolute root directory of the module.
	Dir string
	// Rel is the module's worktree-relative slash path, empty or "." for a module at the worktree root.
	Rel string
	// Path is the module's import path.
	Path string
}

// FileSet maps a worktree-relative slash path to the contents of the file at that path.
type FileSet map[string][]byte

// ChangedTest is one test function a diff adds or changes.
type ChangedTest struct {
	// Package is the import path of the directory that holds the test's file; an external test package shares it.
	Package string
	// File is the base name of the test's file.
	File string
	Name string
	// New is set when the base side holds no test the test matches.
	New bool
}

// Sources are the files of one side of a diff that its tests are read from.
type Sources struct {
	// Tests holds the test files of every package whose tests are compared.
	Tests FileSet
	// Helpers holds, by import path, the non-test Go files of each package a test may reach through an import.
	Helpers map[string]FileSet
}

// declaredTest is one test function declaration of one side, with its declaration text.
// The text also holds that of each declaration it reaches.
type declaredTest struct {
	pkg, file, name string
	text            string
}

// ChangedTests returns the test functions of head that are new or whose declaration text differs from base.
// The declarations of its package's test files that a test names, directly or through others, are part of its text,
// so a row added to a table in a helper changes the tests that reach the helper.
// So are the declarations of the helper packages it reaches.
// A test reaches one through the name its file imports the package under.
// After a dot import, and inside that package, it reaches one by name alone.
// A method of a type that a test file of the package or a helper package declares needs that type to be named too.
// The result is sorted by package and name.
// A test function is a top-level function of a `_test.go` file of the module.
// Its name is `Test` and a suffix that opens with no lower-case letter, as `go test` names one; TestMain is none.
// A test is matched across the sets by package and name, whatever its file.
// A test moved verbatim to another file is therefore unchanged.
// A name that either side declares in more than one file of its package is matched by package, file and name instead.
// A test only base holds is no changed test.
// A test file outside the module, or under testdata or a directory opening with "." or "_", is passed over.
func ChangedTests(module Module, base, head Sources) ([]ChangedTest, error) {
	baseTests, err := declaredTests(module, base)
	if err != nil {
		return nil, err
	}
	headTests, err := declaredTests(module, head)
	if err != nil {
		return nil, err
	}
	ambiguous := ambiguousNames(baseTests, headTests)
	baseByID := map[string]declaredTest{}
	for _, fn := range baseTests {
		baseByID[matchID(fn, ambiguous)] = fn
	}
	var changed []ChangedTest
	for _, fn := range headTests {
		before, found := baseByID[matchID(fn, ambiguous)]
		if found && before.text == fn.text {
			continue
		}
		changed = append(changed, ChangedTest{Package: fn.pkg, File: fn.file, Name: fn.name, New: !found})
	}
	slices.SortStableFunc(changed, func(a, b ChangedTest) int {
		if c := strings.Compare(a.Package, b.Package); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	return changed, nil
}

// matchID returns the text that matches a test to the same test of the other side.
func matchID(fn declaredTest, ambiguous map[string]bool) string {
	nameID := fn.pkg + "|" + fn.name
	if ambiguous[nameID] {
		return fn.pkg + "|" + fn.file + "|" + fn.name
	}
	return nameID
}

// ambiguousNames returns the package-and-name texts that either side declares in more than one file.
func ambiguousNames(sides ...[]declaredTest) map[string]bool {
	ambiguous := map[string]bool{}
	for _, side := range sides {
		files := map[string]string{}
		for _, fn := range side {
			nameID := fn.pkg + "|" + fn.name
			if file, seen := files[nameID]; seen && file != fn.file {
				ambiguous[nameID] = true
			}
			files[nameID] = fn.file
		}
	}
	return ambiguous
}

// declaredTests returns the test functions of the test files of sources that lie in the module, in path order.
func declaredTests(module Module, sources Sources) ([]declaredTest, error) {
	helpers, err := parseHelpers(sources.Helpers)
	if err != nil {
		return nil, err
	}
	var tests []declaredTest
	// named holds, per test, the names its declaration holds.
	var named [][]string
	packages := map[string]*packageDeclarations{}
	for _, name := range slices.Sorted(maps.Keys(sources.Tests)) {
		pkg, ok := testFileImportPath(module, name)
		if !ok {
			continue
		}
		parsed, textOf, err := parseSource(name, sources.Tests[name])
		if err != nil {
			return nil, err
		}
		scope := helpers.scopeOf(parsed, pkg)
		namesOf := func(node ast.Node) []string {
			qualified, _ := scope.references(node)
			return append(identifiersIn(node), qualified...)
		}
		if packages[pkg] == nil {
			packages[pkg] = &packageDeclarations{types: map[string]bool{}}
		}
		for _, decl := range parsed.Decls {
			packages[pkg].add(decl, textOf, namesOf)
			if fn, isFunc := decl.(*ast.FuncDecl); isFunc && isTestFunc(fn) {
				tests = append(tests, declaredTest{pkg: pkg, file: path.Base(name), name: fn.Name.Name, text: textOf(fn)})
				named = append(named, slices.DeleteFunc(namesOf(fn), func(ident string) bool { return ident == fn.Name.Name }))
			}
		}
	}
	reachable := map[string]impactset.Declarations{}
	for pkg, declared := range packages {
		reachable[pkg] = declared.byName()
		for _, declaration := range helpers.declarations {
			reachable[pkg].Add(declaration)
		}
	}
	for i := range tests {
		tests[i].text += "\n" + reachable[tests[i].pkg].ReachedText(named[i])
	}
	return tests, nil
}

// packageDeclarations are top-level declarations of one package.
type packageDeclarations struct {
	all []impactset.Declaration
	// types are the names of the types among them.
	types map[string]bool
}

// add adds what decl declares.
// textOf gives a node's source text, and namesOf the names it holds.
func (p *packageDeclarations) add(decl ast.Decl, textOf func(node ast.Node) string, namesOf func(node ast.Node) []string) {
	addNode := func(name, owner string, node ast.Node) {
		p.all = append(p.all, impactset.Declaration{Name: name, Owner: owner, Text: textOf(node), Names: namesOf(node)})
	}
	switch decl := decl.(type) {
	case *ast.GenDecl:
		for _, spec := range decl.Specs {
			switch spec := spec.(type) {
			case *ast.ValueSpec:
				for _, ident := range spec.Names {
					addNode(ident.Name, "", spec)
				}
			case *ast.TypeSpec:
				p.types[spec.Name.Name] = true
				addNode(spec.Name.Name, "", spec)
			}
		}
	case *ast.FuncDecl:
		addNode(decl.Name.Name, receiverType(decl), decl)
	}
}

// byName returns the declarations by name.
// A method whose receiver's type is not among them has no owner, since a test may use that type without naming it.
func (p *packageDeclarations) byName() impactset.Declarations {
	declarations := impactset.Declarations{}
	for _, declaration := range p.all {
		if !p.types[declaration.Owner] {
			declaration.Owner = ""
		}
		declarations.Add(declaration)
	}
	return declarations
}

// receiverType returns the name of the type fn is a method of, empty for a function.
func receiverType(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return ""
	}
	expr := fn.Recv.List[0].Type
	for {
		switch typed := expr.(type) {
		case *ast.StarExpr:
			expr = typed.X
		case *ast.ParenExpr:
			expr = typed.X
		case *ast.IndexExpr:
			expr = typed.X
		case *ast.IndexListExpr:
			expr = typed.X
		case *ast.Ident:
			return typed.Name
		default:
			return ""
		}
	}
}

// identifiersIn returns the identifiers under node, the blank one left out.
func identifiersIn(node ast.Node) []string {
	var names []string
	ast.Inspect(node, func(n ast.Node) bool {
		if ident, isIdent := n.(*ast.Ident); isIdent && ident.Name != "_" {
			names = append(names, ident.Name)
		}
		return true
	})
	return names
}

// testFileImportPath returns the import path of the directory that holds a test file.
// name is the file's worktree-relative slash path.
// It reports false for a file that is no test file of the module.
// It also reports false for a test file under testdata or a directory opening with "." or "_".
func testFileImportPath(module Module, name string) (string, bool) {
	if !strings.HasSuffix(name, "_test.go") {
		return "", false
	}
	rel := name
	if module.Rel != "" && module.Rel != "." {
		var inside bool
		if rel, inside = strings.CutPrefix(name, module.Rel+"/"); !inside {
			return "", false
		}
	}
	dir := path.Dir(rel)
	if dir == "." {
		return module.Path, true
	}
	for _, segment := range strings.Split(dir, "/") {
		if segment == "testdata" || strings.HasPrefix(segment, ".") || strings.HasPrefix(segment, "_") {
			return "", false
		}
	}
	return module.Path + "/" + dir, true
}

// isTestFunc reports whether fn is a function `go test` runs as a test: no receiver,
// and a name of `Test` and a suffix that opens with no lower-case letter, bar TestMain.
func isTestFunc(fn *ast.FuncDecl) bool {
	if fn.Recv != nil || fn.Name.Name == testMainName {
		return false
	}
	suffix, isTest := strings.CutPrefix(fn.Name.Name, testFuncPrefix)
	if !isTest {
		return false
	}
	first, _ := utf8.DecodeRuneInString(suffix)
	return suffix == "" || !unicode.IsLower(first)
}
