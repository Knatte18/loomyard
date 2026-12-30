// typeslisting.go loads type-checked packages from a go list run in a gate tent:
// the go command compiles the packages there, and this process parses and type-checks what it listed.

package planglyph

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/tentrun"
	"golang.org/x/tools/go/gcexportdata"
	"golang.org/x/tools/go/packages"
)

// listingPipeDelay bounds the wait for the output of a listing whose process has ended.
const listingPipeDelay = 10 * time.Second

// listedPackage is one package of a go list answer.
type listedPackage struct {
	ImportPath string
	Name       string
	Dir        string
	// Export is the file of the package's export data, empty when it did not compile.
	Export    string
	GoFiles   []string
	CgoFiles  []string
	ImportMap map[string]string
	DepOnly   bool
	Module    *struct{ GoVersion string }
	Error     *struct{ Err string }
}

// loadInTent returns the packages patterns match under root, test variants included.
// Each has Fset, Syntax, TypesInfo and Errors set.
// go list runs in tent with env and buildTags, and ctx bounds it.
// A listed file that cannot be read fails the load.
func loadInTent(ctx context.Context, tent *tentrun.Tent, root string, env []string, buildTags string, patterns []string) ([]*packages.Package, error) {
	listed, err := listInTent(ctx, tent, root, env, buildTags, patterns)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]listedPackage, len(listed))
	for _, p := range listed {
		byID[p.ImportPath] = p
	}

	fset := token.NewFileSet()
	var loaded []*packages.Package
	for _, p := range listed {
		// The synthesized main package of a test binary holds no file of the worktree.
		if p.DepOnly || (p.Name == "main" && strings.HasSuffix(p.ImportPath, ".test")) {
			continue
		}
		check := &listedCheck{fset: fset, byID: byID, imported: map[string]*types.Package{}, checking: map[string]bool{}}
		checked, err := check.fromSource(p)
		if err != nil {
			return nil, err
		}
		loaded = append(loaded, checked)
	}
	return loaded, nil
}

// listInTent returns what go list, run in tent, answers for patterns and everything they depend on.
func listInTent(ctx context.Context, tent *tentrun.Tent, root string, env []string, buildTags string, patterns []string) ([]listedPackage, error) {
	args := append([]string{"list", "-e",
		"-json=ImportPath,Name,Dir,Export,GoFiles,CgoFiles,ImportMap,DepOnly,Module,Error",
		"-export", "-test", "-deps", buildTags, "--"}, patterns...)
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = root
	cmd.Env = append(env, "PWD="+root)
	cmd.WaitDelay = listingPipeDelay
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	stay, err := tent.Enter(ctx, cmd)
	if err != nil {
		return nil, err
	}
	logger.Info("planglyph: spawning go list in the gate tent", "worktree_root", root)
	err = stay.End(cmd.Run())
	logger.Info("planglyph: go list in the gate tent ended", "worktree_root", root, "error", err)
	if err != nil {
		return nil, fmt.Errorf("go list in the gate tent: %w: %s", err, strings.TrimSpace(stderr.String()))
	}

	var listed []listedPackage
	for decoder := json.NewDecoder(&stdout); ; {
		var p listedPackage
		if err := decoder.Decode(&p); errors.Is(err, io.EOF) {
			return listed, nil
		} else if err != nil {
			return nil, fmt.Errorf("read the answer of go list in the gate tent: %w", err)
		}
		listed = append(listed, p)
	}
}

// listedCheck type-checks one listed package and, from source too, the dependencies of it that did not compile.
// Every other import is read from export data.
type listedCheck struct {
	fset     *token.FileSet
	byID     map[string]listedPackage
	imported map[string]*types.Package
	// checking holds the IDs of the dependencies being checked from source, which an import cycle would reach again.
	checking map[string]bool
	// unreadable is the first file that go list named and that could not be read.
	unreadable error
}

