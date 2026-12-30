// tiernarrow.go picks the commands one invocation of a tier run makes, and the packages each of them takes.

package gatecli

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/logger"
)

// cachedCoveredTiers returns the tiers run's tier covers whose runs keep the `go test` result cache, ascending.
// Each has the run's counter and a command that takes targets and {args},
// so it can run a share of the run's packages and the share keeps the run's args.
// A run that must start its tests gets none, since every test it covers must start too.
func cachedCoveredTiers(run tierRun, request testRequest) []int {
	if mustStartTests(run.number, run.tier, request) {
		return nil
	}
	var cached []int
	for number, tier := range run.coveredTiers {
		if tier.TestCache && !mustStartTests(number, tier, request) && tier.Counter == run.tier.Counter && gateslot.HoldsTargets(tier.Command) && strings.Contains(tier.Command, "{args}") {
			cached = append(cached, number)
		}
	}
	slices.Sort(cached)
	return cached
}

// coveredShare is the packages of one invocation that run under the command of a tier the run's tier covers.
type coveredShare struct {
	number   int
	packages []string
}

// splitCachedCovered splits testTargets, the packages of one invocation in the module at moduleDir.
// A package that holds a test of one tier of cached and of no other tier the run executes goes to that tier's share.
// The shares come in the order of cached.
// Every other target, one that names no directory such as an import path included, stays in rest, in its order.
func splitCachedCovered(moduleDir string, run tierRun, cached []int, testTargets []string) (shares []coveredShare, rest []string) {
	if len(cached) == 0 {
		return nil, testTargets
	}
	executed := append([]int{run.number}, run.tier.Covers...)
	byTier := map[int][]string{}
	for _, target := range testTargets {
		number, alone := 0, false
		if strings.HasPrefix(target, ".") {
			number, alone = soleCachedTier(filepath.Join(moduleDir, filepath.FromSlash(target)), executed, cached)
		}
		if !alone {
			rest = append(rest, target)
			continue
		}
		byTier[number] = append(byTier[number], target)
	}
	for _, number := range cached {
		if packages := byTier[number]; len(packages) > 0 {
			shares = append(shares, coveredShare{number: number, packages: packages})
		}
	}
	return shares, rest
}

// soleCachedTier returns the tier of cached that the package in dir holds tests of.
// It also reports whether those are its only tests among the tiers of executed.
func soleCachedTier(dir string, executed, cached []int) (int, bool) {
	for _, number := range cached {
		others := slices.DeleteFunc(slices.Clone(executed), func(other int) bool { return other == number })
		if impactset.HoldsTierTest(dir, []int{number}) && !impactset.HoldsTierTest(dir, others) {
			return number, true
		}
	}
	return 0, false
}

// commandStep is one command an invocation runs: the tier whose command it renders, the words its placeholders take,
// and the environment it runs with.
type commandStep struct {
	number int
	tier   gateslot.Tier
	// targets fill {targets}, and testTargets fill {test_targets}.
	targets     []string
	testTargets []string
	// listed holds the packages testTargets stand for when they are too long to name and so were left unnarrowed.
	// It is nil otherwise.
	listed []string
	env    []string
}

// invocationSteps returns the commands invocation inv of run makes in dir.
// That is the tier's own command over all the invocation's targets.
// A command that holds {test_targets}, in a run whose scope kind reads Go test files, takes the narrowed targets instead.
// A line on request.stderr says so when no command runs there.
// In a run of explicit targets it also names each package directory the narrowing leaves out.
// A package whose tests belong to one tier of cached alone may run under that tier's command; a nil cached allows none.
// env is the call's environment before any tier's env, and commandEnv is the one the tier's own command gets.
func invocationSteps(ctx context.Context, run tierRun, inv invocation, dir string, cached []int, env, commandEnv []string, request testRequest) []commandStep {
	if !strings.Contains(run.tier.Command, gateslot.TestTargetsPlaceholder) || !run.readsGoTests(request) {
		return []commandStep{{number: run.number, tier: run.tier, targets: inv.targets, testTargets: inv.targets, env: commandEnv}}
	}
	steps, leftOut := narrowedSteps(ctx, run, inv, dir, cached, env, commandEnv, request)
	if leftOut != "" {
		printLine(request.stderr, leftOut)
	}
	return steps
}

