// dependents.go widens named packages to every package that reaches them, in one module or across a worktree's modules.

package impactset

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"

	"github.com/Knatte18/lymnet/farmcaller"
)

// DependentsAcrossModules returns, per module, the packages of own and those whose build or tests reach one of them.
// An import across a module boundary counts.
// Each entry of own names a module by its worktree-relative directory and holds module-relative package arguments.
// The result has one entry per module, the root first and the rest by directory, its packages sorted by directory.
// The modules searched are those of own, the worktree's root module when it has one, and the modules nested in each.
// A package the worktree does not hold yet adds nothing and is left out.
// Beside an error, the result still holds what the modules that could be listed give.
// ctx bounds the `go list` runs, so a stalled one is killed when it ends.
func DependentsAcrossModules(ctx context.Context, worktree string, own []ModuleTargets) ([]ModuleTargets, error) {
	var modules []string
	if ModulePath(worktree) != "" {
		modules = append(modules, ".")
	}
	for _, module := range own {
		modules = append(modules, path.Clean(module.Dir))
	}
	var failures []error
	for _, module := range slices.Clone(modules) {
		nested, err := farmcaller.NestedModules(filepath.Join(worktree, filepath.FromSlash(module)))
		if err != nil {
			failures = append(failures, fmt.Errorf("impactset: %w", err))
			continue
		}
		for _, dir := range nested {
			modules = append(modules, path.Join(module, dir))
		}
	}
	slices.Sort(modules)

	var pkgs []pkg
	for _, module := range slices.Compact(modules) {
		listed, err := listPackages(ctx, worktree, module)
		if err != nil {
			failures = append(failures, fmt.Errorf("impactset: list the packages of %s: %w", filepath.Join(worktree, filepath.FromSlash(module)), err))
			continue
		}
		pkgs = append(pkgs, listed...)
	}
	graph := newModuleGraph(pkgs)
	seeds := map[string]bool{}
	for _, module := range own {
		for _, arg := range module.Packages {
			if p, ok := graph.byDir[path.Join(module.Dir, arg)]; ok {
				seeds[p.ImportPath] = true
			}
		}
	}
	return graph.moduleTargets(graph.impactedSet(seeds)), errors.Join(failures...)
}

// DependentPackages returns packages and every package of the module at moduleDir whose build or tests reach one of them.
// packages and the result are module-relative `go` package arguments, such as `./internal/x`, or `.` for the module root.
// The result keeps packages first, in their order and cleaned spelling, then the added packages sorted by directory.
// A package the module does not hold yet stays in the result and adds nothing.
// Imports under the tier tags `tier0` through `tier3` count, test imports included,
// and the `cmd/lym` main package reaches every package whose tests import `internal/testkit/lymbin`.
// ctx bounds the `go list` run, so a stalled one is killed when it ends.
func DependentPackages(ctx context.Context, moduleDir string, packages []string) ([]string, error) {
	pkgs, err := listPackages(ctx, moduleDir, ".")
	if err != nil {
		return nil, fmt.Errorf("impactset: list the packages of %s: %w", moduleDir, err)
	}
	return dependentsFor(newModuleGraph(pkgs), packages), nil
}

// dependentsFor returns packages and every package of graph whose build or tests reach one of them.
// The result keeps packages first, in their order and cleaned spelling, then the added packages sorted by directory.
// A package graph does not hold stays in the result and adds nothing.
func dependentsFor(graph moduleGraph, packages []string) []string {
	seeds := map[string]bool{}
	dirs := make([]string, len(packages))
	for i, arg := range packages {
		dirs[i] = path.Clean(arg)
		if p, ok := graph.byDir[dirs[i]]; ok {
			seeds[p.ImportPath] = true
		}
	}
	result := packageArgs(dirs)
	for _, arg := range packageArgs(graph.packageDirs(graph.impactedSet(seeds))) {
		if !slices.Contains(result, arg) {
			result = append(result, arg)
		}
	}
	return result
}
