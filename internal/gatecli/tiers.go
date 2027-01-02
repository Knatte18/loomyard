// tiers.go plans the tier runs of one `lym gate test` call from the loaded gate config and the request.
// It also renders a tier's command.

package gatecli

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/verifyrun"
)

// The scope forms a tier run is labelled with in its summary line and run record.
const (
	scopeTargets = "targets"
	scopeAll     = "all"
	scopeGuard   = "guard"
	scopeVet     = "vet"
)

// roleClause closes every refusal that sends the caller to `lym config gate`: the steps need the prime,
// so any other session reports and the orch takes them.
const roleClause = gateslot.RoleClause

// optionWord matches a command-line word that is an option: one that starts with `-`,
// or a slash switch such as `/nologo` or `/p:Name=value`.
// An absolute path of more than one segment does not match.
var optionWord = regexp.MustCompile(`^(-|/[A-Za-z]+(:|$))`)

// invocation is one run of a tier's command: the directory it runs in and the words its {targets} takes.
type invocation struct {
	// dir is the run directory, relative to the worktree root unless absolute.
	dir     string
	targets []string
	// terms are the class filter terms of a dotnet invocation; empty for a project that runs whole and for every other one.
	terms []string
	// partial marks a dotnet invocation that carries terms, which never counts as a whole pass.
	partial bool
	// share marks an invocation that runs a narrowed share of the tier on a computed, base or card scope.
	// Its {args} take the share words of the tier's counter kind.
	share bool
}

// tierRun is one tier a call runs: the tier, the label of its scope and the invocations of its command.
// The guard step is the last tierRun of a plan, and its targets are filled when the guard scan has run.
type tierRun struct {
	number int
	tier   gateslot.Tier
	// scopeForm labels the run in its summary line and record.
	scopeForm   string
	invocations []invocation
	// packageless are the whole-run invocations left out of invocations, since their directories hold no package.
	// A pass records them green beside those that ran.
	packageless []invocation
	// args are the words that fill the command's {args}.
	args []string
	// junitFile is the file the gate's results words of a `results: junit` tier name, and it stays after counting.
	// A tier run leaves it empty to have the gate write the file into a temp directory it removes.
	// Every invocation writes the same file, so a caller sets it only for a run of one invocation.
	junitFile string
	// trxDir is an existing directory in which the TRX files of each invocation stay, in a directory of its own.
	// A tier run leaves it empty to have the gate write them into a temp directory it removes.
	trxDir string
	// trxForced is set when the call asks for the TRX files and the tier itself declares none.
	trxForced bool
	// trxForSkips marks a run whose TRX files are read for why its tests skipped alone, so the console's counts stand.
	// Such a file set may lack a project whose runner writes none.
	trxForSkips bool
	// guardStep marks the run of a tier's command over the guard tests of the files that belong to that tier.
	guardStep bool
	// vetStep marks a run of go vet under a tier's build tag.
	// It runs over a --card scope's packages, or over the packages a change can break that no listed run holds.
	vetStep bool
	// build is the build step of a shared_build tier, and the zero BuildStep for any other run.
	build gateslot.BuildStep
	// buildOnly marks a shared_build tier whose share selected no test: it runs only the build step.
	buildOnly bool
	// noCode marks a tier with no invocation for want of code to test:
	// the repository holds none, or none of the tier's run directories does.
	noCode bool
	// skip names the `//lym:watch` and held tests whose `-skip` filter args carries, so their absence leaves no tier empty.
	skip []string
	// skipIn maps the import path of each package that holds watched tests of skip to those tests; nil leaves them untold.
	skipIn map[string][]impactset.WatchedTest
	// held names the `//lym:only` tests of skip that the call's key holds back, sorted; empty when none is skipped so.
	// A green entry of the run records them apart from its args.
	held []string
	// unheldArgs are args without the held tests in the skip filter, which a green entry records; read only when held is set.
	unheldArgs []string
	// otherTiers are the declared tiers no listed run of the call's plan is or covers, ascending.
	// A run that reports no test under a filter of the call's own names them.
	otherTiers []int
	// reusedFrom names, by log path, the earlier passes of the targets the green record took out of this run.
	// The run's records carry them; it is empty for a run the record took nothing out of.
	reusedFrom []string
	// coveredTiers holds the declaration of each tier the run's tier covers, by number.
	// It is nil for a guard or vet run, whose packages all run under the tier's own command.
	coveredTiers map[int]gateslot.Tier
	// noGoExtras marks a listed run of a tier Go's extras do not act on.
	// Its {test_targets} takes every target, a tier asking for a prebuilt `lym` builds it, and it gets no line about Go.
	noGoExtras bool
	// measuresLoad has a farm read the load of its CPUs around the run.
	measuresLoad bool
	// farm is the farm block of the run's language in a farm attempt, and nil in any other run.
	farm *langtable.Farm
	// language is the row of the run's language in a farm attempt, and the zero row in any other run.
	language langtable.Row
	// farmSettings are the environment entries the languages of the hub's farm runs set, in a farm attempt.
	farmSettings []string
}

