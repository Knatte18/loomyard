// assets.go finds the packages whose tests name a variable that a `//go:embed` directive fills from a changed file.

package impactset

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const embedDirective = "//go:embed "

// embedAssetTestPackages returns the import paths of the packages whose `_test.go` files name an embedding variable.
// That is a variable a `//go:embed` directive in another package's own files fills from one of the changed paths.
// Such a test pins the embedded file's content, and nothing in the import graph ties it to that file.
// A test file names the variable through its import of the embedding package.
// It uses the import's alias, or else the import path's last element.
// A deleted file counts by its old path.
// An error is a package directory that cannot be read or a Go file the parser rejects.
func embedAssetTestPackages(worktree string, graph moduleGraph, changedPaths []string) (map[string]bool, error) {
	embedded := map[string]map[string][]string{}
	changedVariables := map[string]map[string]bool{}
	for _, changedPath := range changedPaths {
		if strings.HasSuffix(changedPath, ".go") {
			continue
		}
		importPath, mapped, _ := packageOfPath(graph, changedPath)
		if !mapped {
			continue
		}
		owner := graph.byImportPath[importPath]
		if _, read := embedded[importPath]; !read {
			patterns, err := embedPatterns(worktree, owner.Dir)
			if err != nil {
				return nil, err
			}
			embedded[importPath] = patterns
		}
		relative := changedPath
		if owner.Dir != "." {
			relative = strings.TrimPrefix(changedPath, owner.Dir+"/")
		}
		for variable, patterns := range embedded[importPath] {
			if embedPatternsMatch(patterns, relative) {
				if changedVariables[importPath] == nil {
					changedVariables[importPath] = map[string]bool{}
				}
				changedVariables[importPath][variable] = true
			}
		}
	}

	consumers := map[string]bool{}
	for _, p := range graph.byImportPath {
		for ownerPath, variables := range changedVariables {
			if p.ImportPath == ownerPath || !slices.Contains(p.TestImports, ownerPath) {
				continue
			}
			names, err := testFilesNameVariable(worktree, p.Dir, ownerPath, variables)
			if err != nil {
				return nil, err
			}
			if names {
				consumers[p.ImportPath] = true
			}
		}
	}
	return consumers, nil
}

// embedPatterns returns the patterns of the `//go:embed` lines of each package-level variable.
// It reads the non-test Go files in dir.
// dir is worktree-relative and slash-separated.
func embedPatterns(worktree, dir string) (map[string][]string, error) {
	patterns := map[string][]string{}
	err := eachGoFile(worktree, dir, false, func(file *ast.File) {
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.VAR {
				continue
			}
			for _, spec := range gen.Specs {
				value := spec.(*ast.ValueSpec)
				doc := value.Doc
				if doc == nil && len(gen.Specs) == 1 {
					doc = gen.Doc
				}
				found := embedLinePatterns(doc)
				if len(found) == 0 {
					continue
				}
				for _, name := range value.Names {
					patterns[name.Name] = append(patterns[name.Name], found...)
				}
			}
		}
	})
	return patterns, err
}

// embedLinePatterns returns the patterns of every `//go:embed` line in doc, unquoted and without an `all:` prefix.
func embedLinePatterns(doc *ast.CommentGroup) []string {
	if doc == nil {
		return nil
	}
	var patterns []string
	for _, comment := range doc.List {
		line, ok := strings.CutPrefix(comment.Text, embedDirective)
		if !ok {
			continue
		}
		for _, field := range strings.Fields(line) {
			if unquoted, err := strconv.Unquote(field); err == nil {
				field = unquoted
			}
			patterns = append(patterns, strings.TrimPrefix(field, "all:"))
		}
	}
	return patterns
}

// embedPatternsMatch reports whether a `//go:embed` pattern names the package-relative file or a directory holding it.
func embedPatternsMatch(patterns []string, relative string) bool {
	for _, pattern := range patterns {
		for candidate := relative; candidate != "."; candidate = path.Dir(candidate) {
			if matched, _ := path.Match(pattern, candidate); matched {
				return true
			}
		}
	}
	return false
}

// testFilesNameVariable reports whether a `_test.go` file in dir names one of the variables.
// The file names one through its import of ownerPath.
// A blank or dot import names none.
func testFilesNameVariable(worktree, dir, ownerPath string, variables map[string]bool) (bool, error) {
	names := false
	err := eachGoFile(worktree, dir, true, func(file *ast.File) {
		if names {
			return
		}
		local := importName(file, ownerPath)
		if local == "" {
			return
		}
		ast.Inspect(file, func(node ast.Node) bool {
			selector, ok := node.(*ast.SelectorExpr)
			if !ok {
				return !names
			}
			if receiver, ok := selector.X.(*ast.Ident); ok && receiver.Name == local && variables[selector.Sel.Name] {
				names = true
			}
			return !names
		})
	})
	return names, err
}

// importName returns the name file refers to ownerPath by, or "" when the file does not import it by a usable name.
func importName(file *ast.File, ownerPath string) string {
	for _, spec := range file.Imports {
		imported, err := strconv.Unquote(spec.Path.Value)
		if err != nil || imported != ownerPath {
			continue
		}
		if spec.Name == nil {
			return path.Base(ownerPath)
		}
		if spec.Name.Name == "_" || spec.Name.Name == "." {
			return ""
		}
		return spec.Name.Name
	}
	return ""
}

// eachGoFile parses each Go file in dir with its comments and hands it to visit:
// the `_test.go` files when tests is set, and the other Go files otherwise.
// dir is worktree-relative and slash-separated.
func eachGoFile(worktree, dir string, tests bool, visit func(*ast.File)) error {
	absolute := filepath.Join(worktree, filepath.FromSlash(dir))
	entries, err := os.ReadDir(absolute)
	if err != nil {
		return fmt.Errorf("impactset: read %s: %w", dir, err)
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		// The go tool ignores files starting with "_" or ".", such as an editor lock file.
		if entry.IsDir() || strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".") ||
			!strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") != tests {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(absolute, name), nil, parser.ParseComments)
		if err != nil {
			return fmt.Errorf("impactset: parse %s: %w", path.Join(dir, name), err)
		}
		visit(file)
	}
	return nil
}
