// cardtiers.go picks the extra tiers that a scope's files bring into a gate run:
// tiers whose build tag adds a file to a scope package, and tier1 for packages with tier1 tests and a changed test file.
// It also names the changed tests that no run reaches, with the command that runs them.

package gatecli

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
)

// tagTiers returns the numbers, ascending, of the tiers cfg declares
// whose build tag `tierN` alone adds a `.go` file to a package.
// The package directories lie under root.
// A tier of another language than cfg's own is left out.
// Matching uses the host's GOOS and GOARCH.
func tagTiers(cfg gateslot.Config, root string, modules []moduleTargets) []int {
	var dirs []string
	for _, module := range modules {
		for _, target := range module.targets {
			dirs = append(dirs, filepath.Join(root, filepath.FromSlash(module.dir), filepath.FromSlash(target)))
		}
	}
	var numbers []int
	for key, tier := range cfg.Tiers {
		number, err := strconv.Atoi(strings.TrimPrefix(key, "tier"))
		if err != nil || !cfg.OfViewedLanguage(tier) {
			continue
		}
		tagged := build.Default
		tagged.BuildTags = []string{tierName(number)}
		if slices.ContainsFunc(dirs, func(dir string) bool { return tagAddsFile(tagged, dir) }) {
			numbers = append(numbers, number)
		}
	}
	slices.Sort(numbers)
	return numbers
}

// tagAddsFile reports whether dir directly holds a `.go` file that matches the build tags of tagged.
// Only a file that a build without tags leaves out counts.
func tagAddsFile(tagged build.Context, dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	plain := build.Default
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") {
			continue
		}
		withTag, err := tagged.MatchFile(dir, name)
		if err != nil || !withTag {
			continue
		}
		if withoutTag, err := plain.MatchFile(dir, name); err == nil && !withoutTag {
			return true
		}
	}
	return false
}

// scopePackage is one package of a narrower scope: the index of its module and its module-relative target.
type scopePackage struct {
	module int
	target string
}

// editedTier is the integration tier that a scope runs over the packages where the change edits a test file.
const editedTier = 1

// withEditedTiers returns sc with a share for tier1 over the packages that hold tier1 tests and a changed `_test.go` file.
// The share lists those packages in scope order and carries the watch skip of sc.
// sc is the scope of a card, or of a gate key of the scope `own`.
// The share is added only when tier1 is declared in cfg's own language and not manual,
// the call neither lists tier1 nor a tier that covers it,
// tier1's command takes targets, neither tier1 nor the call turns carrying off,
// and tier1's command holds `{args}` when the call passes extra arguments.
// The request's stderr gets a line naming tier1 and its packages.
// sc is returned unchanged otherwise, including when its changes were not read.
func withEditedTiers(cfg gateslot.Config, request testRequest, root string, sc scope) scope {
	if !sc.changesRead {
		return sc
	}
	listed := runTiers(cfg, keptTiers(cfg, request))
	tier, declared := cfg.Tiers[tierName(editedTier)]
	eligible := declared && cfg.OfViewedLanguage(tier) && !slices.Contains(listed, editedTier) && !tier.Manual && !tier.NoCarry && !request.noCarry &&
		gateslot.HoldsTargets(tier.Command) && (len(request.args) == 0 || strings.Contains(tier.Command, "{args}"))
	if !eligible {
		return sc
	}

	packages := scopePackages(sc)
	edited := map[scopePackage]bool{}
	visited := map[scopePackage]bool{}
	for _, changed := range sc.changed {
		pkg, inScope := packages[path.Dir(changed)]
		if !inScope || visited[pkg] || !strings.HasSuffix(changed, "_test.go") {
			continue
		}
		visited[pkg] = true
		if slices.Contains(packageTestTiers(filepath.Join(root, filepath.FromSlash(path.Dir(changed)))), editedTier) {
			edited[pkg] = true
		}
	}
	if len(edited) == 0 {
		return sc
	}

	share := tierScope{skip: sc.skip}
	var dirs []string
	for i, module := range sc.modules {
		var targets []string
		for _, target := range module.targets {
			if edited[scopePackage{module: i, target: target}] {
				targets = append(targets, target)
				dirs = append(dirs, path.Join(module.dir, strings.TrimPrefix(target, "./")))
			}
		}
		if len(targets) > 0 {
			share.modules = append(share.modules, moduleTargets{dir: module.dir, targets: targets})
		}
	}
	if sc.tiers == nil {
		sc.tiers = map[int]tierScope{}
	}
	sc.tiers[editedTier] = share
	sc.editedTiers = append(sc.editedTiers, editedTier)
	printLine(request.stderr, fmt.Sprintf("gate test: the change edits test files in %s, so %s runs over those packages too", renderTargetList(dirs, ", ", "packages"), tierName(editedTier)))
	return sc
}

