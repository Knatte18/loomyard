// dotnetscope.go computes the scope of a call under the dotnet scoper:
// the test projects and class filter terms each listed tier narrows to.
// It also names the selected test projects that no run of the call reaches.
// It holds the per-directory diff scope, which takes the derivation as a parameter.

package gatecli

import (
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
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// dirGroup holds the tiers of a call that run in one directory, and that directory.
type dirGroup struct {
	dir   string
	tiers []int
}

// dotnetScope returns the scope of a call under the dotnet scoper, in the computed, --base or --card form.
// The --card form derives from the seeds of the named cards;
// the computed and --base forms derive from the diff from each tier's base.
// A tier whose derivation cannot narrow runs whole, and the reason is named on request.stderr.
// A tier whose derivation finds no test class gets a share that selects no test.
// The scope plans no guard step and no vet step.
func dotnetScope(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, root string, request testRequest, form string, seeds []planparser.Seed, green *greenRun) (scope, error) {
	shares := map[int]tierScope{}
	if form == scopeCard {
		for _, group := range groupByDir(cfg, hubKeptTiers(cfg, request)) {
			derived, err := dotnetimpact.DeriveCards(ctx, root, group.dir, seeds, folderPathRules(cfg, root, group.dir, request.stderr).Skips)
			if err != nil {
				return scope{}, fmt.Errorf("gate test: cannot derive the test projects of the cards: %w; way forward: re-run the same command", err)
			}
			assignShare(shares, group, dotnetShare(group.dir, derived), request)
		}
		return scope{form: form, tiers: shares}, nil
	}
	return diffScopeByDir(ctx, cfg, location, root, request, form, green, func(ctx context.Context, dir, base string) (derivedShare, error) {
		return dotnetDiffShare(ctx, cfg, root, dir, base, folderPathRules(cfg, root, dir, request.stderr))
	})
}

// dotnetDiffShare returns the share of the tiers that run in dir from the dotnet derivation of the diff from base.
// The derivation passes over the files rules names.
func dotnetDiffShare(ctx context.Context, _ gateslot.Config, root, dir, base string, rules impactset.PathRules) (derivedShare, error) {
	derived, err := dotnetimpact.DeriveDiff(ctx, root, dir, base, rules.Skips)
	return dotnetShare(dir, derived), err
}

// dotnetShare returns the share of the tiers that run in dir, from a dotnet derivation.
// A narrowed share holds one module target per selected project, with its class filter terms.
func dotnetShare(dir string, derived dotnetimpact.Scope) derivedShare {
	switch {
	case derived.Whole:
		return derivedShare{share: tierScope{whole: true}, fallback: derived.Fallback}
	case derived.NoTestClass:
		return derivedShare{share: tierScope{noTests: true}}
	}
	share := tierScope{}
	for _, project := range derived.Projects {
		share.modules = append(share.modules, moduleTargets{dir: dir, targets: []string{project.Path}, terms: project.Terms, project: project})
	}
	return derivedShare{share: share}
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
		return tierScope{}
	}
	printLine(request.stderr, fmt.Sprintf("gate test: the filter of %s, %s, selects none of the test classes the change reaches, so %s runs no test", tierName(number), expression, tierName(number)))
	return tierScope{noTests: outcome == gatecore.FilteredShareNoTest}
}

