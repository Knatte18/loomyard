// tiers.go holds the gate config's test tiers: their type, load-time decoding and validation, and use-time lookups.

package gateslot

import (
	"cmp"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/verifyrun"
)

// Tier is one test tier the hub declares in gate.yaml: its command, bounds and how its output is counted.
type Tier struct {
	// About is one line saying what the tier tests.
	About string
	// Scoper names the row of the language table the tier's tests are of.
	// It may be empty in a hub of one language alone, whose tier it then is.
	Scoper string
	// Command is the shell command run.
	// Its placeholders are {targets}, {test_targets}, {parallel}, {args}, {filter}, {test_timeout} and {results_file}.
	Command string
	// Dir is the run directory relative to the worktree root, empty when gate.yaml sets none.
	Dir string
	// Env is the environment the command runs with; values may hold {parallel}.
	Env map[string]string
	// AllTargets is the targets of a whole-scope run, which {targets} and {test_targets} take.
	AllTargets string
	// Parallel is the tier's parallelism, this machine's gate.tier_parallel entry when one is set.
	Parallel int
	// TimeoutMin is the minutes the tier may run once its slots are held.
	TimeoutMin int
	// TestTimeoutMin is the per-binary bound the {test_timeout} placeholder renders, in minutes; 0 when there is none.
	TestTimeoutMin int
	// Counter names how the command's output is counted: the name of a declared counter kind.
	Counter string
	// Results names a declared results format, empty for none.
	// A format makes the gate ask the command for a results file, which then decides the run's counts and failures.
	// It must be the format the counter kind reads,
	// and a kind whose results are not optional needs it set.
	// It needs {args} in the command, where the gate puts the options that write the file.
	// A counter kind whose command names the file itself needs {results_file} there instead.
	Results string
	// Covers lists lower tier numbers whose tests this tier's run executes too.
	Covers []int
	// Slots is how many gate slots the tier holds;
	// 0 means every slot.
	Slots int
	// PrebuiltLym makes a run of the tier prebuild lym from the worktree first.
	// It does so only when a test the run executes may use the binary.
	PrebuiltLym bool
	// Manual keeps the tier out of a tier range, so it runs only when named by number, such as a tier that spends tokens.
	Manual bool
	// Filter is the tier's own test-filter expression, which a run renders into the command's {filter} placeholder.
	// A `--filter` among a call's words after `--` replaces it.
	Filter string
	// Build is the tier's own build step, in place of its language's; its zero value leaves the tier with that one.
	Build BuildStep
	// SharedBuild makes the tier run after its build step.
	// The first such tier of a call runs the step once for every tier with the same one.
	SharedBuild bool
	// NoCarry keeps a green run from being carried over an unchanged tree;
	// the zero value carries.
	NoCarry bool
	// TestCache lets `go test` keep and reuse the tier's test results;
	// the zero value runs every test each time.
	// A tier that also has NoCarry set runs every test each time.
	TestCache bool
	// MemoryMB caps, in megabytes, the memory the tier's command holds with every process it starts.
	// 0 sets no cap of the tier's own, so the command keeps the cap of the session that runs it.
	MemoryMB int
	// NoFarm keeps the tier's runs on the calling machine unless the call itself names the farm as its host,
	// or the call runs the upkeep key with no host of its own;
	// the zero value lets them go to the farm.
	// It fits a tier too small to gain from the farm, or one whose tests read state only the calling machine holds.
	NoFarm bool
	// FarmData lists the directories outside the worktree that the tier's farm runs need, each `~/` and a clean slash path.
	// A farm run finds each one, with its files, at the same place below its own home.
	// None of them is the home itself, and none lies inside another.
	FarmData []string
	// DiffOnly makes a gate key of scope all run the tier over the tests its change reaches, never the whole tree.
	// It fits a tier whose tests cost too much to run on every landing, such as one that reaches a network service.
	DiffOnly bool
	// WatchPaths are glob patterns, matched as gate.inert_paths patterns match, of the files whose change runs the tier.
	// A gate key of scope card, diff or own runs the tier whole when the task's change touches such a file.
	// Such a key runs none of it for any other change, unless the tier or the call keeps nothing carried.
	// A key of scope all and a call without a gate key run it as any other tier.
	// It fits a tier whose tests matter only when the code they test changes, such as a release's tests.
	WatchPaths []string
	// InputPaths are glob patterns, matched as gate.inert_paths patterns match, of files the tier's tests read unseen:
	// no import of the tests names them.
	// A narrowed call runs the tier whole when its change touches such a file that is not inert.
	InputPaths []string
	// Unbilled says the tier numbered BilledTier drives no billed LLM session on this hub.
	// The zero value keeps that tier billed, and no other tier sets it.
	Unbilled bool
	// Tmux says the tier's tests drive a real tmux server, so a run's agent has to name a package of it.
	// The command of such a tier takes targets.
	Tmux bool
}

// Billed reports whether the tier, whose number is number, drives a billed LLM session.
func (t Tier) Billed(number int) bool {
	return number == BilledTier && !t.Unbilled
}

// WatchedChange returns the first of paths, worktree-relative slash paths, that a pattern of WatchPaths matches.
// It reports false when no pattern matches any of them.
func (t Tier) WatchedChange(paths []string) (string, bool) {
	for _, rel := range paths {
		if matchesPattern(t.WatchPaths, rel) {
			return rel, true
		}
	}
	return "", false
}

// InputChange returns the first of paths, worktree-relative slash paths, that a pattern of tier's InputPaths matches.
// It passes over the paths that inert says count for no test, and reports false when no pattern matches any other.
func (c Config) InputChange(tier Tier, paths []string, inert func(rel string) bool) (string, bool) {
	for _, rel := range paths {
		if matchesPattern(tier.InputPaths, rel) && !inert(rel) {
			return rel, true
		}
	}
	return "", false
}