// scopePackages maps the worktree-relative directory of each package of sc's modules to that package.
func scopePackages(sc scope) map[string]scopePackage {
	packages := map[string]scopePackage{}
	for i, module := range sc.modules {
		for _, target := range module.targets {
			packages[path.Join(module.dir, strings.TrimPrefix(target, "./"))] = scopePackage{module: i, target: target}
		}
	}
	return packages
}

// unrunEditedTestLines returns the lines naming the tests in the changed test files of sc that the call leaves unrun.
// sc is the scope of a card, or of a gate key of the scope `own`.
// sc must have its guard tests scanned.
// plan lists the runs the call reached.
// A test counts when neither plan nor the guard step runs it and its tier is declared in cfg's own language.
// A manual tier does not count, since only a call that names it runs it.
// Only a changed `_test.go` file in a package of sc counts.
// Each line names the unrun tests of one tier in one package and the call that runs them through that tier.
// It returns no lines when sc's changes were not read.
func unrunEditedTestLines(cfg gateslot.Config, root string, sc scope, plan []tierRun) []string {
	if !sc.changesRead {
		return nil
	}
	packages := scopePackages(sc)
	unrun := map[int]map[string][]string{}
	for _, changed := range sc.changed {
		dir := path.Dir(changed)
		if _, inScope := packages[dir]; !inScope || !strings.HasSuffix(changed, "_test.go") {
			continue
		}
		for number, names := range testFunctionTiers(filepath.Join(root, filepath.FromSlash(changed))) {
			if tier, declared := cfg.Tiers[tierName(number)]; !declared || tier.Manual || !cfg.OfViewedLanguage(tier) {
				continue
			}
			for _, name := range names {
				if callRunsTest(plan, sc, number, sc.modules[packages[dir].module].dir, dir, name) {
					continue
				}
				if unrun[number] == nil {
					unrun[number] = map[string][]string{}
				}
				unrun[number][dir] = append(unrun[number][dir], name)
			}
		}
	}
	var lines []string
	for _, number := range slices.Sorted(maps.Keys(unrun)) {
		for _, dir := range slices.Sorted(maps.Keys(unrun[number])) {
			names := slices.Compact(slices.Sorted(slices.Values(unrun[number][dir])))
			pkg := packages[dir]
			lines = append(lines, gateslot.UnrunTestsPrefix+tierName(number)+gateslot.UnrunTestsIn+dir+
				gateslot.UnrunTestsNotRun+strings.Join(names, ", ")+
				gateslot.UnrunTestsWayForward+tierTestsCall(cfg, number, sc.modules[pkg.module].dir, pkg.target, names))
		}
	}
	return lines
}

// callRunsTest reports whether the call runs the test name of tier number.
// The test's package is in the worktree-relative directory dir of the module at moduleDir.
// A guard run of plan for that tier runs it when the guard tests of sc list it.
// A listed run of plan does when it is or covers the tier, holds the package and does not skip the test as held.
func callRunsTest(plan []tierRun, sc scope, number int, moduleDir, dir, name string) bool {
	guarded := false
	for guardPackage, names := range sc.guards[number] {
		guarded = guarded || (path.Join(sc.guardDir, guardPackage) == dir && slices.Contains(names, name))
	}
	return slices.ContainsFunc(plan, func(run tierRun) bool {
		switch {
		case run.vetStep:
			return false
		case run.guardStep:
			return guarded && run.number == number
		}
		return (run.number == number || slices.Contains(run.tier.Covers, number)) && !slices.Contains(run.held, name) &&
			slices.ContainsFunc(run.invocations, func(call invocation) bool { return invocationHolds(call, moduleDir, dir) })
	})
}

