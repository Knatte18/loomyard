// tiers_test.go covers the pure planning of a call's tier runs and the rendering of a tier's command.

package gatecli

import (
	"bytes"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifyrun"
)

// planConfig returns a gate config with tier0 over the root module and tier1, which covers tier0, over the directory sub.
func planConfig() gateslot.Config {
	return gateslot.Config{
		Tiers: map[string]gateslot.Tier{
			"tier0": {Command: "go test {targets} {args}", Dir: ".", AllTargets: "./...", TimeoutMin: 1, Counter: "go-json", Parallel: 1, Slots: 1},
			"tier1": {Command: "go test -tags integration {targets} {args}", Dir: "sub", AllTargets: "./... ./x/...", TimeoutMin: 1, Counter: "go-json", Parallel: 1, Slots: 1, Covers: []int{0}},
		},
		Scoper:    "go",
		Languages: langtable.Shipped(),
	}
}

// withManualTier3 makes tier1 cover nothing and declares a manual tier3, leaving tier2 undeclared.
func withManualTier3(cfg *gateslot.Config) {
	t1 := cfg.Tiers["tier1"]
	t1.Covers = nil
	cfg.Tiers["tier1"] = t1
	cfg.Tiers["tier3"] = gateslot.Tier{Command: "llm {args}", Dir: ".", TimeoutMin: 1, Counter: "go-json", Parallel: 1, Slots: 1, Manual: true}
}

// describe renders a run as `tier<N> <scope> dir=<dir> <targets>`.
// It joins one `dir=… …` part per invocation with ` | `, and renders no invocations as `none`.
// An invocation that carries terms adds ` terms=<terms>`, a partial one ` partial` and a narrowed share's ` share`.
// The guard step adds ` guard`.
// A build-only run adds ` buildonly`.
// A run with args adds ` args=<args>`,
// and one with watch skips adds ` skip=<names>`.
// A run with held tests adds ` held=<names> recorded=<args>`.
func describe(run tierRun) string {
	parts := make([]string, len(run.invocations))
	for i, invocation := range run.invocations {
		parts[i] = strings.TrimSpace(fmt.Sprintf("dir=%s %s", invocation.dir, strings.Join(invocation.targets, " ")))
		if len(invocation.terms) > 0 {
			parts[i] += " terms=" + strings.Join(invocation.terms, ",")
		}
		if invocation.partial {
			parts[i] += " partial"
		}
		if invocation.share {
			parts[i] += " share"
		}
	}
	if len(parts) == 0 {
		parts = []string{"none"}
	}
	line := fmt.Sprintf("%s %s %s", tierName(run.number), run.scopeForm, strings.Join(parts, " | "))
	if run.guardStep {
		line += " guard"
	}
	if run.buildOnly {
		line += " buildonly"
	}
	if len(run.args) > 0 {
		line += " args=" + strings.Join(run.args, " ")
	}
	if len(run.skip) > 0 {
		line += " skip=" + strings.Join(run.skip, ",")
	}
	if len(run.held) > 0 {
		line += " held=" + strings.Join(run.held, ",") + " recorded=" + strings.Join(run.greenArgs(), " ")
	}
	return line
}

// requestScope returns the scope of a request that names explicit targets, or of one that names none.
// For both forms the scope is fixed.
func requestScope(request testRequest) scope {
	if len(request.targets) > 0 {
		return scope{form: scopeTargets}
	}
	return scope{form: scopeAll, whole: true}
}