// MemoryLimit returns the tier's memory cap in bytes, 0 for a tier with no cap of its own.
func (t Tier) MemoryLimit() int64 {
	return int64(t.MemoryMB) << 20
}

// CounterKind returns the counter kind the tier's counter names, and whether it names a declared one.
// The counter of a tier a gate config loads always does.
func (t Tier) CounterKind() (langtable.CounterKind, bool) {
	return langtable.CounterKindNamed(t.Counter)
}

// NamesEmptyInvocation reports whether the tier runs projects that may skip their tests or be left unbuilt,
// so that a passing run of it prints a line naming a project that ran no test.
func (t Tier) NamesEmptyInvocation() bool {
	kind, declared := t.CounterKind()
	return declared && kind.Declaration().NamesEmptyInvocation
}

// CountsNoTests reports whether a run of the tier reports no count of tests, so its zero counts say nothing of what ran.
func (t Tier) CountsNoTests() bool {
	kind, declared := t.CounterKind()
	return declared && kind.Declaration().CountsNoTests
}

// ResultsFormat returns the results format the tier sets.
// A value that names no format reads as none;
// a tier a gate config loads holds no such value.
func (t Tier) ResultsFormat() langtable.ResultsFormat {
	format, _ := langtable.ResultsFormatNamed(t.Results)
	return format
}

// tierFile is a tier as gate.yaml spells it, before defaults and validation.
type tierFile struct {
	About          string            `yaml:"about"`
	Scoper         string            `yaml:"scoper"`
	Command        string            `yaml:"command"`
	Dir            string            `yaml:"dir"`
	Env            map[string]string `yaml:"env"`
	AllTargets     string            `yaml:"all_targets"`
	Parallel       *int              `yaml:"parallel"`
	TimeoutMin     *int              `yaml:"timeout_min"`
	TestTimeoutMin *int              `yaml:"test_timeout_min"`
	Counter        string            `yaml:"counter"`
	Results        string            `yaml:"results"`
	Covers         []int             `yaml:"covers"`
	Slots          yaml.Node         `yaml:"slots"`
	PrebuiltLym    bool              `yaml:"prebuilt_lym"`
	Manual         bool              `yaml:"manual"`
	Filter         string            `yaml:"filter"`
	Build          buildFile         `yaml:"build"`
	SharedBuild    bool              `yaml:"shared_build"`
	Carry          *bool             `yaml:"carry"`
	TestCache      bool              `yaml:"test_cache"`
	MemoryMB       *int              `yaml:"memory_mb"`
	Farm           *bool             `yaml:"farm"`
	FarmData       []string          `yaml:"farm_data"`
	DiffOnly       bool              `yaml:"diff_only"`
	WatchPaths     []string          `yaml:"watch_paths"`
	InputPaths     []string          `yaml:"input_paths"`
	Billed         *bool             `yaml:"billed"`
	Tmux           bool              `yaml:"tmux"`
}

// TestTimeoutPlaceholder is the tier command placeholder a run fills with the tier's TestTimeoutMin followed by `m`.
// It renders as a duration such as `20m`, the form `go test -timeout` reads.
const TestTimeoutPlaceholder = "{test_timeout}"

// TestTargetsPlaceholder is the tier command placeholder a run fills with its targets narrowed to test packages.
// They are the packages that hold a test of the tier.
// It stands where the targets reach `go test`, so a run starts no test binary that would find no test to run.
const TestTargetsPlaceholder = "{test_targets}"

// ResultsFilePlaceholder is the tier command placeholder a run fills with the path of the results file it then reads.
// It renders as one quoted shell word.
const ResultsFilePlaceholder = "{results_file}"

// HoldsTargets reports whether command takes a run's targets, through {targets} or TestTargetsPlaceholder.
func HoldsTargets(command string) bool {
	return strings.Contains(command, "{targets}") || strings.Contains(command, TestTargetsPlaceholder)
}

// DefaultTestTimeoutMin is the TestTimeoutMin of a tier whose command holds TestTimeoutPlaceholder,
// when the tier sets no test_timeout_min.
// It leaves room above the wall of the slowest package on a heavily loaded machine.
const DefaultTestTimeoutMin = 20

// GateKey is one gate.yaml key: the tiers a site runs and the scope its call runs them over.
// It also holds the call's lints and whether the call may reuse an earlier pass.
type GateKey struct {
	// Tiers are the tier numbers the key runs, in order.
	Tiers []int `yaml:"tiers"`
	// Scope is card, diff, ScopeOwn, all or ScopeMarked.
	Scope string `yaml:"scope"`
	// Lints are the lint steps the key's call runs after its tiers, in order;
	// empty runs none.
	// Each is LintComments, LintPattern, LintTiers or LintGo.
	Lints []string `yaml:"lints"`
	// Fixer is the model-spec of the cold fixer that a red agent call of this key hands its verdict to;
	// empty turns it off.
	// Only the card key may hold one.
	Fixer string `yaml:"fixer"`
	// Reuse, when false, keeps the key's call from carrying a tier on an earlier green pass,
	// and a verify of the call from being skipped on an earlier pass of it;
	// absent reads as true.
	// The call still records its own passes.
	Reuse *bool `yaml:"reuse,omitempty"`
}

// Reuses reports whether the key's call may carry a tier on an earlier green pass.
func (k GateKey) Reuses() bool {
	return k.Reuse == nil || *k.Reuse
}