// invocationHolds reports whether the targets of call name the package in the directory dir of the module at moduleDir.
// Both directories are worktree-relative.
// An invocation with no targets holds every package.
// A wildcard holds no package of a module nested below the directory the call runs in.
func invocationHolds(call invocation, moduleDir, dir string) bool {
	if len(call.targets) == 0 {
		return true
	}
	return slices.ContainsFunc(call.targets, func(target string) bool {
		tree, wildcard := strings.CutSuffix(target, "...")
		if !wildcard {
			return path.Join(call.dir, target) == dir
		}
		return dirWithin(dir, path.Join(call.dir, tree)) && dirWithin(path.Join(call.dir), path.Join(moduleDir))
	})
}

// dirWithin reports whether the cleaned relative directory dir is base or lies below it.
func dirWithin(dir, base string) bool {
	return base == "." || base == "" || dir == base || strings.HasPrefix(dir, base+"/")
}

// tierTestsCall returns the `lym gate test` call that runs the tests names through tier number.
// They are tests of the package target in the module at moduleDir.
// A tier whose command takes no targets cannot narrow to them, so the call runs the tier whole.
// One whose command takes targets but no {args} narrows to the package alone.
// A tier3 that is not billed gets the call that runs one of them at a time.
func tierTestsCall(cfg gateslot.Config, number int, moduleDir, target string, names []string) string {
	if call := oneTestCallFor(cfg, number); call != "" {
		return call + oneTestAtATime
	}
	tier := cfg.Tiers[tierName(number)]
	if !gateslot.HoldsTargets(tier.Command) {
		return fmt.Sprintf("lym gate test --tier %d", number)
	}
	inModule := ""
	if moduleDir != "." {
		inModule = "-C " + moduleDir + " "
	}
	call := fmt.Sprintf("lym gate test %s--tier %d %s", inModule, number, target)
	if !strings.Contains(tier.Command, "{args}") {
		return call
	}
	return call + " -- " + gateslot.UnrunTestsFilterOpen + strings.Join(names, "|") + gateslot.UnrunTestsFilterClose
}

// testFunctionTiers maps each tier to the names of the top-level tests in the test file at file that run in it.
func testFunctionTiers(file string) map[int][]string {
	parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ParseComments)
	if err != nil {
		return nil
	}
	return parsedTestTiers(parsed)
}

// parsedTestTiers maps each tier to the names of the top-level tests of the parsed test file that run in it.
// A test runs in the tier its opening `tiergate.Require` call names, else in the tier the file's build constraint names.
// In the network module, a test names its tier through `tiercheck.Require`.
func parsedTestTiers(parsed *ast.File) map[int][]string {
	tiers := map[int][]string{}
	for _, decl := range parsed.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || !strings.HasPrefix(fn.Name.Name, "Test") || fn.Name.Name == "TestMain" {
			continue
		}
		tier, required := impactset.RequiredTier(parsed, fn)
		if !required {
			tier = impactset.FileTier(parsed)
		}
		tiers[tier] = append(tiers[tier], fn.Name.Name)
	}
	return tiers
}

// packageTestTiers returns the tiers, ascending, of the `_test.go` files directly in dir.
func packageTestTiers(dir string) []int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var tiers []int
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), "_test.go") {
			tiers = append(tiers, testFileTiers(filepath.Join(dir, entry.Name()))...)
		}
	}
	slices.Sort(tiers)
	return slices.Compact(tiers)
}

// testFileTiers returns the tiers of the test file at file, ascending.
// They are the tiers its functions name in an opening Require call.
// That call is `tiergate.Require`, or `tiercheck.Require` in the network module.
// A file with no such call has the one tier its build constraint names, 0 when it names none.
func testFileTiers(file string) []int {
	parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ParseComments)
	if err != nil {
		return nil
	}
	var tiers []int
	for _, decl := range parsed.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok {
			if tier, ok := impactset.RequiredTier(parsed, fn); ok {
				tiers = append(tiers, tier)
			}
		}
	}
	if len(tiers) == 0 {
		return []int{impactset.FileTier(parsed)}
	}
	slices.Sort(tiers)
	return slices.Compact(tiers)
}