// greenArgs returns the args a green entry of run records and matches on: args without the held tests' skip.
func (run tierRun) greenArgs() []string {
	if len(run.held) == 0 {
		return run.args
	}
	return run.unheldArgs
}

// tierNamePrefix is the word before a tier's number in its gate.yaml key and label.
const tierNamePrefix = "tier"

// tierName returns the gate.yaml key and the label of tier number.
func tierName(number int) string {
	return tierNamePrefix + strconv.Itoa(number)
}

// filterInPlaceOfTargets returns the way-forward clause that selects tests by a filter after `--` instead of by targets.
// It names the call form over the tiers numbered numbers.
// It is empty when a command of theirs holds no {args}, since such a command takes no words after `--`.
// It also names the words that print a passing test's output, where a tier's runner hides that output.
func filterInPlaceOfTargets(numbers []int, tiers map[int]gateslot.Tier) string {
	flags := make([]string, len(numbers))
	var outputWords []string
	for i, number := range numbers {
		if !strings.Contains(tiers[number].Command, "{args}") {
			return ""
		}
		flags[i] = "--tier " + strconv.Itoa(number)
		if words := counterKindOf(tiers[number]).passingOutputWords; words != "" && !slices.Contains(outputWords, words) {
			outputWords = append(outputWords, words)
		}
	}
	clause := fmt.Sprintf(", or select tests by a filter after \"--\" in their place, which fills each command's {args}, as in lym gate test %s -- <a filter selecting the tests>", strings.Join(flags, " "))
	if len(outputWords) > 0 {
		clause += fmt.Sprintf(" (add %s after the filter to see a passing test's own output, which the runner otherwise hides)", strings.Join(outputWords, " or "))
	}
	return clause
}

