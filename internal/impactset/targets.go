// targets.go declares DeriveTargets and its pure core: the impacted packages of the working tree as a target set.

package impactset

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/lymnet/farmcaller"
)

// Targets is the target set of a diff from a base to the working tree.
// It holds the impacted set, or the changed packages and those whose tests name a changed embedded file's variable.
type Targets struct {
	// Whole is set when the diff cannot be narrowed to a set, and Fallback says why.
	Whole    bool
	Fallback string
	// Base is the commit the diff started from, set whenever the base was usable.
	Base string
	// Modules are the impacted packages per module; empty with Whole, and empty when only Markdown files changed.
	Modules []ModuleTargets
	// Guards maps the directory of each root-module package outside the set to its `//lym:guard` tests, sorted by name.
	// The `//lym:seam` tests over a struct of a package whose Go files the diff edits are among them.
	// Each test carries its file's tier.
	Guards map[string][]GuardTest
	// InsideGuards maps the directory of each package inside the set to its tests of the same two kinds, sorted by name.
	// Each test carries its file's tier, and a watched test the diff leaves alone is left out.
	// A run whose tiers skip a test's tier does not cover that test;
	// the map is nil when there is none.
	InsideGuards map[string][]GuardTest
	// BinaryTests are the sorted worktree-relative directories of each package whose tests import `internal/testkit/lymbin`.
	// It includes packages inside the set and outside it,
	// and it is empty with Whole.
	BinaryTests []string
	// Unwatched maps the directory of each package inside the set to its `//lym:watch` tests the diff leaves alone.
	// Each list is sorted by name, and the map is nil when there is none.
	// A derived set leaves out a test whose name a test the diff concerns shares in another package of the set.
	// A run may therefore skip the tests by name.
	Unwatched map[string][]string
}

// packageDirs returns the worktree-relative, slash-separated directories of the packages of the set.
func (t Targets) packageDirs() []string {
	var dirs []string
	for _, module := range t.Modules {
		for _, pkg := range module.Packages {
			dirs = append(dirs, path.Join(module.Dir, pkg))
		}
	}
	return dirs
}

// ModuleTargets is the impacted packages of one module.
type ModuleTargets struct {
	// Dir is the module directory relative to the worktree, `.` for the root module.
	Dir string
	// Packages are the module-relative package arguments, in directory order.
	Packages []string
}

// DeriveTargets derives the impacted set of the diff between base and the working tree in worktree.
// The diff includes uncommitted and untracked files.
// rules tells which of them do not count; a foreign file under a package directory still belongs to that package.
// A fallback is reported as Whole with its reason and is no error.
// A test file whose content cannot be accepted is reported as a *GuardScanError.
// ctx bounds the derivation: a cancelled ctx stops it between git reads, and kills a stalled `go list`.
func DeriveTargets(ctx context.Context, worktree, base string, rules PathRules) (Targets, error) {
	return deriveTargetSet(ctx, worktree, base, rules, false)
}

// DeriveChangedTargets derives the packages the diff between base and the working tree in worktree changes.
// It leaves out the packages whose build or tests reach them.
// The exception is a package whose test files name a variable that a `//go:embed` directive fills from a changed file.
// A Go file that cannot be read or parsed in the search for such a package widens the set to Whole.
// A change to the `cmd/lym` main package adds no package whose tests build the binary.
// Guards then holds the guard tests of every package outside the changed ones, those of their dependents included.
// Over the same worktree, base and rules its diff, fallbacks to Whole, errors and ctx bound match the impacted set's.
func DeriveChangedTargets(ctx context.Context, worktree, base string, rules PathRules) (Targets, error) {
	return deriveTargetSet(ctx, worktree, base, rules, true)
}

// deriveTargetSet derives the target set of the diff between base and the working tree in worktree.
// rules tells which changed files do not count.
// changedOnly keeps the set to the changed packages; otherwise it holds the impacted set.
func deriveTargetSet(ctx context.Context, worktree, base string, rules PathRules, changedOnly bool) (Targets, error) {
	if _, err := os.Stat(filepath.Join(worktree, "go.mod")); err != nil {
		return wholeTargets("", "no go.mod at the worktree root"), nil
	}
	if base == "" {
		return wholeTargets("", "no base commit to diff from"), nil
	}
	if err := ctx.Err(); err != nil {
		return Targets{}, err
	}
	resolvedBase, ancestor := AncestorBase(worktree, base)
	if !ancestor {
		return wholeTargets("", fmt.Sprintf("base %s is not an ancestor of HEAD", base)), nil
	}

	changedPaths, err := ChangedPaths(ctx, worktree, resolvedBase)
	if err != nil {
		return Targets{}, err
	}
	nested, err := farmcaller.NestedModules(worktree)
	if err != nil {
		// A fallback and no error: a refusal would ask for a re-run that cannot succeed.
		return wholeTargets(resolvedBase, "reading the nested modules failed: "+err.Error()), nil
	}
	var pkgs []pkg
	for _, module := range append([]string{"."}, nested...) {
		listed, err := listPackages(ctx, worktree, module)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return Targets{}, ctxErr
			}
			return wholeTargets(resolvedBase, "go list failed: "+err.Error()), nil
		}
		pkgs = append(pkgs, listed...)
	}
	graph := newModuleGraph(pkgs)
	var dirs, rootDirs []string
	for _, p := range pkgs {
		dirs = append(dirs, p.Dir)
		// Guard tests run in the root module only, so no other module's guard markers count.
		if p.ModuleDir == "" {
			rootDirs = append(rootDirs, p.Dir)
		}
	}
	guards, err := FindGuardTests(worktree, rootDirs)
	if err != nil {
		return Targets{}, err
	}
	if guards, err = WithSeamGuards(worktree, guards, changedPaths); err != nil {
		return Targets{}, err
	}
	watched, err := FindWatchedTests(worktree, dirs)
	if err != nil {
		return Targets{}, err
	}
	// The impacted set already holds every package whose tests import the embedding package.
	var assetTests map[string]bool
	if changedOnly {
		counted := slices.DeleteFunc(slices.Clone(changedPaths), rules.IsInert)
		if assetTests, err = embedAssetTestPackages(worktree, graph, counted); err != nil {
			// A fallback and no error: a refusal would ask for a re-run that cannot succeed.
			return wholeTargets(resolvedBase, "reading the embed directives and the tests that name them failed: "+err.Error()), nil
		}
	}

	targets := targetsFor(graph, changedPaths, rules, assetTests, guards, watched, changedOnly)
	targets.Base = resolvedBase
	if targets.Unwatched, err = SkippableByName(worktree, targets.packageDirs(), targets.Unwatched); err != nil {
		return Targets{}, err
	}
	return targets, nil
}

