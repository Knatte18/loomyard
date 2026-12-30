// derive.go declares the pure core that turns a package graph and the changed paths into an impacted set.
// It also declares the git reads that feed that core, and turns a module's listing into the packages of the worktree.

package impactset

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gitexec"
)

// AncestorBase resolves base to its commit hash and reports whether that commit is an ancestor of HEAD.
// When it is not, the hash is empty;
// a git refusal, such as an unknown commit, also counts as not an ancestor.
func AncestorBase(worktree, base string) (string, bool) {
	resolved, err := gitexec.Run([]string{"rev-parse", "--verify", base + "^{commit}"}, worktree)
	if err != nil {
		return "", false
	}
	resolved = strings.TrimSpace(resolved)
	mergeBase, err := gitexec.Run([]string{"merge-base", resolved, "HEAD"}, worktree)
	if err != nil || strings.TrimSpace(mergeBase) != resolved {
		return "", false
	}
	return resolved, true
}

// Diff is the difference between a base commit and the working tree.
type Diff struct {
	// Base is the base's commit hash.
	Base string
	// Changed are the worktree-relative, slash-separated paths that differ, untracked files included.
	Changed []string
	// Tracked are the paths of Changed that git tracks in the working tree or at the base, deleted files included.
	Tracked []string
}

// DiffFrom returns the diff between base, a commit name, and the working tree in worktree.
// fallback says why no scope can be derived from that diff, "" when one can, and is no error;
// the one error is a cancelled context.
func DiffFrom(ctx context.Context, worktree, base string) (diff Diff, fallback string, err error) {
	if base == "" {
		return Diff{}, "no base commit to diff from", nil
	}
	if err := ctx.Err(); err != nil {
		return Diff{}, "", err
	}
	resolved, ancestor := AncestorBase(worktree, base)
	if !ancestor {
		return Diff{}, fmt.Sprintf("base %s is not an ancestor of HEAD", base), nil
	}
	tracked, untracked, err := changedPathsByTracking(ctx, worktree, resolved)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Diff{}, "", ctxErr
		}
		return Diff{}, fmt.Sprintf("read failed: %v", err), nil
	}
	return Diff{Base: resolved, Changed: slices.Concat(tracked, untracked), Tracked: tracked}, "", nil
}

// diffEntry is one entry of a name-status diff: its status letter and its path, or both paths of a rename or copy.
type diffEntry struct {
	status byte
	paths  []string
}

// parseDiffEntries reads `git diff --name-status -z` output: a status, then one path, or two for a rename or copy.
func parseDiffEntries(output string) []diffEntry {
	fields := strings.Split(output, "\x00")
	var entries []diffEntry
	for i := 0; i < len(fields) && fields[i] != ""; {
		status := fields[i][0]
		pathCount := 1
		if status == 'R' || status == 'C' {
			pathCount = 2
		}
		end := i + 1 + pathCount
		if end > len(fields) {
			break
		}
		entries = append(entries, diffEntry{status: status, paths: fields[i+1 : end]})
		i = end
	}
	return entries
}

// parseChangedPaths returns every path the entries of a name-status diff name.
func parseChangedPaths(output string) []string {
	var paths []string
	for _, entry := range parseDiffEntries(output) {
		paths = append(paths, entry.paths...)
	}
	return paths
}

// parseRenames maps the new path of each rename in a name-status diff to its old path.
func parseRenames(output string) map[string]string {
	renames := map[string]string{}
	for _, entry := range parseDiffEntries(output) {
		if entry.status == 'R' {
			renames[entry.paths[1]] = entry.paths[0]
		}
	}
	return renames
}

// listPackages returns the packages of one module of the worktree under every tag.
// Every directory it returns is relative to the worktree, and a package outside the worktree is left out.
// module is the module's slash-separated directory relative to the worktree, `.` for the root.
// A cancelled ctx kills a stalled `go list`.
func listPackages(ctx context.Context, worktree, module string) ([]pkg, error) {
	absolute, err := filepath.Abs(worktree)
	if err != nil {
		return nil, err
	}
	packages, err := listLoadedModule(ctx, filepath.Join(absolute, filepath.FromSlash(module)))
	if err != nil {
		return nil, err
	}
	moduleDir := module
	if module == "." {
		moduleDir = ""
	}
	var pkgs []pkg
	for _, listed := range packages {
		relative, err := filepath.Rel(absolute, listed.dir)
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			continue
		}
		pkgs = append(pkgs, pkg{
			ImportPath: listed.importPath, Dir: filepath.ToSlash(relative), ModuleDir: moduleDir,
			Imports: listed.imports, TestImports: listed.testImports,
		})
	}
	return pkgs, nil
}

// impactedFor returns the impacted set of the changed paths over the graph.
// Under changedOnly it returns the changed packages alone.
// An inert path under rules selects nothing, and neither does a foreign one that belongs to no package.
// The import paths in joined count as changed packages too.
// When the diff cannot be narrowed to packages, it returns a nil set and the reason as fallback.
func impactedFor(graph moduleGraph, changedPaths []string, rules PathRules, joined map[string]bool, changedOnly bool) (set map[string]bool, fallback string) {
	moduleDirs := map[string]bool{".": true}
	for _, p := range graph.byDir {
		moduleDirs[path.Clean(p.ModuleDir)] = true
	}
	changed := map[string]bool{}
	for _, changedPath := range changedPaths {
		if rules.IsInert(changedPath) {
			continue
		}
		if name := path.Base(changedPath); (name == goModFile || name == "go.sum") && moduleDirs[path.Dir(changedPath)] {
			return nil, changedPath + " changed"
		}
		importPath, mapped, ok := packageOfPath(graph, changedPath)
		if !ok && rules.IsForeign(changedPath) {
			continue
		}
		if !ok {
			return nil, fmt.Sprintf("%s is neither a Markdown file nor under a Go package directory", changedPath)
		}
		if mapped {
			changed[importPath] = true
		} else if rules.IsReadByTest(changedPath) && !rules.IsForeign(changedPath) {
			return nil, changedPath + " may be read by a test and lies under no Go package directory"
		}
	}
	for importPath := range joined {
		changed[importPath] = true
	}
	if changedOnly {
		return changed, ""
	}
	return graph.impactedSet(changed), ""
}

// packageOfPath maps one changed path to the import path of the package it belongs to.
// A `.go` file belongs to its directory's package, and fails when that directory is not a package.
// Any other file belongs to the nearest enclosing package directory.
// A Markdown file with none belongs to no package (mapped false),
// and any other file with none fails (ok false).
func packageOfPath(graph moduleGraph, changedPath string) (importPath string, mapped, ok bool) {
	dir := path.Dir(changedPath)
	if strings.HasSuffix(changedPath, ".go") {
		p, found := graph.byDir[dir]
		return p.ImportPath, found, found
	}
	for {
		if p, found := graph.byDir[dir]; found {
			return p.ImportPath, true, true
		}
		if dir == "." {
			break
		}
		dir = path.Dir(dir)
	}
	if strings.HasSuffix(changedPath, ".md") {
		return "", false, true
	}
	return "", false, false
}

// packageArgs spells worktree-relative directories as `go` package arguments.
func packageArgs(dirs []string) []string {
	args := make([]string, len(dirs))
	for i, dir := range dirs {
		if dir == "." {
			args[i] = "."
		} else {
			args[i] = "./" + dir
		}
	}
	return args
}
