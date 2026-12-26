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
	"github.com/Knatte18/loomyard/internal/planparser"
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
	for _, row := range langtable.Shipped().Rows() {
		checkOtherLanguagesBeside(t, row.Name)
		checkFarmRunsBeside(t, row.Name)
		checkRedFirstBeside(t, row.Name)
		if len(row.Files.SourceExtensions) == 0 {
			checkSymbolCardKeepsTiersWhole(t, row.Name)
		}
	}
}

// checkRedFirstBeside splits a red-first call of the row named hub beside tiers of every other row.
// It checks that a changed test of each row is that row's alone, and that the row's own tier runs it.
// A file no source extension fits is a test of every row that lists none.
// A row whose red-first kind runs nothing must leave its tests unjudged.
// Such a row must count neither a deleted file nor an inert one.
// Another row's build configuration is no test of a row that lists no source extension.
func checkRedFirstBeside(t *testing.T, hub string) {
	t.Helper()
	cfg, _, _ := hubBesideEveryRow(hub)
	languages := redFirstLanguages(cfg, "rf", cfg.TierNumbers())
	holders := func(languages []redFirstLanguage, changed string) []string {
		var names []string
		for _, language := range languages {
			if language.mayHoldChangedTest([]string{changed}) {
				names = append(names, language.name)
			}
		}
		return names
	}
	var sourceless []string
	for _, language := range languages {
		if len(language.cfg.Language().Files.SourceExtensions) == 0 {
			sourceless = append(sourceless, language.name)
		}
	}
	for _, row := range langtable.Shipped().Rows() {
		changed := changedTestOf(row)
		for _, language := range languages {
			if !language.mayHoldChangedTest([]string{changed}) {
				continue
			}
			ownTier := slices.ContainsFunc(language.tiers, func(number int) bool {
				scoper := cfg.Tiers[tierName(number)].Scoper
				return scoper == language.name || scoper == "" && language.name == hub
			})
			if runs := redFirstKinds[language.cfg.Language().Gate.RedFirst] != nil; !ownTier || runs != (language.unjudged == "") {
				t.Errorf("a red-first call of a %s hub runs the %s tests on tiers %v, unjudged %q; want its own tier, and the tests judged: %t",
					hub, language.name, language.tiers, language.unjudged, runs)
			}
		}
		want := []string{row.Name}
		if len(row.Files.SourceExtensions) == 0 {
			want = sourceless
		}
		if got := holders(languages, changed); !slices.Equal(got, want) {
			t.Errorf("a changed %s in a %s hub may be a test of %q; want %q", changed, hub, got, want)
		}

		if redFirstKinds[row.Gate.RedFirst] == nil {
			// The diff names a file the empty root does not hold.
			deleted := runLanguagesRedFirst(t.Context(), languages, redFirstDiff{root: t.TempDir(), base: "abc", changed: []string{changed}})
			if !reflect.DeepEqual(deleted, redFirstNoTest("abc")) {
				t.Errorf("a red-first call of a %s hub over a deleted %s = %+v; want no test", hub, changed, deleted)
			}
			inert := cfg
			inert.InertPaths = []string{changed}
			if got := holders(redFirstLanguages(inert, "rf", inert.TierNumbers()), changed); len(got) > 0 {
				t.Errorf("an inert %s in a %s hub may be a test of %q; want none", changed, hub, got)
			}
		}

		buildFiles := slices.Clone(row.Files.BuildConfig.BaseNames)
		for _, extension := range row.Files.BuildConfig.Extensions {
			buildFiles = append(buildFiles, "x/x"+extension)
		}
		for _, file := range buildFiles {
			for _, name := range holders(languages, file) {
				if name != row.Name && slices.Contains(sourceless, name) {
					t.Errorf("the %s build file %s in a %s hub may be a test of %s; want it left to its own row", row.Name, file, hub, name)
				}
			}
		}
	}
}

// changedTestOf returns the path of a test file of row, or of a file no row's source extension fits when row lists none.
func changedTestOf(row langtable.Row) string {
	if len(row.Files.SourceExtensions) == 0 {
		return "x/data.unowned"
	}
	dir, prefix, suffix := "x", "", row.Files.SourceExtensions[0]
	patterns := row.Plan.TestFiles
	if len(patterns.DirSuffixes) > 0 {
		dir += patterns.DirSuffixes[0]
	}
	if len(patterns.NamePrefixes) > 0 {
		prefix = patterns.NamePrefixes[0]
	}
	if len(patterns.NameSuffixes) > 0 {
		suffix = patterns.NameSuffixes[0]
	}
	return dir + "/" + prefix + "x" + suffix
}