// RunsWhole reports whether the key has scope all.
// Such a key's call runs every tier over the whole tree unless a flag of the call or a tier's own setting narrows it.
func (k GateKey) RunsWhole() bool {
	return k.Scope == scopeAll
}

// CardGateKey is the name of the gate.yaml key that runs a card's gate, the one key whose agent call may hold a fixer.
const CardGateKey = "card"

// BatchGateKey is the name of the gate.yaml key that runs an implementer batch's gate over the batch's cards.
const BatchGateKey = "batch"

// WeaveGateKey is the name of the gate.yaml key that runs the verify over the whole built plan.
const WeaveGateKey = "weave"

// RetiredWeaveGateKey is the name WeaveGateKey had before;
// a gate.yaml that holds it has it renamed.
const RetiredWeaveGateKey = "webster"

// FinalizeGateKey is the name of the gate.yaml key that runs Finalize's gate after its merge-in,
// and the landing queue's gate over a batch's chain commit.
const FinalizeGateKey = "finalize"

// AdoptGateKey is the name of the gate.yaml key that runs the hub's whole-tree check before an adopt holds the hub.
const AdoptGateKey = "adopt"

// ReleaseGateKey is the name of the gate.yaml key that runs a signing production deploy's gate before any install.
// When its call fails, nothing is installed or signed.
// The template leaves the key out, so a hub that signs releases declares it.
const ReleaseGateKey = "release"

// Scope values a gate key may hold.
const (
	scopeCard = "card"
	scopeDiff = "diff"
	scopeAll  = "all"
	// ScopeOwn runs the packages the diff from the merge base changes, without the packages that depend on them.
	// A package whose tests name a variable a `//go:embed` directive fills from a changed file runs too.
	// A key of scope all, run once per task at landing, is left to run those.
	ScopeOwn = "own"
	// ScopeMarked runs only the tests whose `//lym:only` marker names the key, each under its file's tier.
	ScopeMarked = "marked"
)

// UpkeepGateKey is the name of the gate.yaml key that runs the upkeep checks:
// those that need not stop a task, run on the main branch.
// Its template scope is ScopeMarked, so it runs the tests marked `//lym:only` for it and nothing else.
const UpkeepGateKey = "upkeep"

// retiredScopeCoverage is a retired gate key scope, refused in favour of scopeDiff.
const retiredScopeCoverage = "coverage"

// Lint step names a gate key's lints may hold.
const (
	// LintComments is the comment line lint.
	// It flags fixed-column wraps and over-long lines added to `//` blocks versus HEAD.
	LintComments = "comments"
	// LintPattern is the PATTERN headroom lint.
	// It flags PATTERN.md growth past its headroom line since the branch's merge base with its parent.
	LintPattern = "pattern"
	// LintTiers is the test tier lint: it flags a `_test.go` file changed versus HEAD that breaks the test tier rule.
	// A hub opts in on a key, since the rule holds only where tests select their tier through `tiergate.Require`.
	LintTiers = "tiers"
	// LintGo is golangci-lint over the Go lines changed since the branch's merge base with its parent.
	// A hub opts in on a key, since its repository must name the linters and pin the program.
	LintGo = "go"
)

// lintNames are the lint steps a gate key's lints may hold, in the order a refusal lists them.
var lintNames = []string{LintComments, LintPattern, LintTiers, LintGo}

// goReadGates are the gate keys of the Go verify sites, in the order a prompt lists them.
var goReadGates = []string{CardGateKey, BatchGateKey, WeaveGateKey, FinalizeGateKey, AdoptGateKey, "darn-write", "code-burler-fix", "harden-burler-fix", "harden-live", "pr-review"}

