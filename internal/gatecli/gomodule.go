// gomodule.go reads the Go module a hub's tiers build and the source trees of a worktree and of a commit.
// It tells a module's packages from the rest of a tree by their worktree-relative paths.
// It also finds the packages that serve tests alone.

package gatecli

import (
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/testreach"
	"github.com/Knatte18/lymnet/farmcaller"
)

// errNoGoModule is the cause of goModuleOf's error when the hub declares no tier whose row takes Go's extras.
// It is so too when the tier's dir inside the worktree holds no go.mod.
var errNoGoModule = errors.New("no Go module is known")

// goModFile is the file that makes a directory a Go module.
const goModFile = "go.mod"

// outsideGoModules returns a function that reports whether a path of the worktree at root can count for no Go package:
// it is inert, or source of another language that no Go module holds.
func outsideGoModules(cfg gateslot.Config, root string) func(rel string) bool {
	rules := pathRules(cfg, root)
	return func(rel string) bool {
		return rules.IsInert(rel) || rules.IsForeign(rel) && !impactset.UnderManifest(root, rel, goModFile)
	}
}

// sourceTree reads the files of one tree: the working tree, or the tree a commit stores.
type sourceTree interface {
	// file returns the worktree-relative slash path rel as the tree holds it, and whether the tree holds it.
	file(rel string) ([]byte, bool, error)
	// goFiles returns the names of the Go files directly in the worktree-relative slash directory dir, sorted.
	// A directory the tree lacks holds none.
	goFiles(dir string) ([]string, error)
}

// workingTree is the working tree of the worktree at root, untracked files included.
type workingTree struct {
	root string
}