// narrowedSteps returns the commands one invocation of run makes when the tier's command holds {test_targets}.
// It also returns the line saying which packages no command runs there, empty when there is nothing to name.
// The tier's own command takes the packages of the invocation's targets that hold a test of a tier the run executes.
// A package whose tests belong to one tier of cached alone runs first, under that tier's own command and env,
// so `go test` reuses the results the tier's own runs keep.
// When that would leave the tier's own command no package, the invocation is not split:
// the tier's own command runs over every kept package, so whatever else it runs still covers them.
// env is the call's environment before any tier's env, and commandEnv is the one the tier's own command gets.
func narrowedSteps(ctx context.Context, run tierRun, inv invocation, dir string, cached []int, env, commandEnv []string, request testRequest) ([]commandStep, string) {
	testTargets, listed := tierTestTargets(ctx, request.goBinary, dir, run, inv.targets, commandEnv)
	shares, rest := splitCachedCovered(dir, run, cached, testTargets)
	steps := make([]commandStep, 0, len(shares)+1)
	for _, share := range shares {
		tier := run.coveredTiers[share.number]
		steps = append(steps, commandStep{number: share.number, tier: tier, targets: share.packages, testTargets: share.packages, env: numberedTierEnv(share.number, tier, env, request)})
	}
	targets, own := renderTargetList(inv.targets, " ", "targets"), tierName(run.number)
	switch {
	case len(rest) > 0:
		step := commandStep{number: run.number, tier: run.tier, targets: inv.targets, testTargets: rest, env: commandEnv}
		// Beside a share, listed would name the share's packages a second time.
		if len(shares) == 0 {
			step.listed = listed
		}
		steps = append(steps, step)
	case len(shares) == 0:
		return nil, fmt.Sprintf("gate test: no package of %s in %s holds a %s test, so the command of %s does not run there", targets, dir, own, own)
	default:
		steps = []commandStep{{number: run.number, tier: run.tier, targets: inv.targets, testTargets: testTargets, listed: listed, env: commandEnv}}
	}
	return steps, leftOutLine(run, inv, dir, testTargets)
}

// leftOutLine returns the line naming the package directories among inv's targets that are not in testTargets.
// testTargets are the packages the commands in dir take.
// It returns "" for a run whose scope is not explicit targets, and when none is left out.
func leftOutLine(run tierRun, inv invocation, dir string, testTargets []string) string {
	if run.scopeForm != scopeTargets {
		return ""
	}
	packageDir := func(target string) string { return filepath.Clean(resolveRunDir(dir, target)) }
	kept := make(map[string]bool, len(testTargets))
	for _, target := range testTargets {
		kept[packageDir(target)] = true
	}
	var leftOut []string
	for _, target := range inv.targets {
		if isDirectoryTarget(target) && !strings.Contains(target, "...") && !kept[packageDir(target)] {
			leftOut = append(leftOut, target)
		}
	}
	if len(leftOut) == 0 {
		return ""
	}
	own := tierName(run.number)
	return fmt.Sprintf("gate test: no package of %s in %s holds a %s test, so %s runs none there", renderTargetList(leftOut, " ", "targets"), dir, own, own)
}

// tierTestTargets returns the packages of targets in the module at moduleDir that hold a test run's tier executes.
// The tiers counted are run's own and those it covers.
// A target that names no directory, such as an import path, is kept.
// It returns targets unnarrowed when their packages cannot be listed or the narrowed list exceeds the command budget:
// the narrowing only saves time, so a failure around it runs every target.
// listed is the narrowed list when it exceeds the budget, and nil otherwise.
func tierTestTargets(ctx context.Context, goBinary, moduleDir string, run tierRun, targets, env []string) (testTargets, listed []string) {
	packages, err := expandPackages(ctx, goBinary, moduleDir, run.tier, targets, env)
	if err != nil {
		logger.Warn("gate test: could not list the packages to keep those with a test of the tier; every target runs", "tier", tierName(run.number), "dir", moduleDir, "cause", err)
		return targets, nil
	}
	tiers := append([]int{run.number}, run.tier.Covers...)
	kept := slices.DeleteFunc(packages, func(pkg string) bool {
		return strings.HasPrefix(pkg, ".") && !impactset.HoldsTierTest(filepath.Join(moduleDir, filepath.FromSlash(pkg)), tiers)
	})
	if len(strings.Join(kept, " ")) > greenCommandBudget {
		logger.Info("gate test: the packages with a test of the tier exceed the command budget; every target runs", "tier", tierName(run.number), "packages", len(kept))
		return targets, kept
	}
	return kept, nil
}