// derivedShare is one derivation's share for the tiers of one directory, and the reason of a whole share.
type derivedShare struct {
	share    tierScope
	fallback string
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
	groups, wholeTiers := diffBaseGroups(ctx, cfg, location, root, request, form, green, hubKeptTiers(cfg, request))
	for _, baseGroup := range groups {
		for _, group := range groupByDir(cfg, baseGroup.Tiers) {
			derived, err := derive(ctx, group.dir, baseGroup.Base)
			if err != nil {
				return scope{}, fmt.Errorf("gate test: cannot derive the scope of the diff from %s: %w; way forward: re-run the same command", baseGroup.Base, err)
			}
			printLine(request.stderr, fmt.Sprintf("gate test: diff scope from %s for %s", baseGroup.Base, tierNames(group.tiers)))
			assignShare(shares, group, derived, request)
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

// assignShare gives every tier of group the share derived holds.
// On a fallback to whole, it prints the reason on request.stderr.
func assignShare(shares map[int]tierScope, group dirGroup, derived derivedShare, request testRequest) {
	if derived.share.whole {
		printLine(request.stderr, "gate test: the scope falls back to whole: "+derived.fallback)
	}
	for _, number := range group.tiers {
		shares[number] = derived.share
	}
}

// The extensions of the .NET files a tier command or target names, matched without regard to case.
var (
	projectFileExtensions   = []string{".csproj", ".fsproj", ".vbproj"}
	solutionFileExtensions  = []string{".sln", ".slnx"}
	builtAssemblyExtensions = []string{".dll", ".exe"}
)

// unrunProjectLines returns one stderr line per test project of sc that no run of runs reaches, in path order.
// It considers only the projects selected for runs whose command takes no targets.
// A run or a tier of another language than cfg's own reaches none.
// Each line says the pass is not green for its project, and names the way forward:
// running the lowest declared tier, not manual, whose command reaches the project.
// When that is a tier3 that is not billed, the call named is the one that runs one test at a time.
// With no such tier, the way forward is to add `{targets}` to a tier's command with `lym config gate`.
func unrunProjectLines(cfg gateslot.Config, runs []tierRun, sc scope) []string {
	runs = slices.DeleteFunc(slices.Clone(runs), func(run tierRun) bool { return isOtherLanguageTier(cfg, run.number) })
	var projects []string
	for _, run := range runs {
		if !gateslot.HoldsTargets(run.tier.Command) {
			for _, module := range sc.forTier(run.number).modules {
				projects = append(projects, module.targets...)
			}
		}
	}
	slices.Sort(projects)
	var lines []string
	for _, project := range slices.Compact(projects) {
		if slices.ContainsFunc(runs, func(run tierRun) bool { return runReachesProject(run, project) }) {
			continue
		}
		wayForward := "no declared tier's command reaches it, so the prime adds {targets} to a tier's command with \"lym config gate\", and the same command runs again"
		if number, holdsTargets, found := lowestTierReaching(cfg, project); found {
			call := "lym gate test --tier " + strconv.Itoa(number)
			if holdsTargets {
				call += " " + project
			}
			wayForward = "run \"" + call + "\""
			if one := oneTestCallFor(cfg, number); one != "" {
				wayForward = "run \"" + one + "\"" + oneTestAtATime
			}
		}
		lines = append(lines, fmt.Sprintf("gate test: the scope selected tests in %s, and no tier this call runs reaches that project, so this pass is not green for it; way forward: %s", project, wayForward))
	}
	return lines
}

// runReachesProject reports whether run runs the test project at projectPath.
// A run with no invocation runs nothing.
// A run whose command takes targets runs the projects its invocations' targets name;
// any other run runs those its command's words name.
func runReachesProject(run tierRun, projectPath string) bool {
	if len(run.invocations) == 0 {
		return false
	}
	if !gateslot.HoldsTargets(run.tier.Command) {
		return namesProject(strings.Fields(run.tier.Command), projectPath)
	}
	return slices.ContainsFunc(run.invocations, func(inv invocation) bool { return namesProject(inv.targets, projectPath) })
}

// lowestTierReaching returns the lowest declared tier whose command reaches the project at projectPath.
// It leaves out manual tiers and those of another language than cfg's own.
// It also reports whether that command takes targets, which reach every project.
// The last result is false when no such tier exists.
func lowestTierReaching(cfg gateslot.Config, projectPath string) (number int, holdsTargets, found bool) {
	numbers := make([]int, 0, len(cfg.Tiers))
	for key := range cfg.Tiers {
		parsed, _ := strconv.Atoi(strings.TrimPrefix(key, "tier"))
		numbers = append(numbers, parsed)
	}
	sort.Ints(numbers)
	for _, candidate := range numbers {
		tier := cfg.Tiers[tierName(candidate)]
		switch {
		case tier.Manual || !cfg.OfViewedLanguage(tier):
		case gateslot.HoldsTargets(tier.Command):
			return candidate, true, true
		case namesProject(strings.Fields(tier.Command), projectPath):
			return candidate, false, true
		}
	}
	return 0, false, false
}

// namesProject reports whether words, a command's words or a run's targets, run the test project at projectPath.
// Words naming a solution file, or naming no project, solution or built assembly file, run it,
// because lym cannot tell which projects such words reach.
// A built assembly named among the words runs the project of the same name;
// words naming only other assemblies run no project.
// Otherwise they run it when one of the project files they name is that project.
func namesProject(words []string, projectPath string) bool {
	project := strings.ToLower(strings.ReplaceAll(projectPath, `\`, "/"))
	namesAny := false
	for _, word := range words {
		word = strings.ToLower(strings.ReplaceAll(strings.Trim(word, `"'`), `\`, "/"))
		extension := path.Ext(word)
		switch {
		case slices.Contains(solutionFileExtensions, extension):
			return true
		case slices.Contains(builtAssemblyExtensions, extension):
			namesAny = true
			if path.Base(strings.TrimSuffix(word, extension)) == strings.TrimSuffix(path.Base(project), path.Ext(project)) {
				return true
			}
		case slices.Contains(projectFileExtensions, extension):
			namesAny = true
			if isSameProjectFile(word, project) {
				return true
			}
		}
	}
	return !namesAny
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