// planTierRuns builds the run list of request over cfg and the scope sc without touching the disk.
// It lists the tiers ascending, with the tiers another listed tier covers dropped;
// each runs over its own share of the scope.
// The edited tier of sc.editedTiers follows them, over its own share.
// In a hub that takes Go's extras, a --card scope gets one vet run per tier of sc.tagTiers.
// A tier that a listed tier is or covers gets none.
// It adds a tier0 vet run over sc.importers when there are any.
// That run takes the env, parallel and timeout_min of the tier whose directory is the scope's module.
// It adds the guard step when --guards or the scope's form asks for it:
// one guard run per tier that sc.guards holds guard tests for, ascending.
// It leaves out a tier the listed tiers already ran whole.
// It leaves out a tier Go's extras do not act on too, naming its guard tests on request.stderr.
// A marked scope is refused there, since it would run none of the tests marked for such a tier.
// A tier whose share names watched tests to skip gets `-skip '^(<names>)$'` after the call's own words.
// The skip also names every test request.held holds, under every scope form.
// It gets none when those words carry a filter flag or the command holds no {args}.
// A tier Go's extras do not act on gets none either.
// A line on request.stderr names the watched tests, and another the held ones.
// A guard run is returned as a placeholder, without its packages and names.
// A covered tier is named on request.stderr when it has one.
// A tier that a scope selecting no test runs whole is named on request.stderr when it has one.
// A changed file for which a narrowed tier runs no test is named there too, with the call that runs the tier whole.
// So is a tier whose command holds neither {targets} nor {test_targets}, which runs whole over any scope;
// that line prints only once no refusal can follow.
// A tier of sc.otherLanguageTiers gets no run.
// A tier of sc.noCodeTiers whose command takes targets makes no invocation and no build, and a line there says so.
// A call in a checkout of a base runs no shared build of a tier whose language row leaves red_first_shared_build unset.
// A tier of sc.packagelessDirs makes no `./...` invocation in the directories named there, and a line names each.
// One left with no invocation is marked as having no code to test.
func planTierRuns(cfg gateslot.Config, request testRequest, sc scope) ([]tierRun, error) {
	if _, declared := cfg.Tiers[tierName(0)]; !declared {
		return nil, noTier0Refusal()
	}
	if len(request.args) > 0 && request.args[len(request.args)-1] == vstestFilterFlag {
		return nil, fmt.Errorf("gate test: the words after \"--\" end in %s with no expression; way forward: give the expression after %s, then re-run the same command", vstestFilterFlag, vstestFilterFlag)
	}
	numbers := listedTiers(cfg, request)
	tiers := make(map[int]gateslot.Tier, len(numbers))
	coveredTiers := make(map[int]map[int]gateslot.Tier, len(numbers))
	for _, number := range slices.Concat(numbers, sc.editedTiers) {
		tier, err := cfg.Tier(number)
		if err != nil {
			return nil, fmt.Errorf("gate test: %w", err)
		}
		tier.NoCarry = tier.NoCarry || request.noCarry
		// Only a row whose tests run from built output needs the build in a checkout of the base,
		// and the build's own checks, such as a type check, would judge the base instead of the changed tests.
		if request.checkoutRoot != "" && !cfg.LanguageOf(tier).Gate.RedFirstSharedBuild {
			tier.SharedBuild = false
		}
		if request.trxDir != "" {
			tier = writingTRX(tier)
		}
		tiers[number] = tier
		for _, covered := range tier.Covers {
			coveredTier, err := cfg.Tier(covered)
			if err != nil {
				return nil, fmt.Errorf("gate test: %s covers %s: %w", tierName(number), tierName(covered), err)
			}
			if coveredTiers[number] == nil {
				coveredTiers[number] = map[int]gateslot.Tier{}
			}
			coveredTiers[number][covered] = coveredTier
		}
	}

	kept := slices.DeleteFunc(dropCovered(numbers, tiers, request), func(number int) bool { return slices.Contains(sc.otherLanguageTiers, number) })

	runs := make([]tierRun, 0, len(kept)+len(sc.editedTiers)+1)
	// wholeTiers are the kept tiers whose command ignores the scope's targets.
	var wholeTiers []int
	// unrunLines name the nested modules the runs reach and leave untested, and the changed files they run no test for.
	// Like the notices of wholeTiers, they print once no refusal can follow.
	var unrunLines []string
	for _, number := range slices.Concat(kept, sc.editedTiers) {
		tier := tiers[number]
		if len(request.args) > 0 && !strings.Contains(tier.Command, "{args}") {
			return nil, configRefusal("words after \"--\" were given, but the command of %s holds no {args}", tierName(number))
		}
		if _, callerFilters := takeCallerFilters(request.args); len(callerFilters) > 0 && !strings.Contains(tier.Command, "{filter}") && strings.Contains(tier.Command, vstestFilterFlag) {
			return nil, configRefusal("the words after \"--\" carry %s, and the command of %s holds a %s of its own, so dotnet test would get two and refuse the call; "+
				"move the command's filter expression into %s and put {filter} in its place, so the gate ANDs the two", vstestFilterFlag, tierName(number), vstestFilterFlag, tierKeyName(tierName(number), tierFilterLeaf))
		}
		if holds := counterKindOf(tier).holdsFilterset; holds != nil && holds(request.args) && holds(strings.Fields(tier.Command)) {
			return nil, configRefusal("the words after \"--\" carry a filterset, and the command of %s holds one of its own, so cargo-nextest would run every test either one selects; "+
				"take the filterset out of the tier's command", tierName(number))
		}
		// The call fails here, before the tier takes its slots and the shared build runs.
		if refusal := resultsArgsRefusal(number, tier, request.args); refusal != "" {
			return nil, errors.New(refusal)
		}
		share, held, noGoExtras := sc.forTier(number), request.held, !cfg.TakesGoExtras(tier)
		if noGoExtras {
			share, held = withoutGoExtras(share), nil
		}
		if !tierScopeKind(cfg, tier).namesUnrunNestedModules {
			share.unrunNested = nil
		}
		share.noCode = share.noCode && gateslot.HoldsTargets(tier.Command)
		if share.noCode {
			share.noTests = false
			printLine(request.stderr, noCodeLine(cfg.LanguageOf(tier), number))
		}
		if share.noTests && !tier.SharedBuild {
			printLine(request.stderr, fmt.Sprintf("gate test: the scope selected no %s, so %s runs whole", cfg.LanguageOf(tier).Gate.TestUnit, tierName(number)))
		}
		invocations, ignoresTargets := scopeInvocations(cfg, tier, request, share)
		if ignoresTargets {
			wholeTiers = append(wholeTiers, number)
		}
		noCode := share.noCode
		var packageless []invocation
		if empty := sc.packagelessDirs[number]; len(empty) > 0 {
			invocations = slices.DeleteFunc(invocations, func(inv invocation) bool {
				drop := isWholeRunOfAllPackages(inv) && slices.Contains(empty, inv.dir)
				if drop {
					packageless = append(packageless, inv)
				}
				return drop
			})
			noCode = len(invocations) == 0
			for _, dir := range empty {
				printLine(request.stderr, noPackagesLine(number, moduleKey(request.root, dir)))
			}
		}
		if line := unrunNestedLine(cfg, number, tier, request, share); line != "" {
			unrunLines = append(unrunLines, line)
		}
		if line := unselectedFilesLine(cfg, number, request, share, invocations); line != "" {
			unrunLines = append(unrunLines, line)
		}
		run := tierRun{
			number:       number,
			tier:         tier,
			scopeForm:    sc.form,
			invocations:  invocations,
			packageless:  packageless,
			args:         request.args,
			junitFile:    request.junitFile,
			trxDir:       request.trxDir,
			trxForced:    request.trxDir != "" && cfg.Tiers[tierName(number)].ResultsFormat() != langtable.ResultsTRX,
			buildOnly:    tier.SharedBuild && share.noTests && len(invocations) == 0,
			coveredTiers: coveredTiers[number],
			noCode:       noCode,
			noGoExtras:   noGoExtras,
		}
		if tier.SharedBuild {
			run.build = cfg.BuildOf(tier)
		}
		watched := share.skip
		// A caller's own filter decides what runs, so neither skip goes into it.
		if names := unionSorted(watched, held); len(names) > 0 && len(invocations) > 0 && strings.Contains(tier.Command, "{args}") && !slices.ContainsFunc(request.args, isFilterFlag) {
			run.args = append(slices.Clone(request.args), watchSkipArgs(names)...)
			run.skip, run.skipIn = names, share.skipIn
			if len(watched) > 0 {
				printLine(request.stderr, fmt.Sprintf("gate test: %s skips %s, since no changed file matches their //lym:watch patterns", tierName(number), strings.Join(watched, ", ")))
			}
			if len(held) > 0 {
				run.held = held
				run.unheldArgs = slices.Clone(request.args)
				if len(watched) > 0 {
					run.unheldArgs = append(run.unheldArgs, watchSkipArgs(watched)...)
				}
				printHeldLine(request.stderr, number, request.gate, held)
			}
		}
		runs = append(runs, run)
	}
	if sc.form == scopeTargets && len(wholeTiers) == len(kept) {
		names := tierNames(kept)
		return nil, fmt.Errorf("gate test: no command of %s holds {targets} or {test_targets}, so its targets, %s, reach no tier this call runs; way forward: drop the targets to run %s whole%s, or name with --tier a tier whose command takes targets, then re-run the same command; to add {targets} to a tier's command, run \"lym config gate\" from the prime%s", names, renderTargetList(request.targets, " ", "targets"), names, filterInPlaceOfTargets(kept, tiers), roleClause)
	}

	extras := cfg.ExtrasView()
	if sc.form == scopeCard && scopeKindOf(extras).vetsCardTagTiers {
		for _, number := range sc.tagTiers {
			if slices.Contains(numbers, number) || slices.ContainsFunc(kept, func(listed int) bool { return slices.Contains(tiers[listed].Covers, number) }) {
				continue
			}
			tier, err := cfg.Tier(number)
			if err != nil {
				return nil, fmt.Errorf("gate test: %w", err)
			}
			run, err := vetStepRun(number, tier, request.goBinary, sc.modules)
			if err != nil {
				return nil, err
			}
			runs = append(runs, run)
		}
	}
	if len(sc.importers) > 0 {
		moduleTier, err := hubModuleTier(extras)
		if err != nil {
			return nil, err
		}
		run, err := vetStepRun(0, moduleTier, request.goBinary, sc.importers)
		if err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}

	if !request.guards && !sc.guardStep {
		printRunWholeNotices(request, wholeTiers)
		printLines(request.stderr, unrunLines)
		return withOtherTiers(cfg, runs), nil
	}
	if !cfg.GoExtras() {
		return nil, noGuardLanguageRefusal(cfg)
	}

	groupTiers := make([]int, 0, len(sc.guards))
	for number, dirs := range sc.guards {
		if len(dirs) > 0 {
			groupTiers = append(groupTiers, number)
		}
	}
	sort.Ints(groupTiers)
	for _, number := range groupTiers {
		tier, declared := cfg.Tiers[tierName(number)]
		if declared && !cfg.TakesGoExtras(tier) {
			language := cfg.TestedLanguage(tier)
			if sc.form == scopeMarked {
				return nil, configRefusal("--gate %q runs tests marked in files of %s, which is of the %s row, so its command runs none of them", request.gate, tierName(number), language)
			}
			unrunLines = append(unrunLines, unrunGuardsLine(number, language, slices.Sorted(maps.Keys(sc.guards[number]))))
			continue
		}
		if ranWhole(runs, number, sc) {
			continue
		}
		if !declared {
			return nil, configRefusal("the guard step runs the guard and marked tests of %s under its command, but the hub declares no %s", tierName(number), tierName(number))
		}
		if !gateslot.HoldsTargets(tier.Command) || !strings.Contains(tier.Command, "{args}") {
			return nil, configRefusal("the guard step runs the command of %s, which must hold {targets} or {test_targets} and {args}", tierName(number))
		}
		dir := tier.Dir
		switch {
		case sc.guardDir != "":
			dir = sc.guardDir
		case request.dir != "":
			dir = request.dir
		}
		runs = append(runs, tierRun{
			number:      number,
			tier:        tier,
			scopeForm:   scopeGuard,
			invocations: []invocation{{dir: dir}},
			guardStep:   true,
		})
	}
	printRunWholeNotices(request, wholeTiers)
	printLines(request.stderr, unrunLines)
	return withOtherTiers(cfg, runs), nil
}

