// scopekind_test.go covers the gate's kind registries and a language row the gate learns from a table it is handed.
// It covers each shipped row as the hub's own beside a tier of every other one.
// That covers planning, scope derivation and farm runs.
// It also covers the words the vitest and nextest counter kinds open an invocation's {args} with.

package gatecli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestKindRegistries_CoverEveryDeclaredKind(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, kind := range langtable.CounterKinds() {
		if _, ok := counterKinds[kind]; !ok {
			t.Errorf("counterKinds holds no entry for the counter kind %s; want one per declared kind", kind)
		}
	}
	for _, kind := range langtable.ScopeKinds() {
		if _, ok := scopeKinds[kind]; !ok {
			t.Errorf("scopeKinds holds no entry for the scope kind %s; want one per declared kind", kind)
		}
	}
	for _, kind := range langtable.RedFirstKinds() {
		if _, ok := redFirstKinds[kind]; !ok {
			t.Errorf("redFirstKinds holds no entry for the red-first kind %s; want one per declared kind", kind)
		}
	}
	for _, row := range langtable.Shipped().Names() {
		checkOtherLanguagesBeside(t, row)
		checkFarmRunsBeside(t, row)
	}
}

// hubBesideEveryRow returns a hub's config and the numbers of its tiers of other rows.
// Its scoper is the row named hub, and it declares a tier0 of its own and one further tier of every other row.
func hubBesideEveryRow(hub string) (gateslot.Config, []int) {
	own := gateslot.Tier{Command: "run {targets} {args}", Dir: ".", AllTargets: "all", TimeoutMin: 1, Counter: "go-json", Slots: 1, SharedBuild: true}
	cfg := gateslot.Config{
		Scoper: hub, Languages: langtable.Shipped(), Build: gateslot.BuildStep{Command: "build " + hub},
		Tiers: map[string]gateslot.Tier{"tier0": own},
	}
	var others []int
	for _, name := range langtable.Shipped().Names() {
		if name == hub {
			continue
		}
		number := len(others) + 1
		other := own
		other.Scoper, other.Build = name, gateslot.BuildStep{Command: "build " + name, Tier: tierName(number)}
		cfg.Tiers[tierName(number)] = other
		others = append(others, number)
	}
	return cfg, others
}

// checkOtherLanguagesBeside plans calls of a hub whose scoper is the row named hub.
// The hub declares one further tier of every other row.
// It checks that a narrowed scope reaches the hub's own tier alone.
// It checks that every other tier runs whole with its own build.
func checkOtherLanguagesBeside(t *testing.T, hub string) {
	t.Helper()
	cfg, others := hubBesideEveryRow(hub)
	var wantOthers []string
	for _, number := range others {
		wantOthers = append(wantOthers, fmt.Sprintf("tier%d computed dir=. all", number))
	}

	request := testRequest{tiers: others, stderr: io.Discard}
	whole := scope{form: scopeComputed, whole: true}
	if got, err := computeScope(t.Context(), cfg, nil, t.TempDir(), request, nil); err != nil || !reflect.DeepEqual(got, whole) {
		t.Errorf("computeScope(a %s hub's tiers of every other row) = %+v, %v; want %+v", hub, got, err, whole)
	}

	request.tiers = append([]int{0}, others...)
	narrowed := scope{form: scopeComputed, tiers: map[int]tierScope{0: {modules: []moduleTargets{{dir: ".", targets: []string{"one"}}}}}}
	sc := withOtherLanguageTiers(t.Context(), scopeCall{cfg: cfg, request: request, form: scopeComputed}, narrowed)
	for _, planned := range []struct {
		noCode bool
		want   string
	}{{false, "tier0 computed dir=. one share"}, {true, "tier0 computed none"}} {
		sc.noCode = planned.noCode
		runs, err := planTierRuns(cfg, request, sc)
		if err != nil {
			t.Fatalf("planTierRuns(scoper %s) error = %v; want nil", hub, err)
		}
		exe := &execution{cfg: cfg, callID: "call", builds: map[gateslot.BuildID]buildOutcome{cfg.Build.ID(): {name: "build", failureLog: "/log", exit: 1}}}
		var got []string
		farmKeys := map[string]bool{}
		for _, run := range runs {
			got = append(got, describe(run))
			farmKeys[exe.farmBuildKey(cfg.BuildOf(run.tier))] = true
			if blocked := exe.buildPlan(run).Blocked; blocked != (run.number == 0) {
				t.Errorf("a failed build of a %s hub blocks %s: %t; want it to block the tiers of that build alone", hub, tierName(run.number), blocked)
			}
		}
		if want := append([]string{planned.want}, wantOthers...); !slices.Equal(got, want) {
			t.Errorf("planTierRuns(scoper %s, no code of it %t) = %q; want %q", hub, planned.noCode, got, want)
		}
		if len(farmKeys) != len(runs) {
			t.Errorf("the farm keeps the builds of a %s hub under %d keys; want one per build, %d", hub, len(farmKeys), len(runs))
		}
	}
}