func TestPlanTierRuns(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tier1Guards := map[int]map[string][]string{1: {"g": {"TestG"}}}
	bothTierGuards := map[int]map[string][]string{0: {"f": {"TestF"}}, 1: {"g": {"TestG"}}}
	narrower := scope{
		form:      scopeComputed,
		modules:   []moduleTargets{{dir: ".", targets: []string{"./a", "./b"}}, {dir: "nested", targets: []string{"."}}},
		guardStep: true,
		guardDir:  ".",
		guards:    tier1Guards,
	}
	narrowerWithBothTiers := narrower
	narrowerWithBothTiers.guards = bothTierGuards
	card := narrower
	card.form = scopeCard
	card.tagTiers = []int{0, 1, 3}
	cardOfTier0And1 := card
	cardOfTier0And1.tagTiers = []int{0, 1}
	edited := cardOfTier0And1
	edited.editedTiers = []int{1}
	edited.tiers = map[int]tierScope{1: {modules: []moduleTargets{{dir: ".", targets: []string{"./a"}}}}}
	importing := narrower
	importing.importers = []moduleTargets{{dir: ".", targets: []string{"./c"}}}
	dotnet := func(cfg *gateslot.Config) {
		cfg.Scoper = "dotnet"
		t1 := cfg.Tiers["tier1"]
		t1.Covers = nil
		cfg.Tiers["tier1"] = t1
	}
	noCarry := func(cfg *gateslot.Config) {
		t0 := cfg.Tiers["tier0"]
		t0.NoCarry = true
		cfg.Tiers["tier0"] = t0
	}
	projects := tierScope{modules: []moduleTargets{
		{dir: ".", targets: []string{"A/A.csproj"}, terms: []string{"T1", "T2"}},
		{dir: ".", targets: []string{"B/B.csproj"}, terms: []string{"T3"}},
	}}
	// In platformRoot the project A runs on the testing platform under a framework that takes no `--filter`.
	platformRoot := t.TempDir()
	filekit.WriteIn(t, platformRoot, "A/A.csproj", `<Project><PropertyGroup><TestingPlatformDotnetTestSupport>true</TestingPlatformDotnetTestSupport></PropertyGroup>`+
		`<ItemGroup><PackageReference Include="xunit.v3" Version="3.0.0" /></ItemGroup></Project>`)
	filekit.WriteIn(t, platformRoot, "B/B.csproj", `<Project><ItemGroup><PackageReference Include="xunit.v3" Version="3.0.0" /></ItemGroup></Project>`)
	wholeTier0 := func(cfg *gateslot.Config) {
		t0 := cfg.Tiers["tier0"]
		t0.Command = "make test {args}"
		cfg.Tiers["tier0"] = t0
	}
	finalizeKey := func(cfg *gateslot.Config) {
		cfg.Gates = map[string]gateslot.GateKey{"finalize": {Tiers: []int{0}, Scope: "all"}}
	}
	heldLine := `gate test: tier0 skips TestH, since their //lym:only markers do not name --gate "finalize"`
	nestedUnderRoot := map[string][]string{".": {"nested"}}
	tests := []struct {
		name    string
		mutate  func(*gateslot.Config)
		request testRequest
		// scope defaults to the scope of the request's explicit targets, or --all.
		scope scope
		want  []string
		// wantStderr is text the plan must print to stderr.
		wantStderr string
		// wantOtherTiers are the otherTiers every run of the plan must hold;
		// nil leaves them unchecked.
		wantOtherTiers []int
		// wantBuildsFirst is whether each run needs the shared build before its command;
		// nil leaves it unchecked.
		wantBuildsFirst []bool
		// wantVetEnv is the env every vet run of the plan must hold; nil leaves it unchecked.
		wantVetEnv map[string]string
	}{
		{name: "the default is tier0 over its all_targets in its dir", want: []string{"tier0 all dir=. ./..."}},
		{
			name: "a checkout of the base runs no shared build under a row whose red-first needs none",
			mutate: func(cfg *gateslot.Config) {
				cfg.Scoper = "python"
				t0 := cfg.Tiers["tier0"]
				t0.SharedBuild = true
				cfg.Tiers["tier0"] = t0
			},
			request:         testRequest{tiers: []int{0}, checkoutRoot: "/checkout"},
			want:            []string{"tier0 all dir=. ./..."},
			wantBuildsFirst: []bool{false},
		},
		{
			name: "a checkout of the base keeps the shared build under a row whose red-first needs it",
			mutate: func(cfg *gateslot.Config) {
				dotnet(cfg)
				t0 := cfg.Tiers["tier0"]
				t0.SharedBuild = true
				cfg.Tiers["tier0"] = t0
			},
			request:         testRequest{tiers: []int{0}, checkoutRoot: "/checkout"},
			want:            []string{"tier0 all dir=. ./..."},
			wantBuildsFirst: []bool{true},
		},
		{
			name: "every run names the declared tiers a gate key does not run",
			mutate: func(cfg *gateslot.Config) {
				withManualTier3(cfg)
				cfg.Gates = map[string]gateslot.GateKey{"fast": {Tiers: []int{0}, Scope: "all"}}
			},
			request:        testRequest{gate: "fast"},
			want:           []string{"tier0 all dir=. ./..."},
			wantOtherTiers: []int{1, 3},
		},
		{
			name: "a tier a listed tier covers is not among the other tiers",
			mutate: func(cfg *gateslot.Config) {
				withManualTier3(cfg)
				t0 := cfg.Tiers["tier0"]
				t0.Covers = []int{1}
				cfg.Tiers["tier0"] = t0
			},
			want:           []string{"tier0 all dir=. ./..."},
			wantOtherTiers: []int{3},
		},
		{
			name:           "a plan with a guard step names the other tiers, its guard run's tier included",
			mutate:         withManualTier3,
			request:        testRequest{guards: true},
			scope:          scope{form: scopeAll, whole: true, guards: tier1Guards},
			want:           []string{"tier0 all dir=. ./...", "tier1 guard dir=sub guard"},
			wantOtherTiers: []int{1, 3},
		},
		{
			name:    "explicit targets run under the call's class filter terms, partial",
			request: testRequest{targets: []string{"/c/T/T.csproj"}, terms: []string{"FullyQualifiedName~N.C.M"}},
			want:    []string{"tier0 targets dir=. /c/T/T.csproj terms=FullyQualifiedName~N.C.M partial"},
		},
		{
			name:    "tiers run ascending and without repeats",
			mutate:  func(cfg *gateslot.Config) { t1 := cfg.Tiers["tier1"]; t1.Covers = nil; cfg.Tiers["tier1"] = t1 },
			request: testRequest{tiers: []int{1, 0, 1}},
			want:    []string{"tier0 all dir=. ./...", "tier1 all dir=sub ./... ./x/..."},
		},
		{
			name:       "a covered tier is dropped and named on stderr",
			request:    testRequest{tiers: []int{0, 1}},
			want:       []string{"tier1 all dir=sub ./... ./x/..."},
			wantStderr: "tier0 is covered by tier1",
		},
		{
			name:       "--upto runs the declared tiers through N and skips a manual one, naming it",
			mutate:     withManualTier3,
			request:    testRequest{upto: 5, uptoGiven: true},
			want:       []string{"tier0 all dir=. ./...", "tier1 all dir=sub ./... ./x/..."},
			wantStderr: "tier3 is manual and runs only when --tier names it",
		},
		{
			name:    "--upto 0 runs tier0 alone",
			mutate:  withManualTier3,
			request: testRequest{upto: 0, uptoGiven: true},
			want:    []string{"tier0 all dir=. ./..."},
		},
		{
			name:    "--tier adds a manual tier beside --upto",
			mutate:  withManualTier3,
			request: testRequest{tiers: []int{3}, upto: 3, uptoGiven: true},
			want:    []string{"tier0 all dir=. ./...", "tier1 all dir=sub ./... ./x/...", "tier3 all dir=."},
		},
		{
			name:       "--upto drops a tier another tier in its range covers",
			request:    testRequest{upto: 1, uptoGiven: true},
			want:       []string{"tier1 all dir=sub ./... ./x/..."},
			wantStderr: "tier0 is covered by tier1",
		},
		{
			name: "a gate key's tiers are the listed tiers, ascending, a manual one included",
			mutate: func(cfg *gateslot.Config) {
				withManualTier3(cfg)
				cfg.Gates = map[string]gateslot.GateKey{"both": {Tiers: []int{3, 0}, Scope: "all"}}
			},
			request: testRequest{gate: "both"},
			want:    []string{"tier0 all dir=. ./...", "tier3 all dir=."},
		},
		{
			name: "a gate key's tier another listed tier covers is dropped and named on stderr",
			mutate: func(cfg *gateslot.Config) {
				cfg.Gates = map[string]gateslot.GateKey{"both": {Tiers: []int{0, 1}, Scope: "all"}}
			},
			request:    testRequest{gate: "both"},
			want:       []string{"tier1 all dir=sub ./... ./x/..."},
			wantStderr: "tier0 is covered by tier1",
		},
		{
			name:    "explicit targets run verbatim in the -C directory",
			request: testRequest{tiers: []int{0}, targets: []string{"./a", "./b"}, dir: "/work/nested"},
			want:    []string{"tier0 targets dir=/work/nested ./a ./b"},
		},
		{
			name: "explicit targets run a tier whose command cannot take them whole, naming it, beside a tier that takes them",
			mutate: func(cfg *gateslot.Config) {
				wholeTier0(cfg)
				t1 := cfg.Tiers["tier1"]
				t1.Covers = nil
				cfg.Tiers["tier1"] = t1
			},
			request:    testRequest{tiers: []int{0, 1}, targets: []string{"./a"}},
			want:       []string{"tier0 targets dir=. ./a", "tier1 targets dir=sub ./a"},
			wantStderr: "gate test: the command of tier0 holds neither {targets} nor {test_targets}, so it runs whole\n",
		},
		{
			name:    "explicit targets run in the tier's dir without -C",
			request: testRequest{tiers: []int{1}, targets: []string{"./a"}},
			want:    []string{"tier1 targets dir=sub ./a"},
		},
		{
			name:    "--all takes all_targets",
			request: testRequest{tiers: []int{1}, all: true},
			want:    []string{"tier1 all dir=sub ./... ./x/..."},
		},
		{
			name:    "a guard group follows the listed tiers under the dir of its own tier",
			request: testRequest{tiers: []int{0}, guards: true},
			scope:   scope{form: scopeAll, whole: true, guards: tier1Guards},
			want:    []string{"tier0 all dir=. ./...", "tier1 guard dir=sub guard"},
		},
		{
			name:  "guard tests in tier0 and tier1 files plan two groups under their own tiers, ascending",
			scope: narrowerWithBothTiers,
			want:  []string{"tier0 computed dir=. ./a ./b share | dir=nested . share", "tier0 guard dir=. guard", "tier1 guard dir=. guard"},
		},
		{
			name:    "a group is skipped when the call ran its tier whole",
			request: testRequest{tiers: []int{0, 1}, guards: true},
			scope:   scope{form: scopeAll, whole: true, guards: tier1Guards},
			want:    []string{"tier1 all dir=sub ./... ./x/..."},
		},
		{
			name:    "a group is skipped when a tier covering its tier ran whole",
			request: testRequest{tiers: []int{1}, guards: true},
			scope:   scope{form: scopeAll, whole: true, guards: map[int]map[string][]string{0: {"f": {"TestF"}}}},
			want:    []string{"tier1 all dir=sub ./... ./x/..."},
		},
		{
			name:    "a group still runs after its tier ran over explicit targets",
			request: testRequest{tiers: []int{1}, guards: true, targets: []string{"./a"}},
			scope:   scope{form: scopeTargets, guards: tier1Guards},
			want:    []string{"tier1 targets dir=sub ./a", "tier1 guard dir=sub guard"},
		},
		{
			name:    "no guard group is planned when the scan found no guard test",
			request: testRequest{guards: true},
			scope:   scope{form: scopeAll, whole: true, guards: map[int]map[string][]string{}},
			want:    []string{"tier0 all dir=. ./..."},
		},
		{
			name:  "a per-module scope runs the tier once per module, then the guard group in the scope's guard dir",
			scope: narrower,
			want:  []string{"tier0 computed dir=. ./a ./b share | dir=nested . share", "tier1 guard dir=. guard"},
		},
		{
			name:       "a command without {targets} runs once, whole, under a narrower scope, naming it",
			mutate:     wholeTier0,
			scope:      narrower,
			want:       []string{"tier0 computed dir=. ./...", "tier1 guard dir=. guard"},
			wantStderr: "gate test: the command of tier0 holds neither {targets} nor {test_targets}, so it runs whole\n",
		},
		{
			name: "a command holding {test_targets} alone narrows like one holding {targets}",
			mutate: func(cfg *gateslot.Config) {
				t0 := cfg.Tiers["tier0"]
				t0.Command = "go test {test_targets} {args}"
				cfg.Tiers["tier0"] = t0
			},
			scope: narrower,
			want:  []string{"tier0 computed dir=. ./a ./b share | dir=nested . share", "tier1 guard dir=. guard"},
		},
		{
			name:  "an empty scope runs no listed tier's command, and the guard group is still planned",
			scope: scope{form: scopeComputed, guardStep: true, guardDir: ".", guards: tier1Guards},
			want:  []string{"tier0 computed none", "tier1 guard dir=. guard"},
		},
		{
			name: "a repository with no code runs neither the command nor the build of a tier that takes targets, a carry: false one included",
			mutate: func(cfg *gateslot.Config) {
				noCarry(cfg)
				cfg.Scoper = "typescript"
				t0 := cfg.Tiers["tier0"]
				t0.SharedBuild, t0.Counter = true, counterVitest
				cfg.Tiers["tier0"] = t0
			},
			scope:      scope{form: scopeComputed, tiers: map[int]tierScope{0: {noTests: true}}, noCodeTiers: []int{0}},
			want:       []string{"tier0 computed none"},
			wantStderr: "gate test: the repository holds no typescript code (.ts, .tsx, .mts, .cts, .js, .jsx, .mjs, .cjs), so tier0 has nothing to run\n",
		},
		{
			name:   "a repository with no code still runs a command that takes no targets",
			mutate: wholeTier0,
			scope:  scope{form: scopeAll, whole: true, noCodeTiers: []int{0}},
			want:   []string{"tier0 all dir=. ./..."},
		},
		{
			name:  "a whole fallback runs the tier whole and still plans the guard group",
			scope: scope{form: scopeComputed, whole: true, guardStep: true, guardDir: ".", guards: tier1Guards},
			want:  []string{"tier0 computed dir=. ./...", "tier1 guard dir=. guard"},
		},
		{
			name:    "a whole scope that ran the group's tier whole plans no guard group",
			request: testRequest{tiers: []int{1}},
			scope:   scope{form: scopeComputed, whole: true, guardStep: true, guardDir: ".", guards: tier1Guards},
			want:    []string{"tier1 computed dir=sub ./... ./x/..."},
		},
		{
			name:    "a narrower scope plans the guard group although the listed tier is the group's tier",
			request: testRequest{tiers: []int{1}},
			scope:   narrower,
			want:    []string{"tier1 computed dir=. ./a ./b share | dir=nested . share", "tier1 guard dir=. guard"},
		},
		{
			name:           "a --card scope vets each tag tier no listed tier runs, after the listed tiers and before the guard group",
			mutate:         withManualTier3,
			scope:          card,
			want:           []string{"tier0 card dir=. ./a ./b share | dir=nested . share", "tier1 vet dir=. ./a ./b | dir=nested .", "tier3 vet dir=. ./a ./b | dir=nested .", "tier1 guard dir=. guard"},
			wantOtherTiers: []int{1, 3},
		},
		{
			name:    "a --card scope vets no tier a listed tier covers",
			request: testRequest{tiers: []int{1}},
			scope:   cardOfTier0And1,
			want:    []string{"tier1 card dir=. ./a ./b share | dir=nested . share", "tier1 guard dir=. guard"},
		},
		{
			name:  "a --card scope runs an edited tier over its share after the listed tiers and before the vet runs",
			scope: edited,
			want:  []string{"tier0 card dir=. ./a ./b share | dir=nested . share", "tier1 card dir=. ./a share", "tier1 vet dir=. ./a ./b | dir=nested .", "tier1 guard dir=. guard"},
		},
		{
			name:  "a scope naming the change's importers vets them under tier0 after the listed tiers and before the guard group",
			scope: importing,
			want:  []string{"tier0 computed dir=. ./a ./b share | dir=nested . share", "tier0 vet dir=. ./c", "tier1 guard dir=. guard"},
		},
		{
			name: "the importers' vet run takes the env of the hub's language when tier0 is of another",
			mutate: func(cfg *gateslot.Config) {
				t0 := cfg.Tiers["tier0"]
				t0.Scoper, t0.Env = "python", map[string]string{"PYTHONHASHSEED": "0"}
				cfg.Tiers["tier0"] = t0
				t1 := cfg.Tiers["tier1"]
				t1.Covers, t1.Env = nil, map[string]string{"CGO_ENABLED": "1"}
				cfg.Tiers["tier1"] = t1
			},
			request:    testRequest{tiers: []int{1}},
			scope:      importing,
			want:       []string{"tier1 computed dir=. ./a ./b share | dir=nested . share", "tier0 vet dir=. ./c", "tier1 guard dir=. guard"},
			wantVetEnv: map[string]string{"CGO_ENABLED": "1"},
		},
		{
			name:   "a --card scope under the none scoper plans no vet run",
			mutate: func(cfg *gateslot.Config) { cfg.Scoper = "none" },
			scope:  scope{form: scopeCard, whole: true, tagTiers: []int{1}},
			want:   []string{"tier0 card dir=. ./..."},
		},
		{
			name:    "explicit targets under the dotnet scoper run one invocation per project in every tier",
			mutate:  dotnet,
			request: testRequest{tiers: []int{0, 1}, targets: []string{"A/A.csproj", "B/B.csproj"}},
			want:    []string{"tier0 targets dir=. A/A.csproj | dir=. B/B.csproj", "tier1 targets dir=sub A/A.csproj | dir=sub B/B.csproj"},
		},
		{
			name:   "a narrowed dotnet share runs one partial invocation per project with its terms",
			mutate: dotnet,
			scope:  scope{form: scopeComputed, tiers: map[int]tierScope{0: projects}},
			want:   []string{"tier0 computed dir=. A/A.csproj terms=T1,T2 partial share | dir=. B/B.csproj terms=T3 partial share"},
		},
		{
			name:    "a project on the testing platform whose framework takes no --filter runs whole",
			mutate:  dotnet,
			request: testRequest{root: platformRoot},
			scope:   scope{form: scopeComputed, tiers: map[int]tierScope{0: projects}},
			want:    []string{"tier0 computed dir=. A/A.csproj share | dir=. B/B.csproj terms=T3 partial share"},
		},
		{
			name: "a narrowed dotnet share for a command without {targets} runs once, whole, with no terms",
			mutate: func(cfg *gateslot.Config) {
				dotnet(cfg)
				t0 := cfg.Tiers["tier0"]
				t0.Command = "dotnet test {filter}"
				cfg.Tiers["tier0"] = t0
			},
			scope:      scope{form: scopeComputed, tiers: map[int]tierScope{0: projects}},
			want:       []string{"tier0 computed dir=. ./..."},
			wantStderr: "gate test: the command of tier0 holds neither {targets} nor {test_targets}, so it runs whole\n",
		},
		{
			name:    "dotnet shares split by base: one tier narrowed, another whole with no terms",
			mutate:  dotnet,
			request: testRequest{tiers: []int{0, 1}},
			scope:   scope{form: scopeComputed, tiers: map[int]tierScope{0: {whole: true}, 1: projects}},
			want:    []string{"tier0 computed dir=. ./...", "tier1 computed dir=. A/A.csproj terms=T1,T2 partial share | dir=. B/B.csproj terms=T3 partial share"},
		},
		{
			name: "a dotnet scope that selected no test class gives a shared_build tier no invocation and runs another tier whole",
			mutate: func(cfg *gateslot.Config) {
				dotnet(cfg)
				t0 := cfg.Tiers["tier0"]
				t0.SharedBuild = true
				cfg.Tiers["tier0"] = t0
			},
			request:    testRequest{tiers: []int{0, 1}},
			scope:      scope{form: scopeComputed, tiers: map[int]tierScope{0: {noTests: true}, 1: {noTests: true}}},
			want:       []string{"tier0 computed none buildonly", "tier1 computed dir=sub ./... | dir=sub ./x/..."},
			wantStderr: "gate test: the scope selected no test class, so tier1 runs whole",
		},
		{
			name: "a shared_build tier that runs no test names the changed files and the call that runs it whole",
			mutate: func(cfg *gateslot.Config) {
				dotnet(cfg)
				t0 := cfg.Tiers["tier0"]
				t0.SharedBuild = true
				cfg.Tiers["tier0"] = t0
			},
			scope:      scope{form: scopeComputed, tiers: map[int]tierScope{0: {noTests: true, unselected: []string{"Lib/A.cs", "Lib/B.cs"}}}},
			want:       []string{"tier0 computed none buildonly"},
			wantStderr: "gate test: tier0 runs no test for Lib/A.cs, Lib/B.cs, since the scope found none that reaches the change there, so a pass says nothing about it; \"lym gate test --tier 0 --all\" runs the tests of tier0 whole\n",
		},
		{
			name: "a narrowed share names the changed files it leaves untested and the landing gate that covers its tier",
			mutate: func(cfg *gateslot.Config) {
				dotnet(cfg)
				t1 := cfg.Tiers["tier1"]
				t1.Covers = []int{0}
				cfg.Tiers["tier1"] = t1
				cfg.Gates = map[string]gateslot.GateKey{"finalize": {Tiers: []int{1}, Scope: "all"}}
			},
			scope:      scope{form: scopeComputed, tiers: map[int]tierScope{0: {modules: projects.modules, unselected: []string{"Lib/A.cs"}}}},
			want:       []string{"tier0 computed dir=. A/A.csproj terms=T1,T2 partial share | dir=. B/B.csproj terms=T3 partial share"},
			wantStderr: "gate test: tier0 runs no test for Lib/A.cs, since the scope found none that reaches the change there, so a pass says nothing about it; \"lym gate test --gate finalize\" runs the tests of tier0 whole\n",
		},
		{
			name: "a whole run under the dotnet scoper keeps all_targets that hold an option in one invocation",
			mutate: func(cfg *gateslot.Config) {
				dotnet(cfg)
				t1 := cfg.Tiers["tier1"]
				t1.AllTargets = "All.sln -c Release"
				cfg.Tiers["tier1"] = t1
				t0 := cfg.Tiers["tier0"]
				t0.AllTargets = "All.sln /p:RunSlowTests=true"
				cfg.Tiers["tier0"] = t0
			},
			request: testRequest{tiers: []int{0, 1}},
			want:    []string{"tier0 all dir=. All.sln /p:RunSlowTests=true", "tier1 all dir=sub All.sln -c Release"},
		},
		{
			name: "a no-test-class share gives a shared_build tier a build-only run and a shared_build carry: false tier its whole run, one invocation per target",
			mutate: func(cfg *gateslot.Config) {
				dotnet(cfg)
				for _, key := range []string{"tier0", "tier1"} {
					tier := cfg.Tiers[key]
					tier.SharedBuild = true
					cfg.Tiers[key] = tier
				}
				t1 := cfg.Tiers["tier1"]
				t1.NoCarry = true
				cfg.Tiers["tier1"] = t1
			},
			request: testRequest{tiers: []int{0, 1}},
			scope:   scope{form: scopeComputed, tiers: map[int]tierScope{0: {noTests: true}, 1: {noTests: true}}},
			want:    []string{"tier0 computed none buildonly", "tier1 computed dir=sub ./... | dir=sub ./x/..."},
		},
		{
			name:    "a marked scope's listed tier runs no command under --no-carry",
			request: testRequest{noCarry: true},
			scope:   scope{form: scopeMarked, guardStep: true, guardDir: ".", guards: tier1Guards},
			want:    []string{"tier0 marked none", "tier1 guard dir=. guard"},
		},
		{
			name:    "a --no-carry call runs a carrying tier whole under a narrowed computed scope",
			request: testRequest{noCarry: true},
			scope:   narrower,
			want:    []string{"tier0 computed dir=. ./...", "tier1 guard dir=. guard"},
		},
		{
			name:   "a carry: false tier runs whole under a narrowed computed scope",
			mutate: noCarry,
			scope:  narrower,
			want:   []string{"tier0 computed dir=. ./...", "tier1 guard dir=. guard"},
		},
		{
			name:   "a carry: false tier runs whole under a --card scope",
			mutate: noCarry,
			scope:  scope{form: scopeCard, modules: narrower.modules, tagTiers: []int{0}},
			want:   []string{"tier0 card dir=. ./..."},
		},
		{
			name:   "a carry: false tier runs whole under the empty scope",
			mutate: noCarry,
			scope:  scope{form: scopeComputed},
			want:   []string{"tier0 computed dir=. ./..."},
		},
		{
			name: "a carry: false shared_build tier runs whole under a no-test-class share",
			mutate: func(cfg *gateslot.Config) {
				dotnet(cfg)
				noCarry(cfg)
				t0 := cfg.Tiers["tier0"]
				t0.SharedBuild = true
				cfg.Tiers["tier0"] = t0
			},
			scope: scope{form: scopeComputed, tiers: map[int]tierScope{0: {noTests: true}}},
			want:  []string{"tier0 computed dir=. ./..."},
		},
		{
			name: "a carry: false tier runs whole, with no terms, under a narrowed dotnet share",
			mutate: func(cfg *gateslot.Config) {
				dotnet(cfg)
				noCarry(cfg)
			},
			scope: scope{form: scopeComputed, tiers: map[int]tierScope{0: projects}},
			want:  []string{"tier0 computed dir=. ./..."},
		},
		{
			name:       "a narrowed share with skip names gets -skip after the call's own words, the skip names and a stderr line",
			request:    testRequest{args: []string{"-v"}},
			scope:      scope{form: scopeComputed, modules: narrower.modules, skip: []string{"TestA", "TestB"}},
			want:       []string{"tier0 computed dir=. ./a ./b share | dir=nested . share args=-v -skip ^(TestA|TestB)$ skip=TestA,TestB"},
			wantStderr: "gate test: tier0 skips TestA, TestB, since no changed file matches their //lym:watch patterns",
		},
		{
			name:       "a whole share with skip names gets -skip too",
			scope:      scope{form: scopeAll, whole: true, skip: []string{"TestA"}},
			want:       []string{"tier0 all dir=. ./... args=-skip ^(TestA)$ skip=TestA"},
			wantStderr: "gate test: tier0 skips TestA, since no changed file matches their //lym:watch patterns",
		},
		{
			name:       "a held test joins a narrowed share's watch skip, and the recorded args keep the watch skip alone",
			mutate:     finalizeKey,
			request:    testRequest{gate: "finalize", args: []string{"-v"}, held: []string{"TestH"}},
			scope:      scope{form: scopeComputed, modules: narrower.modules, skip: []string{"TestA"}},
			want:       []string{"tier0 computed dir=. ./a ./b share | dir=nested . share args=-v -skip ^(TestA|TestH)$ skip=TestA,TestH held=TestH recorded=-v -skip ^(TestA)$"},
			wantStderr: heldLine,
		},
		{
			name:       "a whole run skips a held test, recording no args",
			mutate:     finalizeKey,
			request:    testRequest{gate: "finalize", held: []string{"TestH"}},
			want:       []string{"tier0 all dir=. ./... args=-skip ^(TestH)$ skip=TestH held=TestH recorded="},
			wantStderr: heldLine,
		},
		{
			name: "a tier of another language gets no Go skip, and its number's guard tests are named as unrun",
			mutate: func(cfg *gateslot.Config) {
				t1 := cfg.Tiers["tier1"]
				t1.Covers, t1.Scoper = nil, "python"
				cfg.Tiers["tier1"] = t1
				cfg.Gates = map[string]gateslot.GateKey{"finalize": {Tiers: []int{0, 1}, Scope: "all"}}
			},
			request: testRequest{gate: "finalize", guards: true, held: []string{"TestH"}},
			scope:   scope{form: scopeAll, whole: true, guards: tier1Guards, nested: map[string][]string{"sub": {"sub/nested"}}},
			want: []string{
				"tier0 all dir=. ./... args=-skip ^(TestH)$ skip=TestH held=TestH recorded=",
				"tier1 all dir=sub ./... ./x/...",
			},
			wantStderr: "the guard and marked tests of tier1 in g do not run, since that tier is of the python row",
		},
		{
			name:       "explicit targets beside --gate skip a held test",
			mutate:     finalizeKey,
			request:    testRequest{gate: "finalize", targets: []string{"./a"}, held: []string{"TestH"}},
			want:       []string{"tier0 targets dir=. ./a args=-skip ^(TestH)$ skip=TestH held=TestH recorded="},
			wantStderr: heldLine,
		},
		{
			name:    "a call whose args carry -run gets no -skip, for a watched or a held test",
			request: testRequest{args: []string{"-run", "X"}, held: []string{"TestH"}},
			scope:   scope{form: scopeComputed, modules: narrower.modules, skip: []string{"TestA"}},
			want:    []string{"tier0 computed dir=. ./a ./b share | dir=nested . share args=-run X"},
		},
		{
			name: "a tier whose command lacks {args} gets no -skip",
			mutate: func(cfg *gateslot.Config) {
				t0 := cfg.Tiers["tier0"]
				t0.Command = "go test {targets}"
				cfg.Tiers["tier0"] = t0
			},
			scope: scope{form: scopeComputed, modules: narrower.modules, skip: []string{"TestA"}},
			want:  []string{"tier0 computed dir=. ./a ./b share | dir=nested . share"},
		},
		{
			name:    "a carry: false tier narrows to explicit targets like any tier",
			mutate:  noCarry,
			request: testRequest{tiers: []int{0}, targets: []string{"./a"}},
			want:    []string{"tier0 targets dir=. ./a"},
		},
		{
			name:  "a whole tier runs its all_targets, then ./... in each nested module",
			scope: scope{form: scopeAll, whole: true, nested: nestedUnderRoot},
			want:  []string{"tier0 all dir=. ./... | dir=nested ./..."},
		},
		{
			name:       "a whole tier under a scoper that runs no nested module names the one it reaches",
			mutate:     func(cfg *gateslot.Config) { cfg.Scoper = "none" },
			scope:      scope{form: scopeAll, whole: true, unrunNested: nestedUnderRoot},
			want:       []string{"tier0 all dir=. ./..."},
			wantStderr: `gate test: tier0 runs none of the Go modules nested in . that its targets reach, so they stay untested: nested; list go in gate.languages and set gate.tiers.tier0.scoper to go to run them, since the tier is of the none row`,
		},
		{
			name:       "an explicit target in a nested module the scoper does not run names that module",
			mutate:     func(cfg *gateslot.Config) { cfg.Scoper = "none" },
			request:    testRequest{targets: []string{"./a", "./nested/b"}},
			scope:      scope{form: scopeTargets, unrunNested: nestedUnderRoot},
			want:       []string{"tier0 targets dir=. ./a ./nested/b"},
			wantStderr: `gate test: tier0 runs none of the Go modules nested in . that its targets reach, so they stay untested: nested; list go in gate.languages and set gate.tiers.tier0.scoper to go to run them, since the tier is of the none row`,
		},
		{
			name:    "a tier in another dir takes no nested module of the root's",
			request: testRequest{tiers: []int{1}},
			scope:   scope{form: scopeAll, whole: true, nested: nestedUnderRoot},
			want:    []string{"tier1 all dir=sub ./... ./x/..."},
		},
		{
			name:   "a command without {targets} runs once over a whole scope with a nested module",
			mutate: wholeTier0,
			scope:  scope{form: scopeAll, whole: true, nested: nestedUnderRoot},
			want:   []string{"tier0 all dir=. ./..."},
		},
		{
			name:    "explicit targets in both modules run one invocation each",
			request: testRequest{targets: []string{"./a", "./nested/b"}},
			scope:   scope{form: scopeTargets, nested: nestedUnderRoot},
			want:    []string{"tier0 targets dir=. ./a | dir=nested ./b"},
		},
		{
			name:    "a target in a nested module alone leaves out the tier's own invocation",
			request: testRequest{targets: []string{"./nested"}},
			scope:   scope{form: scopeTargets, nested: nestedUnderRoot},
			want:    []string{"tier0 targets dir=nested ."},
		},
		{
			name:    "a wildcard and an absolute target reach a nested module",
			request: testRequest{root: "/work", targets: []string{"./nested/...", "/work/nested/c"}},
			scope:   scope{form: scopeTargets, nested: nestedUnderRoot},
			want:    []string{"tier0 targets dir=nested ./... ./c"},
		},
		{
			name:    "a target spelled from the tier's dir reaches its nested module",
			request: testRequest{tiers: []int{1}, targets: []string{"./nested"}},
			scope:   scope{form: scopeTargets, nested: map[string][]string{"sub": {"sub/nested"}}},
			want:    []string{"tier1 targets dir=sub/nested ."},
		},
		{
			name:  "a narrowed share gains no invocation from a nested module",
			scope: scope{form: scopeComputed, modules: narrower.modules, nested: nestedUnderRoot},
			want:  []string{"tier0 computed dir=. ./a ./b share | dir=nested . share"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := planConfig()
			if tc.mutate != nil {
				tc.mutate(&cfg)
			}
			var stderr bytes.Buffer
			tc.request.stderr = &stderr
			sc := tc.scope
			if sc.form == "" {
				sc = requestScope(tc.request)
			}
			runs, err := planTierRuns(cfg, tc.request, sc)
			if err != nil {
				t.Fatalf("planTierRuns() error = %v", err)
			}
			got := make([]string, len(runs))
			for i, run := range runs {
				got[i] = describe(run)
				if tc.wantVetEnv != nil && run.vetStep && !reflect.DeepEqual(run.tier.Env, tc.wantVetEnv) {
					t.Errorf("planTierRuns() run %q env = %v; want %v", got[i], run.tier.Env, tc.wantVetEnv)
				}
				if tc.wantOtherTiers != nil && !slices.Equal(run.otherTiers, tc.wantOtherTiers) {
					t.Errorf("planTierRuns() run %q otherTiers = %v; want %v", got[i], run.otherTiers, tc.wantOtherTiers)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("planTierRuns() = %q; want %q", got, tc.want)
			}
			if tc.wantBuildsFirst != nil {
				builds := make([]bool, len(runs))
				for i, run := range runs {
					builds[i] = buildsFirst(run)
				}
				if !slices.Equal(builds, tc.wantBuildsFirst) {
					t.Errorf("buildsFirst() of the planned runs = %v; want %v", builds, tc.wantBuildsFirst)
				}
			}
			if !strings.Contains(stderr.String(), tc.wantStderr) {
				t.Errorf("stderr = %q; want it to hold %q", stderr.String(), tc.wantStderr)
			}
		})
	}

	refusals := []struct {
		name    string
		mutate  func(*gateslot.Config)
		request testRequest
		// scope defaults to the scope of the request's explicit targets, or --all.
		scope scope
		want  string
		// exact is the whole refusal, for one that names no `lym config gate` way forward.
		exact string
	}{
		{
			name: "words after -- for a tier without {args}",
			mutate: func(cfg *gateslot.Config) {
				t0 := cfg.Tiers["tier0"]
				t0.Command = "dotnet test {targets}"
				cfg.Tiers["tier0"] = t0
			},
			request: testRequest{args: []string{"-v"}},
			want:    "command of tier0 holds no {args}",
		},
		{
			name:    "explicit targets that no listed tier's command takes",
			mutate:  wholeTier0,
			request: testRequest{targets: []string{"./a", "./b"}},
			exact:   `gate test: no command of tier0 holds {targets} or {test_targets}, so its targets, ./a ./b, reach no tier this call runs; way forward: drop the targets to run tier0 whole, or select tests by a filter after "--" in their place, which fills each command's {args}, as in lym gate test --tier 0 -- <a filter selecting the tests>, or name with --tier a tier whose command takes targets, then re-run the same command; to add {targets} to a tier's command, run "lym config gate" from the prime` + roleClause,
		},
		{
			name: "explicit targets that no listed tier's command takes, under a runner that hides a passing test's output",
			mutate: func(cfg *gateslot.Config) {
				t0 := cfg.Tiers["tier0"]
				t0.Command, t0.Counter = "dotnet test Slow.csproj {args}", counterVSTest
				cfg.Tiers["tier0"] = t0
			},
			request: testRequest{targets: []string{"Slow"}},
			exact:   `gate test: no command of tier0 holds {targets} or {test_targets}, so its targets, Slow, reach no tier this call runs; way forward: drop the targets to run tier0 whole, or select tests by a filter after "--" in their place, which fills each command's {args}, as in lym gate test --tier 0 -- <a filter selecting the tests> (add --logger "console;verbosity=detailed" after the filter to see a passing test's own output, which the runner otherwise hides), or name with --tier a tier whose command takes targets, then re-run the same command; to add {targets} to a tier's command, run "lym config gate" from the prime` + roleClause,
		},
		{
			name: "explicit targets that no listed tier's command takes, and no {args} to filter by",
			mutate: func(cfg *gateslot.Config) {
				t0 := cfg.Tiers["tier0"]
				t0.Command = "make test"
				cfg.Tiers["tier0"] = t0
			},
			request: testRequest{targets: []string{"./a"}},
			exact:   `gate test: no command of tier0 holds {targets} or {test_targets}, so its targets, ./a, reach no tier this call runs; way forward: drop the targets to run tier0 whole, or name with --tier a tier whose command takes targets, then re-run the same command; to add {targets} to a tier's command, run "lym config gate" from the prime` + roleClause,
		},
		{name: "an undeclared tier", request: testRequest{tiers: []int{5}}, want: "declares no tier5"},
		{
			name:   "a hub with no tier0",
			mutate: func(cfg *gateslot.Config) { delete(cfg.Tiers, "tier0") },
			exact: `gate test: the hub declares no tier0, and no call of lym gate test runs a tier until it does, since tier0 is the tier every call without --tier, --upto or --gate runs; ` +
				`way forward: declare gate.tiers.tier0 from the prime with "lym config gate --set 'tiers.tier0={command: ..., all_targets: ..., timeout_min: ..., counter: ...}'", then re-run the same command; ` +
				`a session that is not the prime cannot declare it, so it reports status: FAILED naming gate.tiers.tier0 to its parent and runs no test any other way`,
		},
		{
			name:    "a covers entry naming an undeclared tier",
			mutate:  func(cfg *gateslot.Config) { t1 := cfg.Tiers["tier1"]; t1.Covers = []int{7}; cfg.Tiers["tier1"] = t1 },
			request: testRequest{tiers: []int{1}},
			want:    "tier1 covers tier7",
		},
		{
			name:    "a guard group whose tier is undeclared",
			request: testRequest{guards: true},
			scope:   scope{form: scopeAll, whole: true, guards: map[int]map[string][]string{9: {"g": {"TestG"}}}},
			want:    "declares no tier9",
		},
		{
			name: "a guard group whose tier command lacks {targets}",
			mutate: func(cfg *gateslot.Config) {
				t1 := cfg.Tiers["tier1"]
				t1.Command = "go test {args}"
				cfg.Tiers["tier1"] = t1
			},
			request: testRequest{guards: true},
			scope:   scope{form: scopeAll, whole: true, guards: map[int]map[string][]string{1: {"g": {"TestG"}}}},
			want:    "must hold {targets} or {test_targets} and {args}",
		},
		{
			name: "a guard group whose tier command lacks {args}",
			mutate: func(cfg *gateslot.Config) {
				t1 := cfg.Tiers["tier1"]
				t1.Command = "go test {targets}"
				cfg.Tiers["tier1"] = t1
			},
			request: testRequest{guards: true},
			scope:   scope{form: scopeAll, whole: true, guards: map[int]map[string][]string{1: {"g": {"TestG"}}}},
			want:    "must hold {targets} or {test_targets} and {args}",
		},
		{
			name: "a marked scope whose tests are of a tier of another language",
			mutate: func(cfg *gateslot.Config) {
				t1 := cfg.Tiers["tier1"]
				t1.Covers, t1.Scoper = nil, "python"
				cfg.Tiers["tier1"] = t1
			},
			scope: scope{form: scopeMarked, guardStep: true, guards: map[int]map[string][]string{1: {"g": {"TestG"}}}},
			want:  "tier1, which is of the python row",
		},
		{
			name:    "--guards under the none scoper",
			mutate:  func(cfg *gateslot.Config) { cfg.Scoper = "none" },
			request: testRequest{guards: true},
			want:    `the hub's languages in gate.languages are "none"`,
		},
		{
			name:    "--guards under the dotnet scoper",
			mutate:  func(cfg *gateslot.Config) { cfg.Scoper = "dotnet" },
			request: testRequest{guards: true},
			exact:   `gate test: --guards needs a tier of the go row to find the guard tests, but no tier is of that row and the hub's languages in gate.languages are "dotnet"; way forward: drop --guards, or list go in gate.languages and set gate.tiers.<tier>.scoper to go on a tier of Go tests, then re-run the same command`,
		},
		{
			name: "words after -- that set the results directory of a tier with results trx",
			mutate: func(cfg *gateslot.Config) {
				t0 := cfg.Tiers["tier0"]
				t0.Command, t0.Counter, t0.Results = "dotnet test {targets} {args}", "vstest", resultsTRX
				cfg.Tiers["tier0"] = t0
			},
			request: testRequest{args: []string{"--results-directory", "/elsewhere"}},
			exact:   `gate test: the words after "--" hold --results-directory, which the gate sets itself because tier0 reads its results file; way forward: drop --results-directory from the words after "--", then re-run the same command`,
		},
		{
			name: "a --filter after -- for a tier whose command holds its own --filter",
			mutate: func(cfg *gateslot.Config) {
				t0 := cfg.Tiers["tier0"]
				t0.Command, t0.Counter = "dotnet test {targets} --filter TestCategory=Long {args}", "vstest"
				cfg.Tiers["tier0"] = t0
			},
			request: testRequest{args: []string{"--filter", "Name=X"}},
			exact: `gate test: the words after "--" carry --filter, and the command of tier0 holds a --filter of its own, so dotnet test would get two and refuse the call; ` +
				`move the command's filter expression into gate.tiers.tier0.filter and put {filter} in its place, so the gate ANDs the two; way forward: fix it with "lym config gate" from the prime` + roleClause,
		},
		{
			name: "a filterset after -- for a nextest tier whose command holds its own",
			mutate: func(cfg *gateslot.Config) {
				t0 := cfg.Tiers["tier0"]
				t0.Command, t0.Counter = "cargo nextest run -E 'not test(slow)' {targets} {args}", "nextest"
				cfg.Tiers["tier0"] = t0
			},
			request: testRequest{args: []string{"-E", "test(parse)"}},
			exact: `gate test: the words after "--" carry a filterset, and the command of tier0 holds one of its own, so cargo-nextest would run every test either one selects; ` +
				`take the filterset out of the tier's command; way forward: fix it with "lym config gate" from the prime` + roleClause,
		},
		{
			name:    "words after -- that end in --filter with no expression",
			request: testRequest{args: []string{"-v", "--filter"}},
			exact:   `gate test: the words after "--" end in --filter with no expression; way forward: give the expression after --filter, then re-run the same command`,
		},
	}
	for _, tc := range refusals {
		t.Run("refuses "+tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := planConfig()
			if tc.mutate != nil {
				tc.mutate(&cfg)
			}
			sc := tc.scope
			if sc.form == "" {
				sc = requestScope(tc.request)
			}
			_, err := planTierRuns(cfg, tc.request, sc)
			if err == nil {
				t.Fatal("planTierRuns() error = nil; want a refusal")
			}
			if tc.exact != "" {
				if err.Error() != tc.exact {
					t.Errorf("planTierRuns() error = %q; want %q", err, tc.exact)
				}
				return
			}
			for _, want := range []string{tc.want, "lym config gate", "status: FAILED"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("planTierRuns() error = %q; want it to hold %q", err, want)
				}
			}
		})
	}
}