// noGuardLanguageRefusal returns the refusal of --guards in a hub none of whose languages takes Go's extras.
// It is one of the hub's config when no language of the hub derives targets of its own.
func noGuardLanguageRefusal(cfg gateslot.Config) error {
	needs := fmt.Sprintf("--guards needs a tier of the go row to find the guard tests, but no tier is of that row and the hub's languages in %s are %q",
		gateslot.LanguagesKeyName(), languageNames(cfg))
	wayForward := fmt.Sprintf("drop --guards, or list go in %s and set %s to go on a tier of Go tests", gateslot.LanguagesKeyName(), tierKeyName("<tier>", scoperKey))
	for _, name := range cfg.HubLanguages() {
		if !scopeKindOf(cfg.ViewOf(name)).guardsRefusalIsConfig {
			return errors.New("gate test: " + needs + "; way forward: " + wayForward + ", then re-run the same command")
		}
	}
	return configRefusal("%s; %s", needs, wayForward)
}

// languageNames returns the names of the hub's languages, joined by commas.
func languageNames(cfg gateslot.Config) string {
	return strings.Join(cfg.HubLanguages(), ", ")
}

// withOtherTiers returns runs, each holding in otherTiers the same declared tiers of cfg.
// Those are the tiers that no listed run of runs is or covers.
func withOtherTiers(cfg gateslot.Config, runs []tierRun) []tierRun {
	others := notRunTiers(cfg, runs)
	for i := range runs {
		runs[i].otherTiers = others
	}
	return runs
}

