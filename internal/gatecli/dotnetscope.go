// dotnetscope.go computes the scope of a call under the dotnet scoper:
// the test projects and class filter terms each listed tier narrows to.
// It also names the selected test projects that no run of the call reaches.
// It holds the per-directory diff scope, which takes the derivation as a parameter.

package gatecli

import (
	"cmp"
	"context"
	"fmt"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/dotnetimpact"
	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/importimpact"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/tentrun"
)

// dirGroup holds the tiers of a call that run in one directory, and that directory.
type dirGroup struct {
	dir   string
	tiers []int
}

// dotnetShares derives the shares of the dotnet scoper.
var dotnetShares = dirShares{
	noun: "test projects",
	cards: func(ctx context.Context, _ gateslot.Config, _ *tentrun.Tent, root, dir string, seeds []planparser.Seed, rules impactset.PathRules) (derivedShare, error) {
		derived, err := dotnetimpact.DeriveCards(ctx, root, dir, seeds, rules.Skips)
		return dotnetShare(dir, derived), err
	},
	diff: func(ctx context.Context, _ gateslot.Config, _ *tentrun.Tent, root, dir, base string, rules impactset.PathRules) (derivedShare, error) {
		derived, err := dotnetimpact.DeriveDiff(ctx, root, dir, base, rules.Skips)
		return dotnetShare(dir, derived), err
	},
}

// dotnetShare returns the share of the tiers that run in dir, from a dotnet derivation.
// A narrowed share holds one module target per selected project, with its class filter terms.
func dotnetShare(dir string, derived dotnetimpact.Scope) derivedShare {
	switch {
	case derived.Whole:
		return derivedShare{share: tierScope{whole: true}, fallback: derived.Fallback}
	case derived.NoTestClass:
		return derivedShare{share: tierScope{noTests: true, unselected: derived.Unselected}}
	}
	share := tierScope{unselected: derived.Unselected}
	for _, project := range derived.Projects {
		share.modules = append(share.modules, moduleTargets{dir: dir, targets: []string{project.Path}, terms: project.Terms, project: project})
	}
	return derivedShare{share: share, unselectedUnder: derived.UnselectedUnderFilter}
}

// shareUnderTierFilter returns what the tier runs of share under its test filter.
// That filter is the call's own `--filter` expressions, or the tier's `gate.tiers.<tier>.filter` when it gives none.
// A share the filter empties is named on request.stderr.
func shareUnderTierFilter(number int, tier gateslot.Tier, request testRequest, share tierScope) tierScope {
	_, callerFilters := takeCallerFilters(request.args)
	filters := testFilters(tier, callerFilters)
	held, expression := strings.Contains(tier.Command, "{filter}"), andFilters(filters)
	outcome := gatecore.DecideFilteredShare(gatecore.FilteredShareFacts{
		Whole: share.whole, NoTests: share.noTests, Modules: len(share.modules), FilterHeld: held, Filters: len(filters), SharedBuild: tier.SharedBuild,
		AnySelected: held && len(filters) > 0 && slices.ContainsFunc(share.modules, func(module moduleTargets) bool {
			return len(module.terms) == 0 || len(module.project.TermsUnderFilter(expression)) > 0
		}),
	})
	switch outcome {
	case gatecore.FilteredShareKept:
		return share
	case gatecore.FilteredShareEmpty:
		return tierScope{unselected: share.unselected}
	}
	printLine(request.stderr, fmt.Sprintf("gate test: the filter of %s, %s, selects none of the test classes the change reaches, so %s runs no test", tierName(number), expression, tierName(number)))
	return tierScope{noTests: outcome == gatecore.FilteredShareNoTest, unselected: share.unselected}
}

// derivedShare is one derivation's share for the tiers of one directory, and the reason of a whole share.
type derivedShare struct {
	share    tierScope
	fallback string
	// reaches reports whether a whole run of tier, whose run directory is the absolute dir, runs file.
	// file is one of the share's targets.
	// It is nil when the targets are no test files.
	reaches func(dir string, tier gateslot.Tier, file string) bool
	// changes tells which of those test files each changed file selects; set with reaches.
	changes []importimpact.Change
	// unselectedUnder returns the changed files that select no test a `dotnet test` filter expression may select.
	// It is nil for a share whose tests no such expression narrows.
	unselectedUnder func(expression string) []string
}

