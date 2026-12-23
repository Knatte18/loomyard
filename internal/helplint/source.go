// source.go reads the source files of a working tree and finds the packages, functions and scopes in them.

package helplint

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/impactset"
)

// sourceFile is one source file of a tree.
type sourceFile struct {
	// rel and dir are the worktree-relative slash paths of the file and its directory.
	rel, dir string
	data     []byte
	test     bool
	// parsed is nil until the file is parsed.
	parsed *ast.File
}

// sourceTree is the source files of a working tree, sorted by path.
type sourceTree struct {
	positions *token.FileSet
	files     []*sourceFile
	// modules maps the import path of each module in the tree to its worktree-relative directory.
	modules map[string]string
	// packages maps a directory to its package-level names, filled as they are asked for.
	packages map[string]packageNames
	// reading holds what the evaluation under way is reading.
	reading map[evaluated]bool
}

// packageNames are the package-level names of one package's non-test files.
type packageNames struct {
	values    map[string]declaredValue
	functions map[string]declaredFunction
}

// declaredValue is a package-level constant or variable with the expression that sets it.
type declaredValue struct {
	file  *sourceFile
	value ast.Expr
}

// declaredFunction is a package-level function, no method.
type declaredFunction struct {
	file     *sourceFile
	function *ast.FuncDecl
}

