// modulepath.go reads what a directory's go.mod declares:
// its module path, for code that maps Go import paths to directories, and the nested modules it builds with.

package impactset

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"golang.org/x/mod/modfile"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// goModFile is the base name of the file that declares a Go module.
const goModFile = "go.mod"

// ModulePath returns the module path that dir's go.mod declares.
// It returns "" when dir holds no readable go.mod or the file declares no module.
func ModulePath(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, goModFile))
	if err != nil {
		return ""
	}
	return modfile.ModulePath(data)
}

// NestedModules returns the directories inside moduleDir that its go.mod replaces a module with and that hold a go.mod.
// They are sorted slash paths relative to moduleDir.
// A moduleDir with no go.mod has none; a go.mod that cannot be read or parsed is an error.
func NestedModules(moduleDir string) ([]string, error) {
	goModPath := filepath.Join(moduleDir, goModFile)
	data, err := os.ReadFile(goModPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("impactset: %w", err)
	}
	file, err := modfile.Parse(goModPath, data, nil)
	if err != nil {
		return nil, fmt.Errorf("impactset: parse %s: %w", goModPath, err)
	}
	absolute, err := filepath.Abs(moduleDir)
	if err != nil {
		return nil, fmt.Errorf("impactset: %w", err)
	}
	var nested []string
	for _, replace := range file.Replace {
		if !modfile.IsDirectoryPath(replace.New.Path) {
			continue
		}
		target := filepath.FromSlash(replace.New.Path)
		if !filepath.IsAbs(target) {
			target = filepath.Join(absolute, target)
		}
		relative, err := filepath.Rel(absolute, target)
		if err != nil || relative == "." || !filepath.IsLocal(relative) {
			continue
		}
		if _, err := os.Stat(filepath.Join(target, goModFile)); err != nil {
			continue
		}
		nested = append(nested, filepath.ToSlash(relative))
	}
	slices.Sort(nested)
	return slices.Compact(nested), nil
}

// HubModulePath returns the module path that dir's go.mod declares when row narrows its gate to Go packages.
// It returns "" for a row of any other scope kind and reads no file then,
// so a hub of another language never takes a stray go.mod for its own.
func HubModulePath(row langtable.Row, dir string) string {
	if row.Gate.Scope != langtable.ScopeGoPackages {
		return ""
	}
	return ModulePath(dir)
}