// printRunWholeNotices names on request.stderr each tier of wholeTiers, whose command holds no target placeholder.
// Call it only once no refusal can follow, so that a refused call prints none.
func printRunWholeNotices(request testRequest, wholeTiers []int) {
	for _, number := range wholeTiers {
		printLine(request.stderr, fmt.Sprintf("gate test: the command of %s holds neither {targets} nor {test_targets}, so it runs whole", tierName(number)))
	}
}

// watchSkipArgs returns the go test words that skip the top-level tests names.
func watchSkipArgs(names []string) []string {
	return []string{"-skip", "^(" + strings.Join(names, "|") + ")$"}
}

// scopeInvocations returns the invocations one tier makes over sc, and whether its command ignores the scope's narrowing.
// Explicit targets run in the -C directory, else the tier's dir, under the call's class filter terms.
// Terms make the invocation partial.
// They run in one invocation, or in one each when the scope kind of the tier's row takes one target per invocation.
// Without -C, a target that lies in a module nested in the tier's module runs in that module's directory,
// and the tier's own invocation is left out when no target is left for it.
// A whole scope runs the tier's all_targets, split at spaces, in the tier's dir.
// They run in one invocation each under the same scope kinds, unless one of them is an option.
// It then runs `./...` in the directory of each nested module.
// A narrower scope runs the tier once per module in that module's directory, and the empty scope makes none.
// A dotnet share's module is a selected project.
// Its invocation carries the project's class filter terms and is then partial; a project selected whole has none.
// Neither has one whose test framework refuses the option that would hold them.
// A python share's module is the tier's directory with the selected test files as its targets.
// Each invocation of a narrower scope's modules is marked as a share.
// A scope that selected no test makes no invocation for a tier with shared_build, and runs any other tier whole.
// A tier with carry: false runs whole under every scope form but explicit targets, the empty scope included.
// A command holding neither {targets} nor {test_targets} runs once, whole.
// It does so under explicit targets and under a non-empty narrower scope.
// A marked and a guards-only scope make none, whatever the tier's settings, since only their guard step runs tests.
// Neither does a scope with noCode set, bar one of explicit targets.
func scopeInvocations(cfg gateslot.Config, tier gateslot.Tier, request testRequest, sc scope) (invocations []invocation, ignoresTargets bool) {
	oneTargetEach := tierScopeKind(cfg, tier).oneTargetPerInvocation && gateslot.HoldsTargets(tier.Command)
	allTargets := strings.Fields(tier.AllTargets)
	runsWhole := []invocation{{dir: tier.Dir, targets: allTargets}}
	// An option belongs to the target beside it, so a value that holds one cannot be split.
	// One word or none stays in the one invocation, so a blank value still runs the command.
	if oneTargetEach && len(allTargets) > 1 && !slices.ContainsFunc(allTargets, optionWord.MatchString) {
		runsWhole = nil
		for targets := range slices.Chunk(allTargets, 1) {
			runsWhole = append(runsWhole, invocation{dir: tier.Dir, targets: targets})
		}
	}
	if gateslot.HoldsTargets(tier.Command) {
		for _, dir := range sc.nested[tier.Dir] {
			runsWhole = append(runsWhole, invocation{dir: dir, targets: []string{nestedAllTargets}})
		}
	}
	switch {
	case sc.form == scopeMarked, sc.form == scopeGuardsOnly:
		return nil, false
	case sc.form == scopeTargets:
		dir, own := tier.Dir, request.targets
		var modules []moduleTargets
		switch {
		case request.dir != "":
			dir = request.dir
		case gateslot.HoldsTargets(tier.Command):
			own, modules = splitNestedTargets(request.root, tier.Dir, sc.nested[tier.Dir], request.targets)
		}
		perInvocation := max(len(own), 1)
		if oneTargetEach {
			perInvocation = 1
		}
		for targets := range slices.Chunk(own, perInvocation) {
			terms := termsTakenBy(targets, resolveRunDir(request.root, dir), request.root, request.terms)
			invocations = append(invocations, invocation{dir: dir, targets: targets, terms: terms, partial: len(terms) > 0})
		}
		for _, module := range modules {
			invocations = append(invocations, invocation{dir: module.dir, targets: module.targets})
		}
		return invocations, !gateslot.HoldsTargets(tier.Command)
	case sc.noCode:
		return nil, false
	case sc.whole, tier.NoCarry:
		return runsWhole, false
	case sc.noTests && tier.SharedBuild:
		return nil, false
	case sc.noTests:
		return runsWhole, false
	case len(sc.modules) == 0:
		return nil, false
	case !gateslot.HoldsTargets(tier.Command):
		return runsWhole, true
	}
	for _, module := range sc.modules {
		terms := termsTakenBy(module.targets, resolveRunDir(request.root, module.dir), request.root, module.terms)
		invocations = append(invocations, invocation{dir: module.dir, targets: module.targets, terms: terms, partial: len(terms) > 0, share: true})
	}
	return invocations, false
}