// readTree reads the files under root that end in one of extensions.
// It passes over fixture directories and those whose name opens with a dot or an underscore.
func readTree(root string, extensions []string) (*sourceTree, error) {
	tree := &sourceTree{positions: token.NewFileSet(), modules: map[string]string{}, packages: map[string]packageNames{}, reading: map[evaluated]bool{}}
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if entry.IsDir() {
			base := entry.Name()
			if name != root && (strings.Contains(base, "testdata") || strings.HasPrefix(base, ".") || strings.HasPrefix(base, "_")) {
				return filepath.SkipDir
			}
			if module := impactset.ModulePath(name); module != "" {
				tree.modules[module] = rel
			}
			return nil
		}
		extension := path.Ext(rel)
		if !entry.Type().IsRegular() || !slices.Contains(extensions, extension) {
			return nil
		}
		data, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		tree.files = append(tree.files, &sourceFile{
			rel: rel, dir: path.Dir(rel), data: data, test: strings.HasSuffix(strings.TrimSuffix(rel, extension), "_test"),
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the source files: %w", err)
	}
	return tree, nil
}

// parse returns file's syntax tree, parsed once.
func (t *sourceTree) parse(file *sourceFile) (*ast.File, error) {
	if file.parsed != nil {
		return file.parsed, nil
	}
	parsed, err := parser.ParseFile(t.positions, file.rel, file.data, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}
	file.parsed = parsed
	return parsed, nil
}

// place returns the `file:line` of position in file.
func (t *sourceTree) place(file *sourceFile, position token.Pos) string {
	return fmt.Sprintf("%s:%d", file.rel, t.positions.Position(position).Line)
}

// packageIn returns the package-level names of the package in dir.
// A file that does not parse adds none.
func (t *sourceTree) packageIn(dir string) packageNames {
	if names, read := t.packages[dir]; read {
		return names
	}
	names := packageNames{values: map[string]declaredValue{}, functions: map[string]declaredFunction{}}
	for _, file := range t.files {
		if file.dir != dir || file.test {
			continue
		}
		parsed, err := t.parse(file)
		if err != nil {
			continue
		}
		for _, decl := range parsed.Decls {
			switch decl := decl.(type) {
			case *ast.FuncDecl:
				if decl.Recv == nil {
					names.functions[decl.Name.Name] = declaredFunction{file: file, function: decl}
				}
			case *ast.GenDecl:
				for _, spec := range decl.Specs {
					value, isValue := spec.(*ast.ValueSpec)
					if !isValue || len(value.Values) != len(value.Names) {
						continue
					}
					for i, name := range value.Names {
						names.values[name.Name] = declaredValue{file: file, value: value.Values[i]}
					}
				}
			}
		}
	}
	t.packages[dir] = names
	return names
}

// importedPath returns the import path that expr, the qualifier of a selector in file, names.
func importedPath(file *sourceFile, expr ast.Expr) (string, bool) {
	qualifier, isIdent := expr.(*ast.Ident)
	if !isIdent {
		return "", false
	}
	for _, spec := range file.parsed.Imports {
		imported, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		name := path.Base(imported)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		if name == qualifier.Name {
			return imported, true
		}
	}
	return "", false
}

// importedDir returns the tree's directory of the package that expr, the qualifier of a selector in file, names.
// A package outside the tree's modules has none.
func (t *sourceTree) importedDir(file *sourceFile, expr ast.Expr) (string, bool) {
	imported, found := importedPath(file, expr)
	if !found {
		return "", false
	}
	dir, longest := "", 0
	for module, rel := range t.modules {
		if len(module) <= longest || (imported != module && !strings.HasPrefix(imported, module+"/")) {
			continue
		}
		dir, longest = path.Join(rel, strings.TrimPrefix(imported, module)), len(module)
	}
	return dir, longest > 0
}

// inspectScopes calls visit on each node of file with the functions that enclose it, outermost first.
func inspectScopes(file *ast.File, visit func(node ast.Node, functions []ast.Node)) {
	var open, functions []ast.Node
	ast.Inspect(file, func(node ast.Node) bool {
		if node == nil {
			closed := open[len(open)-1]
			open = open[:len(open)-1]
			if isFunction(closed) {
				functions = functions[:len(functions)-1]
			}
			return true
		}
		visit(node, slices.Clone(functions))
		open = append(open, node)
		if isFunction(node) {
			functions = append(functions, node)
		}
		return true
	})
}

// isFunction reports whether node declares a function or is a function literal.
func isFunction(node ast.Node) bool {
	switch node.(type) {
	case *ast.FuncDecl, *ast.FuncLit:
		return true
	}
	return false
}

// functionParts returns the type and the body of function, a declaration or a literal.
// A declaration without a body has a nil one.
func functionParts(function ast.Node) (*ast.FuncType, *ast.BlockStmt) {
	if declared, isDeclared := function.(*ast.FuncDecl); isDeclared {
		return declared.Type, declared.Body
	}
	literal := function.(*ast.FuncLit)
	return literal.Type, literal.Body
}

// parameterNames returns the names of function's parameters in order, "" for an unnamed one.
func parameterNames(function ast.Node) []string {
	signature, _ := functionParts(function)
	var names []string
	for _, field := range signature.Params.List {
		if len(field.Names) == 0 {
			names = append(names, "")
		}
		for _, name := range field.Names {
			names = append(names, name.Name)
		}
	}
	return names
}

// parameterFunction returns the innermost of functions with a parameter that expr names, nil when none has one.
func parameterFunction(expr ast.Expr, functions []ast.Node) ast.Node {
	for _, function := range slices.Backward(functions) {
		parameters := parameterNames(function)
		named := false
		ast.Inspect(expr, func(node ast.Node) bool {
			if ident, isIdent := node.(*ast.Ident); isIdent && slices.Contains(parameters, ident.Name) {
				named = true
			}
			return !named
		})
		if named {
			return function
		}
	}
	return nil
}

// literalNames maps each function literal of file that a variable is set to, to the variable's name.
func literalNames(file *ast.File) map[ast.Node]string {
	names := map[ast.Node]string{}
	ast.Inspect(file, func(node ast.Node) bool {
		assignment, isAssignment := node.(*ast.AssignStmt)
		if !isAssignment || len(assignment.Lhs) != len(assignment.Rhs) {
			return true
		}
		for i, value := range assignment.Rhs {
			literal, isLiteral := value.(*ast.FuncLit)
			name, isIdent := assignment.Lhs[i].(*ast.Ident)
			if isLiteral && isIdent {
				names[literal] = name.Name
			}
		}
		return true
	})
	return names
}

// functionName returns the name function is called by, "" for a literal that no variable of literals holds.
func functionName(function ast.Node, literals map[ast.Node]string) string {
	if declared, isDeclared := function.(*ast.FuncDecl); isDeclared {
		return declared.Name.Name
	}
	return literals[function]
}
