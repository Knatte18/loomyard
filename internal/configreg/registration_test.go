// registration_test.go — membership oracle for the module registry.

package configreg

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	modulePrefix     = "github.com/Knatte18/loomyard/"
	templateIdentity = "ConfigTemplate"
	specIdentity     = "ConfigSpec"
	minScannedFiles  = 100
)

//lym:guard
func TestRegistration_MatchesDeclarers(t *testing.T) {
	tiergate.Require(t, 0)
	declared := map[string]bool{}
	scanned := scankit.Walk(t, scankit.Options{Roots: []string{"internal"}}, func(f *scankit.File) {
		file := f.AST(t, parser.SkipObjectResolution)
		if declaresConfigTemplate(file) {
			declared[path.Dir(f.Rel)] = true
		}
	})
	scankit.RequireFloor(t, scanned, minScannedFiles, "production files under internal/")

	registered := registeredPackages(t)

	for dir := range declared {
		if !registered[dir] {
			t.Errorf("%s declares %s but Modules() does not register it", dir, templateIdentity)
		}
	}
	for dir := range registered {
		if !declared[dir] {
			t.Errorf("Modules() references %s.%s but the package declares no %s", dir, specIdentity, templateIdentity)
		}
	}
}

// declaresConfigTemplate reports whether file declares ConfigTemplate at package level:
// as a function without a receiver, a variable or a constant.
func declaresConfigTemplate(file *ast.File) bool {
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Recv == nil && d.Name.Name == templateIdentity {
				return true
			}
		case *ast.GenDecl:
			if d.Tok != token.VAR && d.Tok != token.CONST {
				continue
			}
			for _, spec := range d.Specs {
				for _, name := range spec.(*ast.ValueSpec).Names {
					if name.Name == templateIdentity {
						return true
					}
				}
			}
		}
	}
	return false
}

// registeredPackages returns the module-relative directory of every package whose ConfigSpec is registered.
// A spec carries its package's template.
// It is registered when configreg.go's Modules() references it or shuttleengines.go's registry holds it.
// An engine's config module reaches Modules() through that registry.
func registeredPackages(t *testing.T) map[string]bool {
	t.Helper()
	registered := map[string]bool{}
	found := map[string]bool{}
	registrars := []struct {
		root, file string
	}{
		{"internal/configreg", "configreg.go"},
		{"internal/shuttleengines", "shuttleengines.go"},
	}
	for _, registrar := range registrars {
		scankit.Walk(t, scankit.Options{Roots: []string{registrar.root}, Shallow: true}, func(f *scankit.File) {
			if path.Base(f.Rel) != registrar.file {
				return
			}
			found[registrar.file] = true
			file := f.AST(t, 0)
			importPaths := map[string]string{}
			for _, imp := range file.Imports {
				p, err := strconv.Unquote(imp.Path.Value)
				if err != nil {
					t.Fatalf("%s: bad import %s: %v", registrar.file, imp.Path.Value, err)
				}
				name := path.Base(p)
				if imp.Name != nil {
					name = imp.Name.Name
				}
				importPaths[name] = p
			}
			for _, decl := range file.Decls {
				// configreg.go lists specs in Modules();
				// shuttleengines.go holds them in its registry, a package-level var.
				switch d := decl.(type) {
				case *ast.FuncDecl:
					if registrar.file != "configreg.go" || d.Recv != nil || d.Name.Name != "Modules" {
						continue
					}
					collectSpecPackages(t, d.Body, importPaths, registered)
				case *ast.GenDecl:
					if registrar.file != "shuttleengines.go" || d.Tok != token.VAR {
						continue
					}
					collectSpecPackages(t, d, importPaths, registered)
				}
			}
		})
	}
	for _, registrar := range registrars {
		if !found[registrar.file] {
			t.Fatalf("%s not found", registrar.file)
		}
	}
	if len(registered) == 0 {
		t.Fatal("Modules() references no ConfigSpec")
	}
	return registered
}

// collectSpecPackages records into registered the package of every ConfigSpec selector under root.
// importPaths maps each import name in root's file to its import path.
func collectSpecPackages(t *testing.T, root ast.Node, importPaths map[string]string, registered map[string]bool) {
	t.Helper()
	ast.Inspect(root, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != specIdentity {
			return true
		}
		ident, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		p, ok := importPaths[ident.Name]
		if !ok || !strings.HasPrefix(p, modulePrefix) {
			t.Errorf("registry references %s.%s, which is not a module-local import", ident.Name, specIdentity)
			return true
		}
		registered[strings.TrimPrefix(p, modulePrefix)] = true
		return true
	})
}