// vetStepRun returns the vet run of the tier numbered number over modules.
// It runs `<goBinary> vet -tags tierN` over each module's packages in that module's directory:
// the run takes the env, parallel and timeout_min of tier, and holds one slot.
func vetStepRun(number int, tier gateslot.Tier, goBinary string, modules []moduleTargets) (tierRun, error) {
	quoted, err := quoteAll([]string{goBinary})
	if err != nil {
		return tierRun{}, err
	}
	invocations := make([]invocation, len(modules))
	for i, module := range modules {
		invocations[i] = invocation{dir: module.dir, targets: module.targets}
	}
	return tierRun{
		number: number,
		tier: gateslot.Tier{
			Command:    quoted[0] + " vet -tags " + tierName(number) + " {targets}",
			Env:        tier.Env,
			Parallel:   tier.Parallel,
			TimeoutMin: tier.TimeoutMin,
			Counter:    langtable.CounterGoJSON.String(),
			Scoper:     tier.Scoper,
			Slots:      1,
		},
		scopeForm:   scopeVet,
		invocations: invocations,
		vetStep:     true,
	}, nil
}

// noTier0Refusal returns the refusal of a call on a hub that declares no tier0, which runs no tier at all.
// It names the command that declares the tier.
// A session that is not the prime cannot run that command and has no other sanctioned way to run tests,
// so the refusal sends it to its parent with the missing key instead.
func noTier0Refusal() error {
	key := tierKey(tierName(0))
	return fmt.Errorf("gate test: the hub declares no tier0, and no call of lym gate test runs a tier until it does, since tier0 is the tier every call without --tier, --upto or --gate runs; "+
		"way forward: declare %s from the prime with %q, then re-run the same command; "+
		"a session that is not the prime cannot declare it, so it reports status: FAILED naming %s to its parent and runs no test any other way",
		key, gateslot.Tier0SetCommand(), key)
}

// configRefusal returns a refusal that sends the caller to `lym config gate` and closes with the role clause.
func configRefusal(format string, args ...any) error {
	return fmt.Errorf("gate test: %s; way forward: fix it with \"lym config gate\" from the prime%s", fmt.Sprintf(format, args...), roleClause)
}

// listedTiers returns the tier numbers request names, ascending and without repeats.
// They are the --tier values and, with --upto N, every tier cfg declares numbered 0 through N that is not manual.
// Each manual tier --upto skips and --tier does not name is named on request.stderr when it has one.
// With --gate it returns the tiers of that key, ascending and without repeats, and with neither flag it returns tier0.
func listedTiers(cfg gateslot.Config, request testRequest) []int {
	if request.gate != "" {
		numbers := slices.Clone(cfg.Gates[request.gate].Tiers)
		sort.Ints(numbers)
		return slices.Compact(numbers)
	}
	if len(request.tiers) == 0 && !request.uptoGiven {
		return []int{0}
	}
	numbers := slices.Clone(request.tiers)
	if request.uptoGiven {
		var declared []int
		for key := range cfg.Tiers {
			if number, _ := strconv.Atoi(strings.TrimPrefix(key, "tier")); number <= request.upto {
				declared = append(declared, number)
			}
		}
		sort.Ints(declared)
		for _, number := range declared {
			switch {
			case !cfg.Tiers[tierName(number)].Manual:
				numbers = append(numbers, number)
			case !slices.Contains(request.tiers, number) && request.stderr != nil:
				fmt.Fprintf(request.stderr, "gate test: %s is manual and runs only when --tier names it\n", tierName(number))
			}
		}
	}
	sort.Ints(numbers)
	return slices.Compact(numbers)
}

