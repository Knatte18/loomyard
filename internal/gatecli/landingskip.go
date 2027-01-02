// landingskip.go leaves the `//lym:watch` tests a landing's change does not concern out of the landing's gate call.

package gatecli

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// withLandingSkip returns sc with the `//lym:watch` tests the change leaves alone named as skipped.
// It changes only the scope of a call of the finalize gate key, and there its whole shares and its guard step.
// A share narrowed to a diff keeps the skip its own diff gave it.
// The change is the diff from the merge base with the parent branch to the working tree.
// For a batch's chain commit that diff holds the work of every branch in the batch.
// Every watched test runs in a worktree with no parent branch and over a diff that cannot be read.
// So does every one when the packages of a module cannot be listed, which a line on request.stderr says.
func withLandingSkip(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, root string, request testRequest, sc scope) (scope, error) {
	runsWhole := sc.whole || slices.ContainsFunc(slices.Collect(maps.Values(sc.tiers)), func(share tierScope) bool { return share.whole })
	if request.gate != gateslot.FinalizeGateKey || !runsWhole && !sc.guardStep {
		return sc, nil
	}
	dirs, err := goTierPackageDirs(ctx, cfg, root)
	if err != nil {
		logger.Warn("gate test: could not list the Go packages to look for //lym:watch tests; every watched test runs", "gate", request.gate, "cause", err)
		printLine(request.stderr, fmt.Sprintf("gate test: cannot list the Go packages of the hub's tiers, so --gate %q skips no //lym:watch test: %v", request.gate, err))
		return sc, nil
	}
	watched, err := impactset.FindWatchedTests(root, dirs)
	if err != nil {
		return scope{}, errors.New(guardScanRefusal(root, err))
	}
	if len(watched) == 0 {
		return sc, nil
	}
	changed, ok := taskChangePaths(ctx, location, root, request, "the //lym:watch patterns", "runs every watched test")
	if !ok {
		return sc, nil
	}
	sc.unwatched = impactset.UnwatchedTests(watched, changed)
	skippable, err := impactset.SkippableByName(root, dirs, sc.unwatched)
	if err != nil {
		return scope{}, err
	}
	names := skipNames(skippable)
	skipIn := make(map[string][]impactset.WatchedTest, len(skippable))
	for dir, dirNames := range skippable {
		pkg := goPackageOfDir(root, filepath.Join(root, filepath.FromSlash(dir)))
		for _, test := range watched[dir] {
			if slices.Contains(dirNames, test.Name) {
				skipIn[pkg] = append(skipIn[pkg], test)
			}
		}
	}
	if sc.whole {
		sc.skip, sc.skipIn = names, skipIn
	}
	sc.tiers = maps.Clone(sc.tiers)
	for number, share := range sc.tiers {
		if share.whole {
			share.skip, share.skipIn = names, skipIn
			sc.tiers[number] = share
		}
	}
	return sc, nil
}

// goTierPackageDirs returns the directory of every package of the modules that the hub's Go tiers run in.
// They are relative to root and slash-separated.
// A tier directory that holds no go.mod gives none.
func goTierPackageDirs(ctx context.Context, cfg gateslot.Config, root string) ([]string, error) {
	var dirs []string
	for _, moduleDir := range goTierModuleDirs(cfg, root) {
		if _, err := os.Stat(filepath.Join(moduleDir, goModFile)); errors.Is(err, os.ErrNotExist) {
			continue
		}
		listed, err := impactset.PackageDirs(ctx, moduleDir)
		if err != nil {
			return nil, err
		}
		for _, dir := range listed {
			dirs = append(dirs, path.Join(moduleKey(root, moduleDir), dir))
		}
	}
	return dirs, nil
}

// skipsWatchedIn reports whether run's own skip may leave a `//lym:watch` test of the package pkg out.
// A test of a tier that run's tier neither is nor covers is none, since run would not run it anyway.
// pkg is an import path.
func (run tierRun) skipsWatchedIn(pkg string) bool {
	if len(run.skip) <= len(run.held) {
		return false
	}
	return run.skipIn == nil || len(run.watchedSkippedIn(pkg)) > 0
}

// watchedSkippedIn returns the sorted names of the `//lym:watch` tests that run's own skip leaves out of the package pkg.
// It is empty when run does not tell which packages hold the tests it skips.
// pkg is an import path.
func (run tierRun) watchedSkippedIn(pkg string) []string {
	var names []string
	for _, test := range run.skipIn[pkg] {
		if test.Tier == run.number || slices.Contains(run.tier.Covers, test.Tier) {
			names = append(names, test.Name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}
