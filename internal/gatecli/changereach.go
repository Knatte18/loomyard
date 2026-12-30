// changereach.go widens a targeted call to what its change can break beyond the packages its listed runs hold.
// A --guards call over explicit targets also runs the tests that replay a recording in the packages the change reaches.
// It reads the change as the diff from the merge base with the parent branch.

package gatecli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// cardDependents returns module's packages and every package of that module whose build or tests reach one of them.
// A failure returns the cards' packages alone;
// the log and stderr name the narrowing and its cause.
func cardDependents(ctx context.Context, root string, module planparser.ModulePackages, stderr io.Writer) []string {
	dependents, err := impactset.DependentPackages(ctx, resolveRunDir(root, module.Dir), module.Packages)
	if err != nil {
		logger.Warn("gate test: could not list the packages that depend on the cards' packages; the card scope holds the cards' packages alone", "module", module.Dir, "cause", err)
		printLine(stderr, fmt.Sprintf("gate test: the card scope holds the cards' packages alone: cannot list the packages that depend on them in %s: %v", module.Dir, err))
		return module.Packages
	}
	return dependents
}

// importersOf returns, per module of own, the packages whose build or tests reach a package of own, own's left out.
// An importer in another module than the package it imports is listed under its own module.
// own's targets are module-relative package arguments, and a module may appear in own more than once.
// Any package it returns is also written to stderr.
func importersOf(ctx context.Context, root string, own []moduleTargets, stderr io.Writer) []moduleTargets {
	if len(own) == 0 {
		return nil
	}
	named := make([]impactset.ModuleTargets, len(own))
	byDir := map[string][]string{}
	for i, module := range own {
		named[i] = impactset.ModuleTargets{Dir: module.dir, Packages: module.targets}
		dir := path.Clean(module.dir)
		byDir[dir] = append(byDir[dir], module.targets...)
	}
	dependents, err := impactset.DependentsAcrossModules(ctx, root, named)
	if err != nil {
		logger.Warn("gate test: could not list every package that imports the change's packages; no vet run compiles the unlisted ones", "cause", err)
		printLine(stderr, fmt.Sprintf("gate test: no vet run compiles the unlisted packages that import the change's packages: cannot list them: %v", err))
	}
	var importers []moduleTargets
	for _, module := range dependents {
		if outside := packagesOutside(module.Packages, byDir[module.Dir]); len(outside) > 0 {
			importers = append(importers, moduleTargets{dir: module.Dir, targets: outside})
		}
	}
	if named := packageDirs(importers); len(named) > 0 {
		printLine(stderr, fmt.Sprintf("gate test: go vet compiles %s, whose build or tests import the change's packages, with their tests", renderTargetList(named, ", ", "packages")))
	}
	return importers
}

// packagesOutside returns the package arguments of packages that own does not name,
// compared after `path.Clean`.
func packagesOutside(packages, own []string) []string {
	var outside []string
	for _, pkg := range packages {
		if !slices.ContainsFunc(own, func(named string) bool { return path.Clean(named) == path.Clean(pkg) }) {
			outside = append(outside, pkg)
		}
	}
	return outside
}

// packageDirs returns the worktree-relative directory of each package of modules, in order.
func packageDirs(modules []moduleTargets) []string {
	var dirs []string
	for _, module := range modules {
		for _, target := range module.targets {
			dirs = append(dirs, path.Join(module.dir, strings.TrimPrefix(target, "./")))
		}
	}
	return dirs
}

// changedModules returns the modules of a derived target set as `moduleTargets`, with their directories and packages.
func changedModules(modules []impactset.ModuleTargets) []moduleTargets {
	converted := make([]moduleTargets, len(modules))
	for i, module := range modules {
		converted[i] = moduleTargets{dir: module.Dir, targets: module.Packages}
	}
	return converted
}

// targetsReach returns the scope for a request that names its targets explicitly, widened to what the change reaches.
// The change is the diff from the merge base with the parent branch to the working tree, untracked files included.
// Only the module of the request's guard directory is widened.
// The packages of that module that the change reaches and the targets do not name are added,
// compiled with their tests.
// Tests that replay a recording in the packages of that module that the change reaches are added too,
// since only a replay shows them stale.
// The scope also carries the change's paths, for the seam tests they concern, even when the change cannot be narrowed.
// cfg is the view of the language that takes Go's extras, and a configuration without them widens nothing.
// The packages added, and those whose recording tests are added, are also written to stderr.
func targetsReach(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, root string, request testRequest) (scope, error) {
	sc := scope{form: scopeTargets}
	if !cfg.GoExtras() {
		return sc, nil
	}
	const notWidened = "gate test: --guards over explicit targets runs no test of the packages the change reaches"
	base, ok, err := parentMergeBase(location)
	switch {
	case err != nil:
		printLine(request.stderr, fmt.Sprintf("%s: cannot read the merge base with the parent branch: %v", notWidened, err))
		return sc, nil
	case !ok:
		printLine(request.stderr, notWidened+": the worktree has no parent branch to diff from")
		return sc, nil
	}
	if sc.seamChanged, err = impactset.ChangedPaths(ctx, root, base); err != nil {
		printLine(request.stderr, fmt.Sprintf("%s: cannot read the files changed since %s: %v", notWidened, base, err))
		return scope{form: scopeTargets}, nil
	}
	const seamTestsAlone = "gate test: --guards over explicit targets runs, beside the guard tests, only the //lym:seam tests over structs of the packages the change edits"
	impacted, err := impactset.DeriveTargets(ctx, root, base, pathRules(cfg, root))
	if err != nil {
		if impactset.IsGuardScanError(err) {
			return scope{}, errors.New(guardScanRefusal(root, err))
		}
		printLine(request.stderr, fmt.Sprintf("%s: cannot derive the packages the change reaches from the diff from %s: %v", seamTestsAlone, base, err))
		return sc, nil
	}
	if impacted.Whole {
		printLine(request.stderr, fmt.Sprintf("%s: the diff from %s does not narrow: %s", seamTestsAlone, base, impacted.Fallback))
		return sc, nil
	}
	guardDir, err := guardScanDir(cfg, request, sc)
	if err != nil {
		return scope{}, err
	}
	key := moduleKey(root, guardDir)
	for _, module := range impacted.Modules {
		if module.Dir != key {
			continue
		}
		if outside := packagesOutside(module.Packages, request.targetsIn(resolveRunDir(root, guardDir))); len(outside) > 0 {
			sc.importers = []moduleTargets{{dir: module.Dir, targets: outside}}
		}
		sc.recordings = recordingTests(resolveRunDir(root, guardDir), module.Packages)
	}
	if named := packageDirs(sc.importers); len(named) > 0 {
		printLine(request.stderr, fmt.Sprintf("gate test: go vet compiles %s, which the change reaches outside the targets, with their tests", renderTargetList(named, ", ", "packages")))
	}
	if len(sc.recordings) > 0 {
		printLine(request.stderr, fmt.Sprintf("gate test: the guard step also runs the tests that replay a recording in %s, which the change reaches", renderTargetList(slices.Sorted(maps.Keys(sc.recordings)), ", ", "packages")))
	}
	return sc, nil
}