// wholeTargets returns the Whole Targets with its base commit, which may be empty, and its reason.
func wholeTargets(base, fallback string) Targets {
	return Targets{Whole: true, Fallback: fallback, Base: base}
}

// RenamedPaths maps the new path of each file renamed between base and the working tree to its old path.
// A rename counts only once git tracks the new path, staged or committed.
func RenamedPaths(ctx context.Context, worktree, base string) (map[string]string, error) {
	output, err := nameStatusDiff(ctx, worktree, base)
	if err != nil {
		return nil, err
	}
	return parseRenames(output), nil
}

// nameStatusDiff returns the NUL-separated name-status diff from base to the working tree, renames detected.
func nameStatusDiff(ctx context.Context, worktree, base string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	output, err := gitexec.Run([]string{"diff", "--name-status", "-z", "--find-renames", base}, worktree)
	if err != nil {
		return "", fmt.Errorf("impactset: list the files changed since %s: %w", base, err)
	}
	return output, nil
}

// ChangedPaths returns every path that differs between base and the working tree:
// tracked changes, staged or not, a renamed file by both its old and new path, and untracked files that are not ignored.
// A cancelled ctx stops the call only between git reads.
func ChangedPaths(ctx context.Context, worktree, base string) ([]string, error) {
	tracked, untracked, err := changedPathsByTracking(ctx, worktree, base)
	return append(tracked, untracked...), err
}

// changedPathsByTracking returns the paths that differ between base and the working tree.
// tracked are those git tracks in the working tree or at base, and untracked the untracked files that are not ignored.
// A cancelled ctx stops the call only between git reads.
func changedPathsByTracking(ctx context.Context, worktree, base string) (tracked, untracked []string, err error) {
	output, err := nameStatusDiff(ctx, worktree, base)
	if err != nil {
		return nil, nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	listed, err := gitexec.Run([]string{"ls-files", "--others", "--exclude-standard", "-z"}, worktree)
	if err != nil {
		return nil, nil, fmt.Errorf("impactset: list the untracked files: %w", err)
	}
	for _, untrackedPath := range strings.Split(listed, "\x00") {
		if untrackedPath != "" {
			untracked = append(untracked, untrackedPath)
		}
	}
	return parseChangedPaths(output), untracked, nil
}

// targetsFor returns the changed paths' set over the graph, as targets per module, or a Whole fallback.
// The set is the changed packages alone under changedOnly, and the impacted set otherwise.
// rules tells which changed paths select no package; a watched test concerns every changed path.
// The import paths in joined count as changed packages too.
// guards and watched map a package directory to its guard tests and its watched tests.
func targetsFor(graph moduleGraph, changedPaths []string, rules PathRules, joined map[string]bool, guards map[string][]GuardTest, watched map[string][]WatchedTest, changedOnly bool) Targets {
	set, fallback := impactedFor(graph, changedPaths, rules, joined, changedOnly)
	if fallback != "" {
		return wholeTargets("", fallback)
	}

	targets := Targets{
		Modules:     graph.moduleTargets(set),
		Guards:      map[string][]GuardTest{},
		BinaryTests: graph.addBinaryBuildingTests(map[string]bool{}),
	}
	unwatched := UnwatchedTests(watched, changedPaths)
	for dir, tests := range guards {
		kept := slices.DeleteFunc(slices.Clone(tests), func(test GuardTest) bool { return slices.Contains(unwatched[dir], test.Name) })
		if len(kept) == 0 {
			continue
		}
		sort.Slice(kept, func(i, j int) bool { return kept[i].Name < kept[j].Name })
		if set[graph.byDir[dir].ImportPath] {
			if targets.InsideGuards == nil {
				targets.InsideGuards = map[string][]GuardTest{}
			}
			targets.InsideGuards[dir] = slices.Compact(kept)
		} else {
			targets.Guards[dir] = slices.Compact(kept)
		}
	}
	for dir, names := range unwatched {
		if set[graph.byDir[dir].ImportPath] {
			if targets.Unwatched == nil {
				targets.Unwatched = map[string][]string{}
			}
			targets.Unwatched[dir] = names
		}
	}
	return targets
}