func TestStartInvocationResults_OpensTheArgsWithTheKindsWords(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const file = "/results/gate.xml"
	tests := []struct {
		name  string
		tier  gateslot.Tier
		share bool
		want  []string
	}{
		{
			"AWholeVitestInvocationAsksForItsJUnitFileBesideTheConsole", gateslot.Tier{Counter: counterVitest, Results: resultsJUnit}, false,
			[]string{"--reporter=default", "--reporter=junit", "--outputFile.junit=" + file, "-run", "X"},
		},
		{
			"AVitestShareAlsoPassesWithNoTest", gateslot.Tier{Counter: counterVitest, Results: resultsJUnit}, true,
			[]string{"--reporter=default", "--reporter=junit", "--outputFile.junit=" + file, "--passWithNoTests", "-run", "X"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			counter, err := newCounter(tt.tier.Counter, io.Discard)
			if err != nil {
				t.Fatalf("newCounter(%q) error = %v; want nil", tt.tier.Counter, err)
			}
			run := tierRun{tier: tt.tier, args: []string{"-run", "X"}, junitFile: file}
			results, got := startInvocationResults(run, counter, tt.share)
			results.discard()
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("startInvocationResults(%s, share %t) args = %q; want %q", tt.tier.Counter, tt.share, got, tt.want)
			}
		})
	}

	t.Run("ANextestInvocationWritesTheToolConfigFileItsWordsName", func(t *testing.T) {
		t.Parallel()
		tier := gateslot.Tier{Counter: counterNextest, Results: resultsJUnit}
		counter, err := newCounter(tier.Counter, io.Discard)
		if err != nil {
			t.Fatalf("newCounter(%q) error = %v; want nil", tier.Counter, err)
		}
		dir := t.TempDir()
		junit := filepath.Join(dir, "gate.xml")
		run := tierRun{tier: tier, args: []string{"-E", "test(x)"}, junitFile: junit}
		results, got := startInvocationResults(run, counter, false)
		results.discard()
		config := filepath.Join(dir, "nextest-tool.toml")
		if want := []string{"--tool-config-file=lym:" + config, "--profile=lym-gate", "-E", "test(x)"}; !reflect.DeepEqual(got, want) {
			t.Errorf("startInvocationResults(nextest) args = %q; want %q", got, want)
		}
		data, err := os.ReadFile(config)
		if err != nil {
			t.Fatalf("read the tool config file: %v", err)
		}
		if want := "[profile.lym-gate.junit]\npath = '" + junit + "'\n"; string(data) != want {
			t.Errorf("tool config file = %q; want %q", data, want)
		}
	})
}

func TestLanguageRow_AnExtraRowRunsAsItSays(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	table, err := langtable.Parse([]byte(`languages:
  - name: extra
    files:
      source_extensions: [.ex]
    gate:
      scope: whole
      red_first: none
      build_cache: none
      extras: none
`))
	if err != nil {
		t.Fatalf("langtable.Parse() error = %v; want nil", err)
	}
	cfg := gateslot.Config{Scoper: "extra", Languages: table}
	got, err := computeScope(t.Context(), cfg, nil, t.TempDir(), testRequest{stderr: io.Discard}, nil)
	if err != nil {
		t.Fatalf("computeScope() error = %v; want nil", err)
	}
	if want := (scope{form: scopeComputed, whole: true}); !reflect.DeepEqual(got, want) {
		t.Errorf("computeScope() = %+v; want %+v", got, want)
	}
	if redFirstKinds[cfg.RedFirstMode()].run != nil {
		t.Errorf("the red-first kind of the extra row runs the changed tests; want it to leave them unjudged")
	}
	if cfg.GoExtras() {
		t.Errorf("Config{Scoper: extra}.GoExtras() = true; want false")
	}
}
