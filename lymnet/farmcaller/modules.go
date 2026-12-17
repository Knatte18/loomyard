// modules.go finds the nested modules of a Go worktree, whose go.sum files name dependencies of their own.

package farmcaller

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"golang.org/x/mod/modfile"
)

// goModName is the base name of the file that declares a Go module.
const goModName = "go.mod"

// nestedModules returns the directories inside moduleDir that its go.mod replaces a module with and that hold a go.mod.
// They are sorted slash paths relative to moduleDir.
// A moduleDir with no go.mod has none; a go.mod that cannot be read or parsed is an error.
func nestedModules(moduleDir string) ([]string, error) {
	goModPath := filepath.Join(moduleDir, goModName)
	data, err := os.ReadFile(goModPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	file, err := modfile.Parse(goModPath, data, nil)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", goModPath, err)
	}
	absolute, err := filepath.Abs(moduleDir)
	if err != nil {
		return nil, err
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
		if _, err := os.Stat(filepath.Join(target, goModName)); err != nil {
			continue
		}
		nested = append(nested, filepath.ToSlash(relative))
	}
	slices.Sort(nested)
	return slices.Compact(nested), nil
}