// fromSource parses and type-checks the Go files of p.
// What go list, the parser and the type checker report about p stands in the answer's Errors.
// The files that import C are checked as they stand, so what they take from C has no type.
func (c *listedCheck) fromSource(p listedPackage) (*packages.Package, error) {
	pkg := &packages.Package{
		ID:        p.ImportPath,
		PkgPath:   packagePathOf(p.ImportPath),
		Fset:      c.fset,
		TypesInfo: &types.Info{Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}},
	}
	if p.Error != nil {
		pkg.Errors = append(pkg.Errors, packages.Error{Msg: p.Error.Err, Kind: packages.ListError})
	}
	for _, file := range slices.Concat(p.GoFiles, p.CgoFiles) {
		if !filepath.IsAbs(file) {
			file = filepath.Join(p.Dir, file)
		}
		source, err := os.ReadFile(file)
		if err != nil {
			return nil, fmt.Errorf("read a file go list named: %w", err)
		}
		syntax, err := parser.ParseFile(c.fset, file, source, parser.AllErrors)
		var parseErrors scanner.ErrorList
		if errors.As(err, &parseErrors) {
			for _, e := range parseErrors {
				pkg.Errors = append(pkg.Errors, packages.Error{Pos: e.Pos.String(), Msg: e.Msg, Kind: packages.ParseError})
			}
		}
		if syntax != nil {
			pkg.Syntax = append(pkg.Syntax, syntax)
		}
	}

	config := types.Config{
		Importer:    importerFunc(func(path string) (*types.Package, error) { return c.importOf(p, path) }),
		Sizes:       types.SizesFor("gc", runtime.GOARCH),
		FakeImportC: true,
		Error: func(err error) {
			pkg.Errors = append(pkg.Errors, packages.Error{Msg: err.Error(), Kind: packages.TypeError})
		},
	}
	if p.Module != nil && p.Module.GoVersion != "" {
		config.GoVersion = "go" + p.Module.GoVersion
	}
	// Every type error reaches config.Error, and the answer keeps what could be checked.
	pkg.Types, _ = config.Check(pkg.PkgPath, c.fset, pkg.Syntax, pkg.TypesInfo)
	if c.unreadable != nil {
		return nil, c.unreadable
	}
	return pkg, nil
}

// importOf returns the package that p imports as path.
func (c *listedCheck) importOf(p listedPackage, path string) (*types.Package, error) {
	if path == "unsafe" {
		return types.Unsafe, nil
	}
	id := path
	if mapped, ok := p.ImportMap[path]; ok {
		id = mapped
	}
	listed, ok := c.byID[id]
	if !ok {
		return nil, fmt.Errorf("go list named no package for %q", path)
	}
	pkgPath := packagePathOf(id)
	if pkg := c.imported[pkgPath]; pkg != nil && pkg.Complete() {
		return pkg, nil
	}
	if listed.Export != "" {
		pkg, err := c.fromExportData(listed.Export, pkgPath)
		if err != nil && c.unreadable == nil {
			c.unreadable = fmt.Errorf("read the export data go list named for %q: %w", path, err)
		}
		return pkg, err
	}
	if c.checking[id] {
		return nil, fmt.Errorf("import cycle through %q", path)
	}
	c.checking[id] = true
	defer delete(c.checking, id)
	checked, err := c.fromSource(listed)
	if err != nil {
		return nil, err
	}
	c.imported[pkgPath] = checked.Types
	return checked.Types, nil
}

// fromExportData returns the package of path from the export data file.
func (c *listedCheck) fromExportData(file, path string) (*types.Package, error) {
	opened, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer opened.Close()
	reader, err := gcexportdata.NewReader(opened)
	if err != nil {
		return nil, err
	}
	return gcexportdata.Read(reader, c.fset, c.imported, path)
}

// packagePathOf returns the package path of a go list import path, without the test binary a variant names.
func packagePathOf(importPath string) string {
	path, _, _ := strings.Cut(importPath, " [")
	return path
}

// importerFunc is a function that serves as a types.Importer.
type importerFunc func(path string) (*types.Package, error)

// Import implements types.Importer.
func (f importerFunc) Import(path string) (*types.Package, error) { return f(path) }