// dropCovered returns the tier numbers of numbers that no higher kept tier covers, ascending.
// It names each dropped tier on request.stderr when it has one.
func dropCovered(numbers []int, tiers map[int]gateslot.Tier, request testRequest) []int {
	var kept []int
	for i := len(numbers) - 1; i >= 0; i-- {
		number := numbers[i]
		coveredBy := slices.IndexFunc(kept, func(higher int) bool { return slices.Contains(tiers[higher].Covers, number) })
		if coveredBy < 0 {
			kept = append(kept, number)
			continue
		}
		if request.stderr != nil {
			fmt.Fprintf(request.stderr, "gate test: %s is covered by %s and not run separately\n", tierName(number), tierName(kept[coveredBy]))
		}
	}
	slices.Reverse(kept)
	return kept
}

// ranWhole reports whether a run of runs is the tier number or a tier that covers it, over a whole share of sc.
func ranWhole(runs []tierRun, number int, sc scope) bool {
	return slices.ContainsFunc(runs, func(run tierRun) bool {
		return (run.number == number || slices.Contains(run.tier.Covers, number)) && sc.forTier(run.number).whole
	})
}

// gateShellText is shell text of the gate's own that a tier's command takes as it is, with no quoting added.
// The zero value adds nothing.
type gateShellText struct {
	// argsFront opens {args}.
	argsFront string
	// resultsFile is the one shell word {results_file} renders as.
	resultsFile string
}

// renderTierCommand fills the placeholders of the tier's command.
// They are {targets}, {test_targets}, {args}, {parallel}, {filter}, {test_timeout} and {results_file}.
// Each target and each arg is quoted for the platform shell.
// number is the tier's number and terms are the class filter terms of the invocation.
// testTargets fill {test_targets}: the targets narrowed to the packages that hold a test of the tier.
// {filter} renders each `--filter` of args, or the tier's filter when args carry none.
// The renderings are ANDed together and with the terms ORed together.
// Those `--filter` words then leave {args}, since `dotnet test` refuses a second `--filter`.
// A placeholder the command does not hold is not added, so terms given to a command without {filter} filter nothing.
// own is put in verbatim, outside the quoting the args get.
func renderTierCommand(number int, tier gateslot.Tier, targets, testTargets, terms []string, own gateShellText, args []string) (string, error) {
	var callerFilters []string
	if strings.Contains(tier.Command, "{filter}") {
		args, callerFilters = takeCallerFilters(args)
	}
	quotedTargets, err := quoteAll(targets)
	if err != nil {
		return "", err
	}
	quotedTestTargets, err := quoteAll(testTargets)
	if err != nil {
		return "", err
	}
	quotedArgs, err := quoteAll(args)
	if err != nil {
		return "", err
	}
	if own.argsFront != "" {
		quotedArgs = slices.Insert(quotedArgs, 0, own.argsFront)
	}
	filter := ""
	if strings.Contains(tier.Command, "{filter}") {
		if filter, err = filterArgument(runtime.GOOS, number, tier, callerFilters, terms); err != nil {
			return "", err
		}
	}
	return strings.NewReplacer(
		"{targets}", strings.Join(quotedTargets, " "),
		gateslot.TestTargetsPlaceholder, strings.Join(quotedTestTargets, " "),
		"{args}", strings.Join(quotedArgs, " "),
		"{parallel}", strconv.Itoa(tier.Parallel),
		"{filter}", filter,
		gateslot.TestTimeoutPlaceholder, strconv.Itoa(tier.TestTimeoutMin)+"m",
		gateslot.ResultsFilePlaceholder, own.resultsFile,
	).Replace(tier.Command), nil
}

// filterArgument returns the `--filter` argument for the shell of goos, or "" when there is no expression.
// The expression ANDs each of callerFilters, or the tier's filter when there are none,
// and the terms ORed together, leaving out what is empty.
// A caller's filter names the tests to run, so it replaces the tier's:
// NUnit runs an `[Explicit]` test only when every part of the expression selects it, which a category filter does not.
// Terms that push the expression past the command budget are dropped.
// The other filters then stand alone, so the project runs whole within them.
func filterArgument(goos string, number int, tier gateslot.Tier, callerFilters, terms []string) (string, error) {
	filters := testFilters(tier, callerFilters)
	expression := andFilters(filters)
	if len(terms) > 0 {
		composed := andFilters(append(slices.Clone(filters), strings.Join(terms, "|")))
		if len(composed) > greenCommandBudget {
			logger.Info("gate test: the class filter exceeds the command budget; the project runs without it", "tier", tierName(number), "terms", len(terms))
		} else {
			expression = composed
		}
	}
	if expression == "" {
		return "", nil
	}
	quoted, err := verifyrun.QuoteArg(goos, expression)
	if err != nil {
		return "", fmt.Errorf("gate test: the filter of %s cannot be quoted for the shell: %w; way forward: fix the tier's filter with \"lym config gate\" from the prime%s", tierName(number), err, roleClause)
	}
	return "--filter " + quoted, nil
}

