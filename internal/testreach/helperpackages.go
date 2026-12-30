// helperpackages.go reads the declarations of the packages a test may reach through an import.
// Each is known by its package's import path and its name.

package testreach

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"slices"
	"strconv"

	"github.com/Knatte18/loomyard/internal/impactset"
)

// helperPackages are the packages a test may reach through an import.
type helperPackages struct {
	// names holds each package's clause name by import path.
	names        map[string]string
	declarations []impactset.Declaration
}

// parseHelpers reads the non-test files of each package of files, which is keyed by import path.
// A declaration and each use of one in another of these files are known by import path and name, never by name alone.
// A method is known by its name, and reached only where its receiver's type is.
func parseHelpers(files map[string]FileSet) (helperPackages, error) {
	type parsedFile struct {
		pkg    string
		syntax *ast.File
		textOf func(node ast.Node) string
	}
	helpers := helperPackages{names: map[string]string{}}
	var parsed []parsedFile
	for _, pkg := range slices.Sorted(maps.Keys(files)) {
		for _, name := range slices.Sorted(maps.Keys(files[pkg])) {
			syntax, textOf, err := parseSource(name, files[pkg][name])
			if err != nil {
				return helperPackages{}, err
			}
			// A command that a build constraint leaves out may share a package's directory, and no import names it.
			if syntax.Name.Name != "main" {
				helpers.names[pkg] = syntax.Name.Name
			}
			parsed = append(parsed, parsedFile{pkg: pkg, syntax: syntax, textOf: textOf})
		}
	}
	// Every package's clause name is needed before any file's imports can be read.
	for _, file := range parsed {
		scope := helpers.scopeOf(file.syntax, file.pkg)
		declared := packageDeclarations{types: map[string]bool{}}
		for _, decl := range file.syntax.Decls {
			declared.add(decl, file.textOf, func(node ast.Node) []string {
				qualified, selected := scope.references(node)
				return append(qualified, selected...)
			})
		}
		for _, declaration := range declared.all {
			if declaration.Owner == "" {
				declaration.Name = qualifiedName(file.pkg, declaration.Name)
			} else {
				declaration.Owner = qualifiedName(file.pkg, declaration.Owner)
			}
			helpers.declarations = append(helpers.declarations, declaration)
		}
	}
	return helpers, nil
}

// parseSource parses the Go file name holding source.
// It also returns a function that gives the source text of one of the file's nodes.
func parseSource(name string, source []byte) (*ast.File, func(node ast.Node) string, error) {
	fset := token.NewFileSet()
	syntax, err := parser.ParseFile(fset, name, source, parser.SkipObjectResolution)
	if err != nil {
		return nil, nil, fmt.Errorf("parse %s: %w", name, err)
	}
	file := fset.File(syntax.Pos())
	return syntax, func(node ast.Node) string {
		return string(source[file.Offset(node.Pos()):file.Offset(node.End())])
	}, nil
}

// qualifiedName returns the key of the declaration name of the package at importPath.
// It never equals an identifier.
func qualifiedName(importPath, name string) string {
	return importPath + "." + name
}

// fileScope tells which helper packages the names of one file may stand for.
type fileScope struct {
	// imports holds the import path of each helper package the file imports by the name it imports it under.
	imports map[string]string
	// bare are the helper packages whose declarations a name alone reaches: dot imports and the file's own package.
	bare []string
}

// scopeOf returns the scope of file, which lies in the directory of the package at the import path own.
func (h helperPackages) scopeOf(file *ast.File, own string) fileScope {
	scope := fileScope{imports: map[string]string{}}
	if name, isHelper := h.names[own]; isHelper && file.Name.Name == name {
		scope.bare = append(scope.bare, own)
	}
	for _, spec := range file.Imports {
		imported, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		name, isHelper := h.names[imported]
		if !isHelper {
			continue
		}
		if spec.Name != nil {
			name = spec.Name.Name
		}
		switch name {
		case "_":
		case ".":
			scope.bare = append(scope.bare, imported)
		default:
			scope.imports[name] = imported
		}
	}
	return scope
}

// references returns the keys of the helper declarations that node may name, and every name node selects.
func (s fileScope) references(node ast.Node) (qualified, selected []string) {
	var visit func(n ast.Node) bool
	visit = func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			selected = append(selected, n.Sel.Name)
			if operand, isIdent := n.X.(*ast.Ident); isIdent {
				// A local variable may hide the import's name, so the selected name may still be a method's.
				if imported, isImport := s.imports[operand.Name]; isImport {
					qualified = append(qualified, qualifiedName(imported, n.Sel.Name))
					return false
				}
			}
			ast.Inspect(n.X, visit)
			return false
		case *ast.Ident:
			for _, pkg := range s.bare {
				qualified = append(qualified, qualifiedName(pkg, n.Name))
			}
		}
		return true
	}
	ast.Inspect(node, visit)
	return qualified, selected
}