// diffScopeByDir returns the scope of a call in the computed or --base form,
// for a scoper that derives one share per tier directory.
// A tier with no base, or whose declared further inputs the diff changes, runs whole.
// Each derivation is named on request.stderr, with the reason of each share that falls back to whole.
// The scope plans no guard step and no vet step.
func diffScopeByDir(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, root string, request testRequest, form string, green *greenRun,
	derive func(ctx context.Context, dir, base string) (derivedShare, error),
) (scope, error) {
	shares := map[int]tierScope{}
	groups, wholeTiers, _ := diffBaseGroups(ctx, cfg, location, root, request, form, green, hubKeptTiers(cfg, request))
	for _, baseGroup := range groups {
		for _, group := range groupByDir(cfg, baseGroup.Tiers) {
			derived, err := derive(ctx, group.dir, baseGroup.Base)
			if err != nil {
				return scope{}, fmt.Errorf("gate test: cannot derive the scope of the diff from %s: %w; way forward: re-run the same command", baseGroup.Base, err)
			}
			printLine(request.stderr, fmt.Sprintf("gate test: diff scope from %s for %s", baseGroup.Base, tierNames(group.tiers)))
			assignShare(cfg, root, shares, group, derived, request)
		}
	}
	for _, number := range wholeTiers {
		shares[number] = tierScope{whole: true}
	}
	return scope{form: form, tiers: shares}, nil
}

// groupByDir groups numbers by the directory their tier runs in, in the order each directory first appears.
// A tier the config does not declare is left out.
func groupByDir(cfg gateslot.Config, numbers []int) []dirGroup {
	var groups []dirGroup
	for _, number := range numbers {
		tier, err := cfg.Tier(number)
		if err != nil {
			continue
		}
		found := false
		for i := range groups {
			if groups[i].dir == tier.Dir {
				groups[i].tiers = append(groups[i].tiers, number)
				found = true
			}
		}
		if !found {
			groups = append(groups, dirGroup{dir: tier.Dir, tiers: []int{number}})
		}
	}
	return groups
}

// assignShare gives every tier of group what it runs of the share derived holds.
// A tier keeps no test file a whole run of it leaves out, and runs whole when its command would grow too long.
// On a fallback to whole, it prints the reason on request.stderr.
func assignShare(cfg gateslot.Config, root string, shares map[int]tierScope, group dirGroup, derived derivedShare, request testRequest) {
	if derived.share.whole {
		printLine(request.stderr, "gate test: the scope falls back to whole: "+derived.fallback)
	}
	for _, number := range group.tiers {
		tier, _ := cfg.Tier(number)
		shares[number] = tierShareOf(root, number, tier, request, derived)
	}
}

// The extensions of the .NET files a tier command or target names, matched without regard to case.
var (
	projectFileExtensions   = []string{".csproj", ".fsproj", ".vbproj"}
	solutionFileExtensions  = []string{".sln", ".slnx"}
	builtAssemblyExtensions = []string{".dll", ".exe"}
)

// sharedPropsFile is the build file whose settings every project below its directory takes.
const sharedPropsFile = "Directory.Build.props"