var (
	tierKeyPattern   = regexp.MustCompile(`^tier(0|[1-9][0-9]*)$`)
	refuseRawPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+( [A-Za-z0-9._-]+)*$`)
)

// tierKey returns the gate.yaml key of tier number.
func tierKey(number int) string {
	return "tier" + strconv.Itoa(number)
}

// decodeTiers validates and converts the tiers a gate.yaml declares.
// Cross-references between tiers and gates are never checked here.
func decodeTiers(files map[string]tierFile) (map[string]Tier, error) {
	tiers := make(map[string]Tier, len(files))
	for key, file := range files {
		if !tierKeyPattern.MatchString(key) {
			return nil, fmt.Errorf("config key %q: want a name spelled tier<N>, such as tier0", keyName("tiers."+key))
		}
		number, err := strconv.Atoi(strings.TrimPrefix(key, "tier"))
		if err != nil {
			return nil, fmt.Errorf("config key %q: want a tier number that fits an int, such as tier0", keyName("tiers."+key))
		}
		tier, err := decodeTier(key, number, file)
		if err != nil {
			return nil, err
		}
		tiers[key] = tier
	}
	return tiers, nil
}

// decodeTier validates one tier and fills its defaults.
func decodeTier(key string, number int, file tierFile) (Tier, error) {
	refuse := func(field, want string) error {
		return fmt.Errorf("config key %q: %s", keyName("tiers."+key+"."+field), want)
	}
	build, err := decodeBuild(BuildStep{Tier: key}, file.Build)
	if err != nil {
		return Tier{}, err
	}
	tier := Tier{
		About:       file.About,
		Scoper:      file.Scoper,
		Build:       build,
		Command:     file.Command,
		Dir:         file.Dir,
		Env:         file.Env,
		AllTargets:  file.AllTargets,
		Parallel:    1,
		Counter:     file.Counter,
		Results:     file.Results,
		Covers:      file.Covers,
		Slots:       1,
		PrebuiltLym: file.PrebuiltLym,
		Manual:      file.Manual,
		Filter:      file.Filter,
		SharedBuild: file.SharedBuild,
		NoCarry:     file.Carry != nil && !*file.Carry,
		TestCache:   file.TestCache,
		NoFarm:      file.Farm != nil && !*file.Farm,
		FarmData:    file.FarmData,
		DiffOnly:    file.DiffOnly,
		WatchPaths:  file.WatchPaths,
		InputPaths:  file.InputPaths,
		Unbilled:    file.Billed != nil && !*file.Billed,
		Tmux:        file.Tmux,
	}
	if tier.Manual && number == 0 {
		return Tier{}, refuse("manual", "true; want false, since tier0 is the tier a call with no tier flag runs")
	}
	if strings.TrimSpace(tier.Command) == "" {
		return Tier{}, refuse("command", "missing; want the shell command a run executes")
	}
	if HoldsTargets(tier.Command) && tier.AllTargets == "" {
		return Tier{}, refuse("all_targets", "missing; want the targets of a whole run, since the command holds {targets} or {test_targets}")
	}
	if tier.Filter != "" && !strings.Contains(tier.Command, "{filter}") {
		return Tier{}, refuse("filter", "set, but the command holds no {filter}; want {filter} in the command or no filter")
	}
	if file.Billed != nil && number != BilledTier {
		return Tier{}, refuse(tierBilledLeaf, fmt.Sprintf("set; want it on %s alone, the one tier that may drive a billed LLM session", tierKey(BilledTier)))
	}
	if tier.Unbilled && !strings.Contains(tier.Command, "{args}") {
		return Tier{}, refuse(tierBilledLeaf, "false, but the command holds no {args}; want {args} in the command, where a call puts the words that select one test")
	}
	if tier.Tmux && !HoldsTargets(tier.Command) {
		return Tier{}, refuse(tierTmuxLeaf, "true, but the command takes no targets; want {targets} or {test_targets} in the command, where a call names the package it runs")
	}
	if file.TimeoutMin == nil {
		return Tier{}, refuse("timeout_min", "missing; want at least 1")
	}
	if *file.TimeoutMin < 1 {
		return Tier{}, refuse("timeout_min", fmt.Sprintf("%d; want at least 1", *file.TimeoutMin))
	}
	tier.TimeoutMin = *file.TimeoutMin
	holdsTestTimeout := strings.Contains(tier.Command, TestTimeoutPlaceholder)
	if file.TestTimeoutMin != nil {
		if !holdsTestTimeout {
			return Tier{}, refuse("test_timeout_min", "set, but the command holds no "+TestTimeoutPlaceholder+"; want "+TestTimeoutPlaceholder+" in the command or no test_timeout_min")
		}
		if *file.TestTimeoutMin < 1 {
			return Tier{}, refuse("test_timeout_min", fmt.Sprintf("%d; want at least 1", *file.TestTimeoutMin))
		}
	}
	if holdsTestTimeout {
		tier.TestTimeoutMin = DefaultTestTimeoutMin
		if file.TestTimeoutMin != nil {
			tier.TestTimeoutMin = *file.TestTimeoutMin
		}
	}
	if file.Parallel != nil {
		if *file.Parallel < 1 {
			return Tier{}, refuse("parallel", fmt.Sprintf("%d; want at least 1", *file.Parallel))
		}
		tier.Parallel = *file.Parallel
	}
	if file.MemoryMB != nil {
		if *file.MemoryMB < 1 {
			return Tier{}, refuse("memory_mb", fmt.Sprintf("%d; want at least 1, or no memory_mb for a tier with no cap of its own", *file.MemoryMB))
		}
		tier.MemoryMB = *file.MemoryMB
	}
	if err := checkFarmData(tier.FarmData, refuse); err != nil {
		return Tier{}, err
	}
	if err := checkTierCounter(tier, refuse); err != nil {
		return Tier{}, err
	}
	if kind, _ := tier.CounterKind(); tier.Unbilled {
		switch declaration := kind.Declaration(); {
		case declaration.OfNoLanguage:
			return Tier{}, refuse(tierBilledLeaf, fmt.Sprintf("false, but the counter %q reads any command's run, so lym knows no words that name one test; want the tests under another tier number, or no billed", tier.Counter))
		case declaration.NamesOneTestByTargetAlone && !HoldsTargets(tier.Command):
			return Tier{}, refuse(tierBilledLeaf, fmt.Sprintf("false, but the counter %q names one test only through a target, and the command holds no {targets}; want {targets} in the command", tier.Counter))
		}
	}
	if tier.DiffOnly && tier.NoCarry {
		return Tier{}, refuse("diff_only", "true beside "+keyName("tiers."+key+".carry")+" false, which runs the tier whole; want one of the two dropped")
	}
	for i, pattern := range slices.Concat(tier.WatchPaths, tier.InputPaths) {
		if _, err := path.Match(pattern, ""); err != nil {
			leaf := TierWatchPathsLeaf
			if i >= len(tier.WatchPaths) {
				leaf = TierInputPathsLeaf
			}
			return Tier{}, refuse(leaf, fmt.Sprintf("%q is malformed: %v; want path.Match patterns", pattern, err))
		}
	}
	for _, covered := range tier.Covers {
		if covered < 0 || covered >= number {
			return Tier{}, refuse("covers", fmt.Sprintf("%d; want tier numbers lower than %d", covered, number))
		}
	}
	if slots := file.Slots.Value; file.Slots.Kind != 0 {
		count, err := strconv.Atoi(slots)
		switch {
		case slots == "all":
			tier.Slots = 0
		case err != nil || count < 1:
			return Tier{}, refuse("slots", fmt.Sprintf("%q; want all or a count of at least 1", slots))
		default:
			tier.Slots = count
		}
	}
	return tier, nil
}

// checkTierCounter checks the tier's counter, results and test_cache against the counter kind the counter names.
// The counter must name a declared kind.
// The results must name the format the kind reads, or none when the kind's results are optional.
// A results format needs {args} in the command, or {results_file} where the kind's command names the file itself,
// and no other kind's command may hold {results_file}.
// test_cache needs a kind that may keep a test cache.
// refuse builds the refusal of the tier's field it is handed.
func checkTierCounter(tier Tier, refuse func(field, want string) error) error {
	var kindNames, cacheKindNames, fileKindNames []string
	for _, kind := range langtable.CounterKinds() {
		kindNames = append(kindNames, kind.String())
		if kind.Declaration().CommandNamesResultsFile {
			fileKindNames = append(fileKindNames, kind.String())
		}
		if kind.Declaration().TestCache {
			cacheKindNames = append(cacheKindNames, kind.String())
		}
	}
	kind, declared := tier.CounterKind()
	switch {
	case tier.Counter == "":
		return refuse("counter", "missing; want "+wordList(kindNames, "or"))
	case !declared:
		return refuse("counter", fmt.Sprintf("%q; want %s", tier.Counter, wordList(kindNames, "or")))
	}
	declaration := kind.Declaration()
	if tier.TestCache && !declaration.TestCache {
		return refuse("test_cache", fmt.Sprintf("true, but the counter %q keeps no test result cache; want counter %s, or no test_cache", tier.Counter, wordList(cacheKindNames, "or")))
	}
	switch holdsFile := strings.Contains(tier.Command, ResultsFilePlaceholder); {
	case declaration.CommandNamesResultsFile && !holdsFile:
		return refuse("counter", fmt.Sprintf("%q, but the command holds no %s; want %s in the command, where it names the file to write its results to", tier.Counter, ResultsFilePlaceholder, ResultsFilePlaceholder))
	case holdsFile && !declaration.CommandNamesResultsFile:
		return refuse("command", fmt.Sprintf("holds %s, which the counter %q does not read; want counter %s, or no %s", ResultsFilePlaceholder, tier.Counter, wordList(fileKindNames, "or"), ResultsFilePlaceholder))
	}
	var formatNames []string
	for _, format := range []langtable.ResultsFormat{langtable.ResultsTRX, langtable.ResultsJUnit} {
		formatNames = append(formatNames, format.String())
	}
	format, known := langtable.ResultsFormatNamed(tier.Results)
	switch {
	case !known:
		return refuse("results", fmt.Sprintf("%q; want %s or no results", tier.Results, strings.Join(formatNames, ", ")))
	case format == langtable.ResultsNone && declaration.Results != langtable.ResultsNone && !declaration.ResultsOptional:
		return refuse("counter", fmt.Sprintf("%q, but no results %s is set; want results %s, since the counts come from the results file the gate asks for", tier.Counter, declaration.Results, declaration.Results))
	case format == langtable.ResultsNone:
		return nil
	case format != declaration.Results && declaration.Results == langtable.ResultsNone:
		return refuse("results", fmt.Sprintf("%q, but the counter %q reads no results file; want no results", tier.Results, tier.Counter))
	case format != declaration.Results:
		want := "results " + declaration.Results.String()
		if declaration.ResultsOptional {
			want += ", or no results"
		}
		return refuse("results", fmt.Sprintf("%q, but the counter %q reads results %s; want %s", tier.Results, tier.Counter, declaration.Results, want))
	case !declaration.CommandNamesResultsFile && !strings.Contains(tier.Command, "{args}"):
		return refuse("results", fmt.Sprintf("%q, but the command holds no {args}; want {args} in the command, where the gate puts the words that write the results file, or no results", tier.Results))
	}
	return nil
}

// wordList joins words as prose: `a`, `a or b`, `a, b or c`, with conjunction before the last.
func wordList(words []string, conjunction string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " " + conjunction + " " + words[len(words)-1]
}

// decodeRefuseRaw checks that every gate.refuse_raw entry is one or more plain words separated by single spaces.
func decodeRefuseRaw(entries []string) error {
	for _, entry := range entries {
		if !refuseRawPattern.MatchString(entry) {
			return fmt.Errorf("config key %q: %q; want one or more words of letters, digits, '.', '_' and '-' separated by single spaces", keyName("refuse_raw"), entry)
		}
	}
	return nil
}

// applyTierParallel reads the gate.tier_parallel entries and lays them over the declared tiers' parallel.
// An entry may be a string, the form a scalar --set writes.
// An entry for a tier the config does not declare is dropped with a warning that names the steps removing it.
// It returns the entries kept.
func applyTierParallel(entries map[string]yaml.Node, tiers map[string]Tier, machineLayerApplies bool) (map[string]int, error) {
	kept := make(map[string]int, len(entries))
	for _, name := range sortedKeys(entries) {
		node := entries[name]
		count, err := strconv.Atoi(node.Value)
		if node.Kind != yaml.ScalarNode || err != nil || count < 1 {
			return nil, fmt.Errorf("config key %q: %q; want an integer of at least 1", keyName("tier_parallel."+name), node.Value)
		}
		tier, declared := tiers[name]
		if !declared {
			logger.Warn("gate config: a "+keyName("tier_parallel")+" entry names a tier the hub does not declare, so it is dropped", "tier", name, "way_forward", undeclaredTierParallelWayForward("tier_parallel", name, machineLayerApplies))
			continue
		}
		tier.Parallel = count
		tiers[name] = tier
		kept[name] = count
	}
	return kept, nil
}

// undeclaredTierParallelWayForward returns the steps that remove the entry for the undeclared tier name.
// The entry sits in the map at key.
// With a machine layer either layer may hold the entry, so both steps are named.
func undeclaredTierParallelWayForward(key, name string, machineLayerApplies bool) string {
	if !machineLayerApplies {
		return fmt.Sprintf("remove %s with \"lym config gate\"", keyName(key+"."+name))
	}
	return fmt.Sprintf("remove %s with \"lym config gate\" when the hub file holds it, or in the editor session of \"lym config gate --layer machine\" when the machine file does", keyName(key+"."+name))
}

// sortedKeys returns the keys of m in ascending order.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// useRefusal returns a use-time refusal naming lym config gate and closing with the role clause.
func useRefusal(format string, args ...any) error {
	return fmt.Errorf("gate config: %s; fix it with \"lym config gate\" from the prime%s", fmt.Sprintf(format, args...), roleClause)
}

// WithDefaultDir returns c with dir as the run directory of every tier and build step that set none.
// dir is a path relative to the worktree root.
// With the worktree's anchor as dir, a hub whose commands only work in a subdirectory anchor need not set dir per tier.
func (c Config) WithDefaultDir(dir string) Config {
	tiers := make(map[string]Tier, len(c.Tiers))
	for key, tier := range c.Tiers {
		if tier.Dir == "" {
			tier.Dir = dir
		}
		tier.Build = tier.Build.withDefaultDir(dir)
		tiers[key] = tier
	}
	c.Tiers = tiers
	c.Build = c.Build.withDefaultDir(dir)
	c.LanguageEntries = maps.Clone(c.LanguageEntries)
	for name, entry := range c.LanguageEntries {
		c.LanguageEntries[name] = LanguageEntry{Build: entry.Build.withDefaultDir(dir)}
	}
	return c
}

// TierNumbers returns the numbers of the declared tiers, ascending.
func (c Config) TierNumbers() []int {
	numbers := make([]int, 0, len(c.Tiers))
	for key := range c.Tiers {
		number, _ := strconv.Atoi(strings.TrimPrefix(key, "tier"))
		numbers = append(numbers, number)
	}
	slices.Sort(numbers)
	return numbers
}

// Tier returns the declared tier with the given number.
func (c Config) Tier(number int) (Tier, error) {
	tier, ok := c.Tiers[tierKey(number)]
	if !ok {
		return Tier{}, useRefusal("the hub declares no %s, the key %s", tierKey(number), tierKeyName(tierKey(number)))
	}
	return tier, nil
}

// BillsTier reports whether tier number drives a billed LLM session on the hub.
// A tier the hub does not declare is judged by its number alone.
func (c Config) BillsTier(number int) bool {
	return c.Tiers[tierKey(number)].Billed(number)
}

// RequireTier0 refuses a config that declares tiers but no tier0, naming the command that declares it.
// Every gate key and every lym gate test call without a tier flag runs tier0, so such a hub runs no test at all.
// A config that declares no tier passes, since a fresh hub with no tests yet runs its gates with lints alone.
func (c Config) RequireTier0() error {
	if _, declared := c.Tiers[tierKey(0)]; declared || len(c.Tiers) == 0 {
		return nil
	}
	return useRefusal("the hub declares tiers but no tier0, so no gate and no call of lym gate test has a tier to run; declare %s with %q", tierKeyName(tierKey(0)), Tier0SetCommand())
}

// Tier0SetCommand returns the command that declares tier0 whole, its values left for the hub to fill.
func Tier0SetCommand() string {
	return "lym config gate --set '" + tiersKey + "." + tierKey(0) + "={command: ..., all_targets: ..., timeout_min: ..., counter: ...}'"
}

// Gate returns the named gate key's tiers and scope.
// A hub that declares no tier at all gets the key with no tiers.
// A fresh hub with no tests yet then runs its gates with the key's lints and no tier.
func (c Config) Gate(key string) (GateKey, error) {
	gate, ok := c.Gates[key]
	if !ok {
		held := "it holds no key at all"
		if len(c.Gates) > 0 {
			held = "the keys it holds are " + strings.Join(sortedKeys(c.Gates), ", ")
		}
		return GateKey{}, useRefusal("gates holds no key %q; %s", key, held)
	}
	if len(gate.Tiers) == 0 {
		return GateKey{}, useRefusal("gates.%s is empty, and every gate verifies at least one tier", key)
	}
	if len(c.Tiers) == 0 {
		return GateKey{Scope: gate.Scope, Lints: slices.Clone(gate.Lints)}, nil
	}
	if err := c.RequireTier0(); err != nil {
		return GateKey{}, err
	}
	for _, number := range gate.Tiers {
		if _, declared := c.Tiers[tierKey(number)]; !declared {
			return GateKey{}, useRefusal("gates.%s lists %s, which the hub does not declare", key, tierKey(number))
		}
	}
	return GateKey{Tiers: slices.Clone(gate.Tiers), Scope: gate.Scope, Lints: slices.Clone(gate.Lints)}, nil
}

// TierList returns the tier numbers the named gate key runs, in order.
func (c Config) TierList(gate string) ([]int, error) {
	key, err := c.Gate(gate)
	if err != nil {
		return nil, err
	}
	return key.Tiers, nil
}

// GateCall renders the call a site runs for the named gate key.
// It is `lym gate test --wait --gate <key>`, followed by one `--card <id>` per card id given.
// Its `--wait` form is for a call Go runs.
func (c Config) GateCall(key string, cards ...string) (string, error) {
	return c.renderGateCall(key, true, cards)
}

// AgentGateCall renders the call an agent runs for the named gate key.
// It is `lym gate test --gate <key>`, followed by one `--card <id>` per card id given.
// It carries no `--wait`, so an agent strand's call takes the capped form.
// It answers `done: false` with exit 75 when its keep-warm cap passes, instead of blocking one long call.
func (c Config) AgentGateCall(key string, cards ...string) (string, error) {
	return c.renderGateCall(key, false, cards)
}

// MeasureCall renders the call an agent runs to measure one test class through the named gate key.
// It is `lym gate test --gate <key>`.
// A tier the call runs that takes targets adds `<its package or test project>`.
// Then comes `-- <args>` for the words by which the tier's runner selects the class.
// A tier that a higher tier of the key covers is not run by the call.
// The call it returns is one the hub's gate config can run.
// It returns "" for a hub that declares no tier, where every call runs lints alone and no call runs a test class.
func (c Config) MeasureCall(key string) (string, error) {
	gate, err := c.Gate(key)
	if err != nil {
		return "", err
	}
	if len(c.Tiers) == 0 {
		return "", nil
	}
	if gate.Scope == scopeCard {
		return "", useRefusal("gates.%s has scope card, which a call runs only over the cards or targets it names, so no measuring call can name it", key)
	}
	ran := c.tiersRunBy(gate.Tiers)
	for _, number := range ran {
		if !strings.Contains(c.Tiers[tierKey(number)].Command, "{args}") {
			return "", useRefusal("gates.%s lists %s, whose command holds no {args}, so the words after \"--\" that select a test class reach no command", key, tierKey(number))
		}
	}
	words := []string{"lym", "gate", "test", "--gate", key}
	if slices.ContainsFunc(ran, func(number int) bool { return HoldsTargets(c.Tiers[tierKey(number)].Command) }) {
		words = append(words, "<its package or test project>")
	}
	return strings.Join(append(words, "--", "<args>"), " "), nil
}

// NamesEmptyInvocations reports whether some declared tier's passing run prints a line naming a project with no test run.
func (c Config) NamesEmptyInvocations() bool {
	for _, tier := range c.Tiers {
		if tier.NamesEmptyInvocation() {
			return true
		}
	}
	return false
}

// tiersRunBy returns numbers sorted ascending and without repeats, minus each tier a higher listed tier covers.
// A covered tier runs inside the tier that covers it, never on its own.
func (c Config) tiersRunBy(numbers []int) []int {
	listed := slices.Clone(numbers)
	slices.Sort(listed)
	listed = slices.Compact(listed)
	var kept []int
	for i := len(listed) - 1; i >= 0; i-- {
		number := listed[i]
		if !slices.ContainsFunc(kept, func(higher int) bool { return slices.Contains(c.Tiers[tierKey(higher)].Covers, number) }) {
			kept = append(kept, number)
		}
	}
	slices.Reverse(kept)
	return kept
}

// MainPackagesFlag is the `lym gate test` flag, without its dashes, that adds the main packages to a --card scope.
const MainPackagesFlag = "main-packages"

// NoCarryFlag is the `lym gate test` flag, without its dashes, that keeps a green run from being carried for one call.
// A call with it runs its tests even over an unchanged tree.
const NoCarryFlag = "no-carry"

// DiffFlag is the `lym gate test` flag, without its dashes, that runs a `--gate` key of scope all over the diff scope.
const DiffFlag = "diff"

// Tier0BaseFlag is the `lym gate test` flag, without its dashes, that narrows tier0 of a `--gate` key of scope all.
// Tier0 then runs over the diff from a named revision, and the key's other tiers run whole.
const Tier0BaseFlag = "tier0-base"

// Tier0BaseCall returns call with Tier0BaseFlag naming base added last.
// The given call is a `lym gate test --gate` call of a key of scope all with no `--`.
// The returned call runs tier0 over the packages the diff from base to the working tree reaches.
func Tier0BaseCall(call, base string) string {
	return call + " --" + Tier0BaseFlag + " " + base
}

// GuardsFlag is the `lym gate test` flag, without its dashes, that runs the guard tests after a call's listed tiers.
const GuardsFlag = "guards"

// WithGuards returns call, a `lym gate test` call that holds no `--`, with GuardsFlag added last.
// In a hub none of whose languages has guard tests, it returns call unchanged, since the gate refuses the flag there.
func (c Config) WithGuards(call string) string {
	if !c.GoExtras() {
		return call
	}
	return call + " --" + GuardsFlag
}

// GuardsOnlyFlag is the `lym gate test` flag, without its dashes, that runs the guard tests of a `--gate` call alone.
// No listed tier of the key then runs a command.
const GuardsOnlyFlag = "guards-only"

// GuardsOnlyCall returns call, a `lym gate test --gate` call that holds no `--`, with GuardsOnlyFlag added last.
func GuardsOnlyCall(call string) string {
	return call + " --" + GuardsOnlyFlag
}

// StopOnFailFlag is the `lym gate test` flag, without its dashes, that ends a call at its first failed run.
const StopOnFailFlag = "stop-on-fail"

// StopOnFailCall returns call, a `lym gate test` call that holds no `--`, with StopOnFailFlag added last.
func StopOnFailCall(call string) string {
	return call + " --" + StopOnFailFlag
}

// FailedTestsCall renders the command that runs failed alone, quoted for the shell of goos.
// It holds one `lym gate test --wait` call per tier of failed, in ascending tier order, joined by `&&`,
// so a tier whose tests fail again stops the command before the next tier.
// Each call carries `--stop-on-fail`, `--tier` and the tier's packages as explicit targets.
// After `--` it carries a `-run` pattern that matches exactly the tier's test names.
// A name failed in one package of a tier also runs in the tier's other listed packages.
// A FailedTest with no Test runs its whole package: the tier's such packages follow in a call of their own with no `--`.
func FailedTestsCall(goos string, failed []FailedTest) (string, error) {
	if len(failed) == 0 {
		return "", fmt.Errorf("gateslot: no failed test to run")
	}
	packages, tests, wholePackages := map[int][]string{}, map[int][]string{}, map[int][]string{}
	for _, test := range failed {
		if test.Test == "" {
			wholePackages[test.Tier] = append(wholePackages[test.Tier], test.Package)
			continue
		}
		packages[test.Tier] = append(packages[test.Tier], test.Package)
		tests[test.Tier] = append(tests[test.Tier], test.Test)
	}
	var tiers []int
	for _, test := range failed {
		tiers = append(tiers, test.Tier)
	}
	tiers = uniqueSorted(tiers)
	var calls []string
	for _, tier := range tiers {
		if len(packages[tier]) > 0 {
			words, err := tierCallWords(goos, tier, packages[tier])
			if err != nil {
				return "", err
			}
			pattern, err := verifyrun.QuoteArg(goos, "^("+strings.Join(uniqueSorted(tests[tier]), "|")+")$")
			if err != nil {
				return "", fmt.Errorf("gateslot: quote the -run pattern of %s: %w", tierKey(tier), err)
			}
			calls = append(calls, strings.Join(append(words, "--", "-run", pattern), " "))
		}
		if len(wholePackages[tier]) > 0 {
			words, err := tierCallWords(goos, tier, wholePackages[tier])
			if err != nil {
				return "", err
			}
			calls = append(calls, strings.Join(words, " "))
		}
	}
	return strings.Join(calls, " && "), nil
}

// tierCallWords returns the words of a `lym gate test --wait` call that stops on its first failed run.
// The call runs tier over packages, each once, sorted and quoted for the shell of goos.
func tierCallWords(goos string, tier int, packages []string) ([]string, error) {
	words := []string{"lym", "gate", "test", "--wait", "--" + StopOnFailFlag, "--tier", strconv.Itoa(tier)}
	for _, pkg := range uniqueSorted(packages) {
		quoted, err := verifyrun.QuoteArg(goos, pkg)
		if err != nil {
			return nil, fmt.Errorf("gateslot: quote the package %q: %w", pkg, err)
		}
		words = append(words, quoted)
	}
	return words, nil
}

// uniqueSorted returns values sorted, with each value once.
func uniqueSorted[T cmp.Ordered](values []T) []T {
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	return slices.Compact(sorted)
}

// renderGateCall renders the gate call for key over cards, with `--wait` when wait is set.
func (c Config) renderGateCall(key string, wait bool, cards []string) (string, error) {
	if _, err := c.Gate(key); err != nil {
		return "", err
	}
	words := []string{"lym", "gate", "test"}
	if wait {
		words = append(words, "--wait")
	}
	words = append(words, "--gate", key)
	for _, card := range cards {
		words = append(words, "--card", card)
	}
	return strings.Join(words, " "), nil
}

// TiersValue renders the value prompts take for the hub's tiers.
// It opens with the hub's language: `- language: <plan language>, ...`.
// A hub of several languages opens with a line that lists them all instead.
// A language is spelled as a plan's overview writes it: the row's glyph alphabet, or else its name.
// It holds one line per declared tier in number order: `- tier<N>: <about> (language: <plan language>)`.
// The language is left out when neither the tier nor the hub names one.
// Then it holds one line per Go-read gate key the config lists: `- gate <key>: [<n>, ...] <scope>`.
// A set plan tier0 budget ends it with one line naming the seconds a plan's tier0 tests may add.
// With no tier declared it is the language line alone, or `none` for a hub that lists no language but `none`.
func (c Config) TiersValue() string {
	languages := c.HubLanguages()
	if len(c.Tiers) == 0 && (len(languages) == 0 || slices.Equal(languages, []string{unlistedLanguage})) {
		return "none"
	}
	numbers := c.TierNumbers()
	lines := make([]string, 0, len(numbers)+len(goReadGates)+2)
	switch len(languages) {
	case 0:
	case 1:
		lines = append(lines, fmt.Sprintf("- language: %s, which a plan of the hub's %s row writes in its overview", c.planSpelling(languages[0]), languages[0]))
	default:
		spellings := make([]string, len(languages))
		for i, name := range languages {
			spellings[i] = c.planSpelling(name)
		}
		lines = append(lines, fmt.Sprintf("- the hub's languages: %s; a plan writes the one its cards' files are of as the language in its overview, and each tier below tests the one its line names", strings.Join(spellings, ", ")))
	}
	if len(c.Tiers) == 0 {
		return strings.Join(lines, "\n")
	}
	for _, number := range numbers {
		tier := c.Tiers[tierKey(number)]
		line := fmt.Sprintf("- %s: %s", tierKey(number), tier.About)
		if name := c.scoperOf(tier); name != "" {
			line = strings.TrimSpace(line) + fmt.Sprintf(" (language: %s)", c.planSpelling(name))
		}
		lines = append(lines, line)
	}
	for _, gate := range goReadGates {
		key, ok := c.Gates[gate]
		if !ok {
			continue
		}
		items := make([]string, len(key.Tiers))
		for i, number := range key.Tiers {
			items[i] = strconv.Itoa(number)
		}
		lines = append(lines, fmt.Sprintf("- gate %s: [%s] %s", gate, strings.Join(items, ", "), key.Scope))
	}
	if c.PlanTier0BudgetSec > 0 {
		lines = append(lines, fmt.Sprintf("- plan tier0 budget: %d seconds, the most a plan's new and changed tier0 tests may add to one tier0 run", c.PlanTier0BudgetSec))
	}
	return strings.Join(lines, "\n")
}