func TestSkippedInside_LeavesOutATierAListedTierCovers(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	inside := map[string][]impactset.GuardTest{"d": {{Name: "TestCovered", Tier: 0}, {Name: "TestListed", Tier: 1}, {Name: "TestSkipped", Tier: 2}}}
	got := skippedInside(planConfig(), []int{1}, inside)
	want := map[string][]impactset.GuardTest{"d": {{Name: "TestSkipped", Tier: 2}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("skippedInside() = %v; want %v", got, want)
	}
}

func TestTierNumbers(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	plan := []tierRun{
		{number: 1},
		{number: 0},
		{number: 0, vetStep: true},
		{number: 2, guardStep: true},
	}
	if got, want := tierNumbers(plan), []int{1, 0}; !slices.Equal(got, want) {
		t.Errorf("tierNumbers() = %v; want %v, each listed tier once and no vet or guard step", got, want)
	}
}

func TestTrimpathLine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		env       []string
		wantFlags string
	}{
		{name: "a -trimpath field fires", env: []string{"GOFLAGS=-trimpath -p=4"}, wantFlags: "-trimpath -p=4"},
		{name: "a double-dash field fires", env: []string{"GOFLAGS=--trimpath"}, wantFlags: "--trimpath"},
		{name: "an explicit true fires", env: []string{"GOFLAGS=-p=2 -trimpath=true"}, wantFlags: "-p=2 -trimpath=true"},
		{name: "an explicit 1 fires", env: []string{"GOFLAGS=-trimpath=1"}, wantFlags: "-trimpath=1"},
		{name: "an explicit false is silent", env: []string{"GOFLAGS=-trimpath=false"}},
		{name: "a later false overrides an earlier enable", env: []string{"GOFLAGS=-trimpath -trimpath=false"}},
		{name: "a later enable overrides an earlier false", env: []string{"GOFLAGS=-trimpath=false -trimpath"}, wantFlags: "-trimpath=false -trimpath"},
		{name: "a GOFLAGS without it is silent", env: []string{"GOFLAGS=-p=4 -mod=readonly"}},
		{name: "no GOFLAGS is silent", env: []string{"A=1"}},
		{name: "the last GOFLAGS entry wins over an inherited one", env: []string{"GOFLAGS=-trimpath", "GOFLAGS=-p=4"}},
		{name: "a tier GOFLAGS after an inherited one fires", env: []string{"GOFLAGS=-p=4", "GOFLAGS=-trimpath -p=3"}, wantFlags: "-trimpath -p=3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			want := ""
			if tt.wantFlags != "" {
				want = fmt.Sprintf("gate test: tier0 builds with GOFLAGS=%q, and -trimpath makes runtime.Caller report module-relative file paths; a test locates its repository from its working directory or go.mod, never from a runtime.Caller path alone", tt.wantFlags)
			}
			if got := trimpathLine("tier0", tt.env); got != want {
				t.Errorf("trimpathLine(tier0, %q) = %q; want %q", tt.env, got, want)
			}
		})
	}
}

func TestFilterArgument(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	refusal := "gate test: the filter of tier3 cannot be quoted for the shell: " + verifyrun.ErrPercentUnderCmd.Error() +
		"; way forward: fix the tier's filter with \"lym config gate\" from the prime" + roleClause
	tests := []struct {
		name    string
		goos    string
		filter  string
		want    string
		wantErr string
	}{
		{name: "a percent sign is quoted under sh", goos: "linux", filter: "Name!=100%", want: "--filter 'Name!=100%'"},
		{name: "a plain filter is quoted under cmd", goos: "windows", filter: "Category!=Slow", want: `--filter "Category!=Slow"`},
		{name: "a percent sign is refused under cmd", goos: "windows", filter: "Name!=100%", wantErr: refusal},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := filterArgument(tt.goos, 3, gateslot.Tier{Filter: tt.filter}, nil, nil)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("filterArgument() error = %v; want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("filterArgument() = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}