// unrunProjectLines returns one stderr line per test project of sc that no run of runs reaches, in path order.
// It considers only the projects selected for runs whose command takes no targets.
// A run or a tier of another language than cfg's own reaches none.
// Each line says the pass is not green for its project, and names the way forward:
// running the lowest declared tier, not manual, whose command reaches the project.
// When that is a tier3 that is not billed, the call named is the one that runs one test at a time.
// With no such tier, the way forward is to add `{targets}` to a tier's command with `lym config gate`.
// root is the worktree.
func unrunProjectLines(cfg gateslot.Config, root string, runs []tierRun, sc scope) []string {
	runs = slices.DeleteFunc(slices.Clone(runs), func(run tierRun) bool { return isOtherLanguageTier(cfg, run.number) })
	var projects []selectedProject
	for _, run := range runs {
		if !gateslot.HoldsTargets(run.tier.Command) {
			for _, module := range sc.forTier(run.number).modules {
				for _, target := range module.targets {
					file := resolveRunDir(resolveRunDir(root, module.dir), strings.ReplaceAll(target, `\`, "/"))
					projects = append(projects, selectedProject{name: target, file: file})
				}
			}
		}
	}
	slices.SortFunc(projects, func(a, b selectedProject) int {
		return cmp.Or(strings.Compare(a.name, b.name), strings.Compare(a.file, b.file))
	})
	var lines []string
	for _, project := range slices.Compact(projects) {
		if slices.ContainsFunc(runs, func(run tierRun) bool { return runReachesProject(run, root, project.file) }) {
			continue
		}
		wayForward := "no declared tier's command reaches it, so the prime adds {targets} to a tier's command with \"lym config gate\", and the same command runs again"
		if number, holdsTargets, found := lowestTierReaching(cfg, root, project.file); found {
			call := "lym gate test --tier " + strconv.Itoa(number)
			if holdsTargets {
				call += " " + project.name
			}
			wayForward = "run \"" + call + "\""
			if one := oneTestCallFor(cfg, number); one != "" {
				wayForward = "run \"" + one + "\"" + oneTestAtATime
			}
		}
		lines = append(lines, fmt.Sprintf("gate test: the scope selected tests in %s, and no tier this call runs reaches that project, so this pass is not green for it; way forward: %s", project.name, wayForward))
	}
	return lines
}

// selectedProject is one test project that a scope selected.
type selectedProject struct {
	// name is the project as the scope names it, a path from its tier's run directory.
	name string
	// file is the project file's path under the worktree root.
	file string
}

// runReachesProject reports whether run runs the test project whose file is projectFile, a path under root.
// A run with no invocation runs nothing.
// A run whose command takes targets runs the projects its invocations' targets name;
// any other run runs those its command's words name.
func runReachesProject(run tierRun, root, projectFile string) bool {
	if len(run.invocations) == 0 {
		return false
	}
	if !gateslot.HoldsTargets(run.tier.Command) {
		dir := resolveRunDir(root, run.tier.Dir)
		return commandRunsProject(dir, run.tier.Command, moduleKey(dir, projectFile))
	}
	return slices.ContainsFunc(run.invocations, func(inv invocation) bool {
		dir := resolveRunDir(root, inv.dir)
		return targetsRunProject(dir, inv.targets, moduleKey(dir, projectFile))
	})
}

// lowestTierReaching returns the lowest declared tier whose command reaches the project whose file is projectFile.
// projectFile is a path under root, the worktree.
// It leaves out manual tiers and those of another language than cfg's own.
// It also reports whether that command takes targets, which reach every project.
// The last result is false when no such tier exists.
func lowestTierReaching(cfg gateslot.Config, root, projectFile string) (number int, holdsTargets, found bool) {
	numbers := make([]int, 0, len(cfg.Tiers))
	for key := range cfg.Tiers {
		parsed, _ := strconv.Atoi(strings.TrimPrefix(key, "tier"))
		numbers = append(numbers, parsed)
	}
	sort.Ints(numbers)
	for _, candidate := range numbers {
		tier := cfg.Tiers[tierName(candidate)]
		dir := resolveRunDir(root, tier.Dir)
		switch {
		case tier.Manual || !cfg.OfViewedLanguage(tier):
		case gateslot.HoldsTargets(tier.Command):
			return candidate, true, true
		case commandRunsProject(dir, tier.Command, moduleKey(dir, projectFile)):
			return candidate, false, true
		}
	}
	return 0, false, false
}

// namesProject reports whether one of files, slash paths of project and built assembly files, is of the test project.
// project is a slash path.
// A built assembly is of the project of the same name.
func namesProject(files []string, project string) bool {
	project = strings.ToLower(project)
	return slices.ContainsFunc(files, func(file string) bool {
		file = strings.ToLower(file)
		extension := path.Ext(file)
		if slices.Contains(builtAssemblyExtensions, extension) {
			return path.Base(strings.TrimSuffix(file, extension)) == strings.TrimSuffix(path.Base(project), path.Ext(project))
		}
		return isSameProjectFile(file, project)
	})
}

// isSameProjectFile reports whether word, a project file named by a command, is the project at projectPath.
// Both are lowercase and slash-separated.
// A bare file name matches the project's file name.
// A word with a directory part matches when one path is the other, or ends at a directory boundary with it.
// A command word and a project path may be relative to different directories.
func isSameProjectFile(word, projectPath string) bool {
	word, projectPath = path.Clean(word), path.Clean(projectPath)
	if !strings.Contains(word, "/") {
		return path.Base(projectPath) == word
	}
	return word == projectPath || strings.HasSuffix(projectPath, "/"+word) || strings.HasSuffix(word, "/"+projectPath)
}