// cardChanges returns the worktree-relative paths that differ from the parent branch's merge base in the working tree,
// and reports whether the change could be read.
// A worktree with no parent branch reports false,
// and a failure is only logged.
func cardChanges(ctx context.Context, location *lymcwd.Location, root string) ([]string, bool) {
	base, ok, err := parentMergeBase(location)
	if err != nil {
		logger.Warn("gate test: could not read the merge base with the parent branch; every watched test of the scope runs and no unrun changed test is named", "cause", err)
		return nil, false
	}
	if !ok {
		return nil, false
	}
	paths, err := impactset.ChangedPaths(ctx, root, base)
	if err != nil {
		logger.Warn("gate test: could not read the files changed since the merge base; every watched test of the scope runs and no unrun changed test is named", "base", base, "cause", err)
		return nil, false
	}
	return paths, true
}

// isOwnCall reports whether request runs a --gate key of scope own that cfg's own language narrows.
func isOwnCall(cfg gateslot.Config, request testRequest) bool {
	return request.gate != "" && cfg.Gates[request.gate].Scope == gateslot.ScopeOwn && !cfg.Language().Gate.OwnAsDiff
}

// withChangedTests returns sc with the change's files read from the parent merge base, for a --gate key of scope own.
// Its modules become the packages that hold a changed `_test.go` file, whatever narrowing sc carries.
// A call of another key returns sc unchanged.
// When the change cannot be read, sc keeps its modules.
func withChangedTests(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, root string, request testRequest, sc scope) scope {
	if !isOwnCall(cfg, request) {
		return sc
	}
	sc.changed, sc.changesRead = cardChanges(ctx, location, root)
	if sc.changesRead {
		sc.modules = changedTestModules(cfg, root, sc.changed)
	}
	return sc
}

// changedTestModules returns the packages that hold a changed `_test.go` file of changed, per Go module.
// The modules are that of the hub's lowest Go tier and those nested in it.
// changed holds worktree-relative paths.
// A package is the module-relative target `./<dir>`, or `.` for the module root.
// A test file in the deepest module holding its directory counts,
// and one outside every module or package does not.
func changedTestModules(cfg gateslot.Config, root string, changed []string) []moduleTargets {
	module, err := goModuleOf(cfg, root)
	if err != nil {
		return nil
	}
	modules, err := goModulesWithNested(module)
	if err != nil {
		return nil
	}
	var found []moduleTargets
	for _, file := range changed {
		dir := path.Dir(file)
		if !strings.HasSuffix(file, "_test.go") {
			continue
		}
		var holder *goModule
		for i := range modules {
			if isModulePackage(modules[i].rel, dir) && (holder == nil || len(modules[i].rel) > len(holder.rel)) {
				holder = &modules[i]
			}
		}
		if holder == nil {
			continue
		}
		target := modulePackageOf(holder.rel, dir)
		if target != "." {
			target = "./" + target
		}
		found = append(found, moduleTargets{dir: holder.rel, targets: []string{target}})
	}
	return mergedModules(found)
}

// parentMergeBase returns the merge base of HEAD with the parent branch the worktree's fabric origin record names,
// and reports whether the worktree has one.
// The prime on main, for example, has no parent branch.
func parentMergeBase(location *lymcwd.Location) (string, bool, error) {
	origin, found, err := fabricengine.ReadOrigin(location)
	if err != nil {
		return "", false, err
	}
	if !found || origin.ParentBranch == "" {
		logger.Info("no parent branch to diff from", "worktree", location.WorktreePath())
		return "", false, nil
	}
	fabric, err := fabricengine.Open(location)
	if err != nil {
		return "", false, err
	}
	base, err := fabric.MergeBase(origin.ParentBranch)
	if err != nil {
		return "", false, fmt.Errorf("merge base with %s: %w", origin.ParentBranch, err)
	}
	return base, true, nil
}