// testFilters returns the filter expressions a run of tier ANDs with its class terms, leaving out what is empty:
// callerFilters, or the tier's own filter when there are none.
func testFilters(tier gateslot.Tier, callerFilters []string) []string {
	filters := slices.Clone(callerFilters)
	if len(filters) == 0 {
		filters = []string{tier.Filter}
	}
	return slices.DeleteFunc(filters, func(filter string) bool { return filter == "" })
}

// andFilters returns filters joined as one VSTest expression that every one of them must match.
// A single filter is returned as it is, and more are each put in parentheses.
func andFilters(filters []string) string {
	if len(filters) < 2 {
		return strings.Join(filters, "")
	}
	return "(" + strings.Join(filters, ")&(") + ")"
}

// vstestFilterFlag is the `dotnet test` option that takes a test filter expression.
const vstestFilterFlag = "--filter"

// takeCallerFilters returns args without its `--filter` words, and the expression each of them carried.
// It reads `--filter X`, `--filter=X` and `--filter:X`.
func takeCallerFilters(args []string) (rest, filters []string) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == vstestFilterFlag && i+1 < len(args):
			filters = append(filters, args[i+1])
			i++
		case strings.HasPrefix(arg, vstestFilterFlag+"="), strings.HasPrefix(arg, vstestFilterFlag+":"):
			filters = append(filters, arg[len(vstestFilterFlag)+1:])
		default:
			rest = append(rest, arg)
		}
	}
	return rest, filters
}

// holdsCallerFilter reports whether args carry a `--filter` word, or an MSBuild VSTestTestCaseFilter property.
func holdsCallerFilter(args []string) bool {
	return slices.ContainsFunc(args, func(arg string) bool {
		return arg == vstestFilterFlag || strings.HasPrefix(arg, vstestFilterFlag+"=") || strings.HasPrefix(arg, vstestFilterFlag+":") ||
			strings.Contains(strings.ToLower(arg), "vstesttestcasefilter=")
	})
}

// quoteAll quotes each word as one literal shell argument.
func quoteAll(words []string) ([]string, error) {
	quoted := make([]string, len(words))
	for i, word := range words {
		var err error
		if quoted[i], err = verifyrun.QuoteArg(runtime.GOOS, word); err != nil {
			return nil, fmt.Errorf("gate test: quote %q for the shell: %w; way forward: pass a value without a percent sign", word, err)
		}
	}
	return quoted, nil
}

// renderTierEnv returns the tier's env as KEY=VALUE entries in key order, {parallel} filled.
func renderTierEnv(tier gateslot.Tier) []string {
	keys := make([]string, 0, len(tier.Env))
	for key := range tier.Env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parallel := strconv.Itoa(tier.Parallel)
	entries := make([]string, len(keys))
	for i, key := range keys {
		entries[i] = key + "=" + strings.ReplaceAll(tier.Env[key], "{parallel}", parallel)
	}
	return entries
}

// trimpathLine returns the line that tells a test author the tier builds with `-trimpath`.
// It returns "" when the GOFLAGS that env gives a child carries no enabled `-trimpath`.
// A child sees the last GOFLAGS entry of env, so that entry alone decides.
// Under `-trimpath` `runtime.Caller` reports module-relative file paths.
// The line names the way forward of locating the repository from the working directory or `go.mod`.
func trimpathLine(tier string, env []string) string {
	goFlags := ""
	for _, entry := range env {
		if value, ok := strings.CutPrefix(entry, "GOFLAGS="); ok {
			goFlags = value
		}
	}
	// go keeps the last occurrence of a repeated flag, so the last trimpath field decides.
	enabled := false
	for _, field := range strings.Fields(goFlags) {
		name, value, hasValue := strings.Cut(strings.TrimLeft(field, "-"), "=")
		if name != "trimpath" {
			continue
		}
		if !hasValue {
			enabled = true
			continue
		}
		parsed, err := strconv.ParseBool(value)
		enabled = err == nil && parsed
	}
	if !enabled {
		return ""
	}
	return fmt.Sprintf("gate test: %s builds with GOFLAGS=%q, and -trimpath makes runtime.Caller report module-relative file paths; a test locates its repository from its working directory or go.mod, never from a runtime.Caller path alone", tier, goFlags)
}

// notRunTiers returns the tiers cfg declares that no tier run of plan is or covers, ascending.
// A guard or vet run does not count, since it runs a tier's guard tests or compiles its files without running the tier.
func notRunTiers(cfg gateslot.Config, plan []tierRun) []int {
	var numbers []int
	for key := range cfg.Tiers {
		number, _ := strconv.Atoi(strings.TrimPrefix(key, "tier"))
		ran := slices.ContainsFunc(plan, func(run tierRun) bool {
			return !run.guardStep && !run.vetStep && (run.number == number || slices.Contains(run.tier.Covers, number))
		})
		if !ran {
			numbers = append(numbers, number)
		}
	}
	sort.Ints(numbers)
	return numbers
}
