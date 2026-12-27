// wildcardtouched.go tells whether a change can have taken a package from what `./...` matches in a directory.

package impactset

import (
	"context"
	"path"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// PackagesTouchedSince reports whether the change since base can have taken a package from `./...` in dir:
// it removed or altered a Go file base held that the pattern could match,
// or it altered a go.mod or go.work there while base held such a file.
// dir is slash-separated and relative to root, and a dir outside root reports true, since nothing there can be compared.
func PackagesTouchedSince(ctx context.Context, root, dir, base string) (bool, error) {
	if dir == ".." || strings.HasPrefix(dir, "../") {
		return true, nil
	}
	changed, err := ChangedPaths(ctx, root, base)
	if err != nil {
		return false, err
	}
	files, err := gitrepo.New(root).TreeFiles(base)
	if err != nil {
		return false, err
	}
	held := make(map[string]bool, len(files))
	for _, file := range files {
		held[file.Path] = true
	}
	prefix := ""
	if dir != "." {
		prefix = dir + "/"
	}
	matchable := func(file string) bool {
		relative, under := strings.CutPrefix(file, prefix)
		return under && allPackagesMatch(held, prefix, relative)
	}
	// A module file can cut a directory off the pattern only when base held something there for it to match.
	heldMatchable := slices.ContainsFunc(files, func(file gitrepo.TreeFile) bool { return matchable(file.Path) })
	return slices.ContainsFunc(changed, func(changedPath string) bool {
		if name := path.Base(changedPath); name == goModFile || name == "go.work" {
			return heldMatchable && strings.HasPrefix(changedPath, prefix)
		}
		return held[changedPath] && matchable(changedPath)
	}), nil
}

// allPackagesMatch reports whether `./...`, run in the directory prefix names, could match the Go file at relative.
// held are the files of the tree, which tell a nested module by its go.mod.
func allPackagesMatch(held map[string]bool, prefix, relative string) bool {
	if !strings.HasSuffix(relative, ".go") {
		return false
	}
	elements := strings.Split(relative, "/")
	for i, element := range elements {
		if strings.HasPrefix(element, ".") || strings.HasPrefix(element, "_") {
			return false
		}
		if i == len(elements)-1 {
			break
		}
		if element == "testdata" || element == "vendor" || held[prefix+strings.Join(elements[:i+1], "/")+"/"+goModFile] {
			return false
		}
	}
	return true
}