func (w workingTree) file(rel string) ([]byte, bool, error) {
	data, err := os.ReadFile(filepath.Join(w.root, filepath.FromSlash(rel)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

func (w workingTree) goFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(w.root, filepath.FromSlash(dir)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".go") {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

// commitTree is the tree the commit rev stores in the worktree's code checkout.
type commitTree struct {
	fabric *fabricengine.Fabric
	rev    string
}

func (c commitTree) file(rel string) ([]byte, bool, error) {
	return c.fabric.CodeFileAt(c.rev, rel)
}

func (c commitTree) goFiles(dir string) ([]string, error) {
	names, err := c.fabric.CodeDirAt(c.rev, dir)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(names, func(name string) bool { return !strings.HasSuffix(name, ".go") }), nil
}

// inModule reports whether the worktree-relative slash directory dir is the module's root at moduleRel or lies under it.
func inModule(moduleRel, dir string) bool {
	return moduleRel == "." || dir == moduleRel || strings.HasPrefix(dir, moduleRel+"/")
}

// isModulePackage reports whether the worktree-relative slash directory dir is a package of the module at moduleRel.
// Its path in the module has no segment named testdata and no segment that opens with a dot or an underscore.
func isModulePackage(moduleRel, dir string) bool {
	if !inModule(moduleRel, dir) {
		return false
	}
	pkg := modulePackageOf(moduleRel, dir)
	if pkg == "." {
		return true
	}
	return !slices.ContainsFunc(strings.Split(pkg, "/"), func(segment string) bool {
		return segment == "testdata" || strings.HasPrefix(segment, ".") || strings.HasPrefix(segment, "_")
	})
}

// modulePackageOf returns the module-relative slash path of the package whose worktree-relative directory is dir.
// dir lies in the module at moduleRel.
func modulePackageOf(moduleRel, dir string) string {
	switch {
	case moduleRel == ".":
		return dir
	case dir == moduleRel:
		return "."
	}
	return strings.TrimPrefix(dir, moduleRel+"/")
}

// goModule is a Go module of a worktree.
type goModule struct {
	// dir is the module root, rel its worktree-relative slash path and path its import path.
	dir, rel, path string
}

// relativePackage returns the module-relative slash path of the package at the import path importPath.
// A package outside the module keeps its import path.
func (m goModule) relativePackage(importPath string) string {
	if importPath == m.path {
		return "."
	}
	if rel, inside := strings.CutPrefix(importPath, m.path+"/"); inside {
		return rel
	}
	return importPath
}

// goModuleOf returns the Go module of the worktree at root:
// the dir of the lowest tier cfg declares of the language that takes Go's extras, whose go.mod names the import path.
func goModuleOf(cfg gateslot.Config, root string) (goModule, error) {
	tier, found := lowestHubTier(cfg.ExtrasView())
	if !found {
		return goModule{}, fmt.Errorf("the hub declares no tier of the go row, so %w", errNoGoModule)
	}
	dir := resolveRunDir(root, tier.Dir)
	rel, err := filepath.Rel(root, dir)
	modulePath := impactset.ModulePath(dir)
	inside := err == nil && filepath.IsLocal(rel)
	if modulePath == "" || !inside {
		refusal := dir + " holds no go.mod naming a module inside the worktree"
		if _, statErr := os.Stat(filepath.Join(dir, "go.mod")); inside && errors.Is(statErr, fs.ErrNotExist) {
			return goModule{}, fmt.Errorf("%s, so %w", refusal, errNoGoModule)
		}
		return goModule{}, errors.New(refusal)
	}
	return goModule{dir: dir, rel: filepath.ToSlash(rel), path: modulePath}, nil
}

// goModulesWithNested returns module followed by the modules nested in it that its go.mod builds with, by directory.
func goModulesWithNested(module goModule) ([]goModule, error) {
	nested, err := farmcaller.NestedModules(module.dir)
	if err != nil {
		return nil, err
	}
	modules := []goModule{module}
	for _, rel := range nested {
		dir := filepath.Join(module.dir, filepath.FromSlash(rel))
		modules = append(modules, goModule{dir: dir, rel: path.Join(module.rel, rel), path: impactset.ModulePath(dir)})
	}
	return modules, nil
}

// moduleOfPackage returns the module of modules that holds the package at importPath, the deepest when several do.
// A package none of them holds gets the first.
func moduleOfPackage(modules []goModule, importPath string) goModule {
	holder := modules[0]
	longest := 0
	for _, module := range modules {
		if (importPath == module.path || strings.HasPrefix(importPath, module.path+"/")) && len(module.path) > longest {
			holder, longest = module, len(module.path)
		}
	}
	return holder
}

// testreachModule returns module as a value of another package's module type,
// with the same directory, relative path and import path.
func testreachModule(module goModule) testreach.Module {
	return testreach.Module{Dir: module.dir, Rel: module.rel, Path: module.path}
}

// goTestUnit follows a package's directory in the name of the unit its `_test.go` files form.
const goTestUnit = "#test"

// goSupportPackages returns the worktree-relative slash directories of the packages of modules that serve tests alone.
// Such a package imports `testing`, or a word of its path in the module opens with `test`.
// Only `_test.go` files and other such packages import it.
// modules are a module and those nested in it, by directory.
func goSupportPackages(modules []goModule) (map[string]bool, error) {
	users, importsTesting, err := goPackageImports(modules)
	if err != nil {
		return nil, err
	}
	isTest := func(unit string) bool { return strings.HasSuffix(unit, goTestUnit) }
	return impactset.TestSupport(users, isTest, func(dir string) bool {
		return importsTesting[dir] || impactset.NamesTests(modulePackageOf(modules[0].rel, dir))
	}), nil
}

// goPackageImports returns who imports each package of modules, and the packages whose non-test files import `testing`.
// A package is its worktree-relative slash directory.
// An importer is that directory, followed by goTestUnit for its `_test.go` files.
// modules are a module and those nested in it, by directory.
func goPackageImports(modules []goModule) (users map[string][]string, importsTesting map[string]bool, err error) {
	users = map[string][]string{}
	importsTesting = map[string]bool{}
	err = filepath.WalkDir(modules[0].dir, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		below, err := filepath.Rel(modules[0].dir, file)
		if err != nil {
			return err
		}
		rel := path.Join(modules[0].rel, filepath.ToSlash(below))
		if entry.IsDir() {
			if !isModulePackage(modules[0].rel, rel) {
				return filepath.SkipDir
			}
			return nil
		}
		// The go command ignores a file whose name opens with `_` or `.`.
		if name := entry.Name(); path.Ext(name) != ".go" || strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".") {
			return nil
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			return fmt.Errorf("read the imports of %s: %w", rel, err)
		}
		dir := path.Dir(rel)
		user := dir
		if strings.HasSuffix(rel, "_test.go") {
			user += goTestUnit
		}
		for _, spec := range parsed.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				continue
			}
			if imported == "testing" && user == dir {
				importsTesting[dir] = true
			}
			if used, inModules := packageDirOf(modules, imported); inModules && used != dir {
				users[used] = append(users[used], user)
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return users, importsTesting, nil
}

// packageDirOf returns the worktree-relative slash directory of the package at importPath.
// It reports whether one of modules holds that path.
func packageDirOf(modules []goModule, importPath string) (string, bool) {
	module := moduleOfPackage(modules, importPath)
	if importPath != module.path && !strings.HasPrefix(importPath, module.path+"/") {
		return "", false
	}
	return path.Join(module.rel, module.relativePackage(importPath)), true
}