// checkSymbolCardKeepsTiersWhole derives a --card scope for the row named hub beside tiers of every other row.
// The row named hub lists no source extension.
// It checks that a card on a Go symbol leaves the hub's own tiers whole.
func checkSymbolCardKeepsTiersWhole(t *testing.T, hub string) {
	t.Helper()
	cfg, named, unnamed := hubBesideEveryRow(hub)
	cfg.InertPaths = []string{"*.md"}
	call := scopeCall{
		cfg:     cfg,
		root:    t.TempDir(),
		request: testRequest{tiers: slices.Concat([]int{0}, named, unnamed), stderr: io.Discard},
		plan:    &planparser.Plan{Language: "go"},
		cards: []planparser.Card{{Number: 1, TargetGroups: []planparser.TargetGroup{
			{Type: planparser.CardTypeEdit, Refs: []string{"internal/x#Run"}},
		}}},
		form: scopeCard,
	}
	want := scope{form: scopeCard, whole: true}
	if got, err := scopeKindOf(cfg).derive(t.Context(), call); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("derive(a %s hub, a card on a Go symbol) = %+v, %v; want %+v", hub, got, err, want)
	}
}

// hubBesideEveryRow returns a hub's config whose scoper is the row named hub, and the numbers of its further tiers.
// tier0 is of the hub's own row, and named holds one tier of every other row, which names its scoper and a build.
// unnamed holds one tier per other row with counters, which names no scoper and has that row's counter.
func hubBesideEveryRow(hub string) (cfg gateslot.Config, named, unnamed []int) {
	tierOf := func(row langtable.Row) gateslot.Tier {
		counter := langtable.CounterGoJSON
		if len(row.Gate.Counters) > 0 {
			counter = row.Gate.Counters[0]
		}
		return gateslot.Tier{Command: "run {targets} {args}", Dir: ".", AllTargets: "all", TimeoutMin: 1, Counter: counter.String(), Slots: 1, SharedBuild: true}
	}
	cfg = gateslot.Config{
		Scoper: hub, Languages: langtable.Shipped(), Build: gateslot.BuildStep{Command: "build " + hub},
		Tiers: map[string]gateslot.Tier{},
	}
	cfg.Tiers["tier0"] = tierOf(cfg.Language())
	for _, row := range langtable.Shipped().Rows() {
		if row.Name == hub {
			continue
		}
		number := len(cfg.Tiers)
		tier := tierOf(row)
		if len(row.Gate.Counters) > 0 {
			cfg.Tiers[tierName(number)] = tier
			unnamed = append(unnamed, number)
			number++
		}
		tier.Scoper, tier.Build = row.Name, gateslot.BuildStep{Command: "build " + row.Name, Tier: tierName(number)}
		cfg.Tiers[tierName(number)] = tier
		named = append(named, number)
	}
	return cfg, named, unnamed
}

// checkOtherLanguagesBeside plans calls of a hub whose scoper is the row named hub.
// The hub declares one further tier of every other row.
// It checks that a share narrowed for the hub's own tier, or left empty for its missing code, reaches that tier alone.
// It checks that every other tier runs with its own build.
func checkOtherLanguagesBeside(t *testing.T, hub string) {
	t.Helper()
	cfg, others, _ := hubBesideEveryRow(hub)
	var wantOthers []string
	for _, number := range others {
		wantOthers = append(wantOthers, fmt.Sprintf("tier%d computed dir=. all", number))
	}

	request := testRequest{tiers: append([]int{0}, others...), stderr: io.Discard}
	narrowed := scope{form: scopeComputed, tiers: map[int]tierScope{0: {modules: []moduleTargets{{dir: ".", targets: []string{"one"}}}}}}
	sc := joinShares(scopeComputed, []languageShares{
		{tiers: []int{0}, sc: narrowed, goExtras: cfg.TakesGoExtras(cfg.Tiers["tier0"])},
		{tiers: others, sc: scope{form: scopeComputed, whole: true}},
	})
	for _, planned := range []struct {
		noCode bool
		want   string
	}{{false, "tier0 computed dir=. one share"}, {true, "tier0 computed none"}} {
		sc.noCodeTiers = nil
		if planned.noCode {
			sc.noCodeTiers = []int{0}
		}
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
	if redFirstKinds[cfg.RedFirstMode()] != nil {
		t.Errorf("the red-first kind of the extra row runs the changed tests; want it to leave them unjudged")
	}
	if cfg.GoExtras() {
		t.Errorf("Config{Scoper: extra}.GoExtras() = true; want false")
	}
}
