// langtable_test.go covers the shipped table's rows and the parser's refusals.

package langtable_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestShipped_RowsKeepTheGateFactsOfEachLanguage(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		want langtable.Gate
	}{
		{"go", langtable.Gate{
			Scope: langtable.ScopeGoPackages, RedFirst: langtable.RedFirstGoOverlay, FarmLanguage: "go",
			BuildCache: langtable.BuildCacheGo, Extras: langtable.ExtrasGo,
			Narrowing: &langtable.Narrowing{Extension: ".go", FixtureDir: "testdata"},
			Counters:  []langtable.CounterKind{langtable.CounterGoJSON},
		}},
		{"none", langtable.Gate{Scope: langtable.ScopeWhole, OwnAsDiff: true, RedFirst: langtable.RedFirstNone, FarmLanguage: "go"}},
		{"dotnet", langtable.Gate{
			Scope: langtable.ScopeDotnetProjects, OwnAsDiff: true, TestUnit: "test class",
			RedFirst: langtable.RedFirstDotnetCheckout, RedFirstSharedBuild: true, FarmLanguage: "dotnet",
			Counters: []langtable.CounterKind{langtable.CounterVSTest},
		}},
		{"python", langtable.Gate{
			Scope: langtable.ScopePythonTestFiles, OwnAsDiff: true, TestUnit: "test file", RedFirst: langtable.RedFirstPythonCheckout,
			FarmLanguage: "python", Counters: []langtable.CounterKind{langtable.CounterPytest},
		}},
		{"typescript", langtable.Gate{
			Scope: langtable.ScopeTypeScriptTestFiles, OwnAsDiff: true, TestUnit: "test file", RedFirst: langtable.RedFirstTypeScriptCheckout,
			FarmLanguage: "typescript", Counters: []langtable.CounterKind{langtable.CounterVitest},
		}},
		{"rust", langtable.Gate{
			Scope: langtable.ScopeRustCrates, OwnAsDiff: true, RedFirst: langtable.RedFirstNone, FarmLanguage: "rust",
			Counters: []langtable.CounterKind{langtable.CounterNextest},
		}},
	}
	// A counter no row lists would let a tier of its language pass for one of the hub's own.
	for _, kind := range langtable.CounterKinds() {
		if row, owned := langtable.Shipped().CounterOwner(kind); owned == kind.Declaration().OfNoLanguage {
			t.Errorf("Shipped().CounterOwner(%s) = row %q, %t; want a row exactly for a kind of a language", kind, row.Name, owned)
		}
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			row, ok := langtable.Shipped().Lookup(tt.name)
			if !ok {
				t.Fatalf("Shipped().Lookup(%q) found no row; want one", tt.name)
			}
			if diff := cmp.Diff(tt.want, row.Gate); diff != "" {
				t.Errorf("Shipped().Lookup(%q).Gate mismatch (-want +got):\n%s", tt.name, diff)
			}
		})
	}
}

func TestShipped_FilesFactsFeedTheSitesThatReadEveryRow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	var shellGuard, buildNames, buildExtensions, codeFiles []string
	for _, row := range langtable.Shipped().Rows() {
		if hasSource := len(row.Files.SourceExtensions) > 0; hasSource != (row.TestForms != nil) {
			t.Errorf("shipped row %q has test forms = %t; want %t, since the row names source files = %t", row.Name, row.TestForms != nil, hasSource, hasSource)
		}
		for _, file := range []string{"a.go", "testdata/a.go", "a.cs", "a.fs", "a.py", ".venv/lib/a.py", "a.ts", "a.js", "node_modules/a/a.js", "a.rs", "a.md"} {
			if row.IsCodeFile(file) {
				codeFiles = append(codeFiles, row.Name+" "+file)
			}
		}
		shellGuard = append(shellGuard, row.Files.ShellGuardExtensions...)
		buildNames = append(buildNames, row.Files.BuildConfig.BaseNames...)
		buildExtensions = append(buildExtensions, row.Files.BuildConfig.Extensions...)
	}
	checks := []struct {
		what      string
		got, want []string
	}{
		{"shell guard extensions", shellGuard, []string{".go", ".mod", ".sum", ".cs", ".csproj", ".sln", ".props", ".targets", ".py", ".ts", ".tsx", ".mts", ".cts", ".rs"}},
		{"build config base names", buildNames, []string{
			"go.mod", "go.sum", "go.work", "package.json", "package-lock.json", "tsconfig.json", "Cargo.toml", "Cargo.lock", "rust-toolchain.toml",
		}},
		{"code files", codeFiles, []string{"go a.go", "dotnet a.cs", "dotnet a.fs", "python a.py", "python .venv/lib/a.py", "typescript a.ts", "typescript a.js", "typescript node_modules/a/a.js", "rust a.rs"}},
		{"build config extensions", buildExtensions, []string{".csproj", ".fsproj", ".vbproj", ".sln", ".slnx", ".props", ".targets"}},
		{"source extensions of go-packages", langtable.Shipped().SourceExtensionsOf(langtable.ScopeGoPackages), []string{".go"}},
	}
	for _, check := range checks {
		if diff := cmp.Diff(check.want, check.got); diff != "" {
			t.Errorf("shipped %s mismatch (-want +got):\n%s", check.what, diff)
		}
	}
	if got, want := langtable.Shipped().Names(), []string{"go", "none", "dotnet", "python", "typescript", "rust"}; !cmp.Equal(got, want) {
		t.Errorf("Shipped().Names() = %v; want %v", got, want)
	}
}

func TestShipped_PlanFactsResolveEachPlanLanguage(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type planFacts struct {
		Row           string
		GlyphAlphabet string
		Kind          langtable.PlanKind
		Formatter     langtable.FormatterKind
		ImportRemover langtable.ImportRemoverKind
	}
	tests := []struct {
		language string
		want     planFacts
	}{
		{"", planFacts{"go", "go", langtable.PlanGo, langtable.FormatterGoFormat, langtable.ImportRemoverNone}},
		{"go", planFacts{"go", "go", langtable.PlanGo, langtable.FormatterGoFormat, langtable.ImportRemoverNone}},
		{"none", planFacts{"none", "", langtable.PlanNone, langtable.FormatterNone, langtable.ImportRemoverNone}},
		{"dotnet", planFacts{"dotnet", "csharp", langtable.PlanCSharp, langtable.FormatterDotnetWhitespace, langtable.ImportRemoverDotnetStyle}},
		{"csharp", planFacts{"dotnet", "csharp", langtable.PlanCSharp, langtable.FormatterDotnetWhitespace, langtable.ImportRemoverDotnetStyle}},
		{"python", planFacts{"python", "python", langtable.PlanPython, langtable.FormatterRuffFormat, langtable.ImportRemoverNone}},
		{"typescript", planFacts{"typescript", "typescript", langtable.PlanNone, langtable.FormatterNodePackage, langtable.ImportRemoverNone}},
		{"rust", planFacts{"rust", "rust", langtable.PlanNone, langtable.FormatterRustfmt, langtable.ImportRemoverNone}},
	}
	for _, tt := range tests {
		row, ok := langtable.Shipped().PlanRow(tt.language)
		if !ok {
			t.Errorf("Shipped().PlanRow(%q) found no row; want %q", tt.language, tt.want.Row)
			continue
		}
		got := planFacts{row.Name, row.Plan.GlyphAlphabet, row.Plan.Kind, row.Plan.Formatter, row.Plan.ImportRemover}
		if diff := cmp.Diff(tt.want, got); diff != "" {
			t.Errorf("Shipped().PlanRow(%q) mismatch (-want +got):\n%s", tt.language, diff)
		}
	}
	if row, ok := langtable.Shipped().PlanRow("zig"); ok {
		t.Errorf("Shipped().PlanRow(\"zig\") = %q; want no row", row.Name)
	}
	if got, want := langtable.Shipped().PlanLanguages(), []string{"go", "none", "dotnet", "csharp", "python", "typescript", "rust"}; !cmp.Equal(got, want) {
		t.Errorf("Shipped().PlanLanguages() = %v; want %v", got, want)
	}

	files := []struct {
		name     string
		language string
		path     string
		want     bool
	}{
		{"go test file", "go", "internal/x/foo_test.go", true},
		{"go source file", "go", "internal/x/foo.go", false},
		{"csharp Tests suffix", "dotnet", "src/FooTests.cs", true},
		{"csharp Test suffix", "dotnet", "src/FooTest.cs", true},
		{"csharp file under a Tests directory", "dotnet", "src/BarTests/Baz.cs", true},
		{"csharp source file", "dotnet", "src/Bar/Baz.cs", false},
		{"a non-C# file under a Tests directory", "dotnet", "src/BarTests/data.json", false},
		{"none reads every path as a test file", "none", "src/Bar/Baz.cs", true},
		{"python test_ prefix", "python", "src/app/test_calc.py", true},
		{"python _test suffix", "python", "src/app/calc_test.py", true},
		{"python file under a tests directory", "python", "tests/conftest.py", true},
		{"python source file", "python", "src/app/calc.py", false},
		{"a non-Python file with the test_ prefix", "python", "src/app/test_data.json", false},
		{"typescript .test.ts suffix", "typescript", "src/math.test.ts", true},
		{"typescript .spec.tsx suffix", "typescript", "src/view.spec.tsx", true},
		{"typescript source file", "typescript", "src/math.ts", false},
		{"rust names no pattern, so it reads every path as a test file", "rust", "src/lib.rs", true},
	}
	for _, tt := range files {
		row, _ := langtable.Shipped().PlanRow(tt.language)
		if got := row.IsTestFile(tt.path); got != tt.want {
			t.Errorf("%s: PlanRow(%q).IsTestFile(%q) = %v; want %v", tt.name, tt.language, tt.path, got, tt.want)
		}
	}

	union := []struct {
		path string
		want bool
	}{
		{"internal/x/foo_test.go", true},
		{"src/FooTests.cs", true},
		{"internal/x/foo.go", false},
		{"tests/test_app.py", true},
		{"src/app.py", false},
		{"src/lib.rs", false},
	}
	for _, tt := range union {
		if got := langtable.Shipped().IsAnyTestFile(tt.path); got != tt.want {
			t.Errorf("Shipped().IsAnyTestFile(%q) = %v; want %v", tt.path, got, tt.want)
		}
	}

	inline := []struct {
		language, path, source string
		want                   bool
	}{
		{"rust", "src/lib.rs", "fn f() {}\n\n#[cfg(test)]\nmod tests {}\n", true},
		{"rust", "src/lib.rs", "#[cfg(all(\n    unix,\n    test,\n))]\nmod tests {}\n", true},
		{"rust", "src/tests.rs", "#[test]\nfn adds() {}\n", true},
		{"rust", "src/tests.rs", "#[tokio::test(flavor = \"multi_thread\")]\nasync fn adds() {}\n", true},
		{"rust", "src/tests.rs", "#[cfg_attr(not(target_arch = \"wasm32\"), test)]\nfn adds() {}\n", true},
		{"rust", "src/tests.rs", "#[cfg_attr(unix, rstest)]\nfn adds() {}\n", true},
		{"rust", "src/lib.rs", "#[derive(Debug)]\npub struct Latest;\n#[cfg(unix)]\nfn test() {}\n", false},
		{"rust", "README.md", "#[test]\n", false},
		{"go", "x.go", "// #[test]\n", false},
	}
	for _, tt := range inline {
		row, _ := langtable.Shipped().Lookup(tt.language)
		if got := row.HoldsInlineTests(tt.path, []byte(tt.source)); got != tt.want {
			t.Errorf("Lookup(%q).HoldsInlineTests(%q, %q) = %v; want %v", tt.language, tt.path, tt.source, got, tt.want)
		}
	}
}

func TestShipped_SessionFactsOfEachRow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		row  string
		want langtable.Session
	}{
		{"go", langtable.Session{Skills: []string{"scribe:golang-code", "scribe:golang-testing"}}},
		{"none", langtable.Session{}},
		{"dotnet", langtable.Session{Skills: []string{"scribe:csharp-code", "scribe:csharp-testing"}}},
		{"python", langtable.Session{Skills: []string{"scribe:python-code", "scribe:python-testing"}}},
		{"typescript", langtable.Session{
			Settings: map[string]string{"npm_config_yes": "false", "npm_config_cache": "~/.npm/agent-sessions"},
			Skills:   []string{"scribe:typescript-code", "scribe:typescript-testing"},
		}},
		{"rust", langtable.Session{Skills: []string{"scribe:rust-code", "scribe:rust-testing"}}},
	}
	for _, tt := range tests {
		row, ok := langtable.Shipped().Lookup(tt.row)
		if !ok {
			t.Errorf("Shipped().Lookup(%q) found no row; want one", tt.row)
			continue
		}
		if diff := cmp.Diff(tt.want, row.Session, cmpopts.EquateEmpty()); diff != "" {
			t.Errorf("Shipped().Lookup(%q).Session mismatch (-want +got):\n%s", tt.row, diff)
		}
	}
}

func TestShipped_FarmBlocksOfEachFarmLanguage(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if got, want := langtable.Shipped().FarmLanguages(), []string{"go", "dotnet", "python", "typescript", "rust"}; !cmp.Equal(got, want) {
		t.Errorf("Shipped().FarmLanguages() = %v; want %v", got, want)
	}
	type farmFacts struct {
		Toolchain    langtable.ToolchainKind
		Programs     []string
		Dependencies langtable.DependencyKind
	}
	tests := []struct {
		row  string
		want farmFacts
	}{
		{"go", farmFacts{langtable.ToolchainGoEnv, []string{"go"}, langtable.DependenciesGoSum}},
		{"none", farmFacts{langtable.ToolchainGoEnv, []string{"go"}, langtable.DependenciesGoSum}},
		{"dotnet", farmFacts{langtable.ToolchainDotnetSDK, []string{"dotnet"}, langtable.DependenciesNuGetLock}},
		{"python", farmFacts{langtable.ToolchainUVPython, []string{"python3", "uv"}, langtable.DependenciesUVLock}},
		{"typescript", farmFacts{langtable.ToolchainNodeDist, []string{"node", "npm"}, langtable.DependenciesNPMLock}},
		{"rust", farmFacts{langtable.ToolchainRustup, []string{"rustc", "cargo", "cargo-nextest"}, langtable.DependenciesCargoLock}},
	}
	for _, tt := range tests {
		row, _ := langtable.Shipped().Lookup(tt.row)
		if row.Farm == nil {
			t.Errorf("Shipped().Lookup(%q).Farm = nil; want a farm block", tt.row)
			continue
		}
		got := farmFacts{row.Farm.Toolchain, row.Farm.Programs, row.Farm.Dependencies}
		if diff := cmp.Diff(tt.want, got); diff != "" {
			t.Errorf("Shipped().Lookup(%q).Farm mismatch (-want +got):\n%s", tt.row, diff)
		}
	}
	versions := []struct {
		row     string
		version string
		want    bool
	}{
		{"python", "3.12.7+uv0.13.9", true},
		{"python", "3.14.0rc1+uv0.13.9", true},
		{"python", "3.12.7", false},
		{"python", "uv0.13.9", false},
		{"python", "3.12+uv0.13.9", false},
		{"rust", "1.83.0+nextest0.9.85", true},
		{"rust", "1.84.0-beta.4.2024-12-07+nextest0.9.85", true},
		{"rust", "1.85.0-nightly.2024-12-18+nextest0.9.85", true},
		{"rust", "1.83.0", false},
		{"rust", "1.85.0-nightly+nextest0.9.85", false},
		{"rust", "stable+nextest0.9.85", false},
	}
	for _, tt := range versions {
		farm, _ := langtable.Shipped().FarmOf(tt.row)
		if got := farm.VersionPattern.MatchString(tt.version); got != tt.want {
			t.Errorf("the %s farm block's version pattern takes %q = %t; want %t", tt.row, tt.version, got, tt.want)
		}
	}
}

func TestShipped_MachineBlockOfEachRow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// A row added later must state its programs too.
	for _, row := range langtable.Shipped().Rows() {
		if row.Machine == nil {
			t.Errorf("shipped row %q has no machine block; want one naming the programs a machine needs for it, or an empty list", row.Name)
		}
	}
	type program struct {
		Name, Route, BinDir string
		Probe, ProbeEnv     []string
	}
	tests := []struct {
		row  string
		want []program
	}{
		{"go", []program{{Name: "go", Route: "requires"}}},
		{"none", nil},
		{"dotnet", []program{{Name: "dotnet", Route: "requires"}}},
		{"python", []program{{Name: "uv", Route: "install", BinDir: ".local/bin"}}},
		{"typescript", []program{{Name: "node", Route: "requires"}, {Name: "npm", Route: "requires"}}},
		{"rust", []program{
			{Name: "rustup", Route: "install", BinDir: ".cargo/bin"},
			{Name: "rustfmt", Route: "install", BinDir: ".cargo/bin", Probe: []string{"--version"},
				ProbeEnv: []string{"RUSTUP_AUTO_INSTALL=0"}},
			{Name: "cargo-nextest", Route: "install", BinDir: ".cargo/bin"},
		}},
	}
	for _, tt := range tests {
		row, ok := langtable.Shipped().Lookup(tt.row)
		if !ok {
			t.Errorf("Shipped().Lookup(%q) found no row; want one", tt.row)
			continue
		}
		if row.Machine == nil {
			continue
		}
		var got []program
		for _, entry := range row.Machine.Programs {
			route := "requires"
			switch {
			case entry.Apt != "":
				route = "apt"
			case entry.Install != "":
				route = "install"
			}
			got = append(got, program{Name: entry.Name, Route: route, BinDir: entry.BinDir, Probe: entry.Probe, ProbeEnv: entry.ProbeEnv})
		}
		if diff := cmp.Diff(tt.want, got); diff != "" {
			t.Errorf("Shipped().Lookup(%q).Machine mismatch (-want +got):\n%s", tt.row, diff)
		}
	}
}

// farmRows are two rows the parser takes: one that owns a farm block, after one that names it.
const farmRows = `  - name: user
    files: {source_extensions: [.us]}
    gate: {scope: whole, red_first: none, build_cache: none, extras: none}
    farm_from: owner
  - name: owner
    files: {source_extensions: [.ow]}
    gate: {scope: whole, red_first: none, build_cache: none, extras: none}
    farm:
      toolchain: dotnet-sdk
      programs: [tool, helper]
      version_pattern: '^[0-9]+$'
      program_path: bin/tool
      run_settings:
        - HOME_OF={home}
        - CACHE={root}/c
        - TOOL={toolchain}
        - TMP={temp}/t
        - FIXED=1
      command_option: {option: --quiet, subcommands: [build], except_files: [.bin]}
      dependencies: none
`

func TestParse_AFarmReferenceTakesTheOwnersBlock(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	table, err := langtable.Parse([]byte("languages:\n" + farmRows))
	if err != nil {
		t.Fatalf("Parse() error = %v; want nil", err)
	}
	if got, want := table.FarmLanguages(), []string{"owner"}; !cmp.Equal(got, want) {
		t.Errorf("FarmLanguages() = %v; want %v", got, want)
	}
	if _, ok := table.FarmOf("user"); ok {
		t.Errorf("FarmOf(\"user\") found a block; want none, since the row owns none")
	}
	user, _ := table.Lookup("user")
	if user.Gate.FarmLanguage != "owner" || user.Farm == nil || user.Farm.ProgramPath != "bin/tool" {
		t.Fatalf("Lookup(\"user\") farm language = %q, farm = %+v; want owner's block", user.Gate.FarmLanguage, user.Farm)
	}
	want := []string{"HOME_OF={home}", "CACHE={root}/c", "TOOL={toolchain}", "TMP={temp}/t", "FIXED=1"}
	if diff := cmp.Diff(want, user.Farm.RunSettings); diff != "" {
		t.Errorf("Lookup(\"user\").Farm.RunSettings mismatch (-want +got):\n%s", diff)
	}
	wantOption := langtable.CommandOption{Option: "--quiet", Subcommands: []string{"build"}, ExceptFiles: []string{".bin"}}
	if diff := cmp.Diff(wantOption, user.Farm.CommandOption); diff != "" {
		t.Errorf("Lookup(\"user\").Farm.CommandOption mismatch (-want +got):\n%s", diff)
	}
}

func TestParse_APresetKeepsItsOrderAndRendersEachValueForAConfigSet(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	file := "languages:\n" + validRow + `    preset:
      gate:
        scoper: extra
        tiers.tier0:
          command: "run {targets}"
          # A comment a flow node cannot hold.
          timeout_min: 5
        refuse_raw: [run, other run]
      lenses:
        lens_set: extra
`
	table, err := langtable.Parse([]byte(file))
	if err != nil {
		t.Fatalf("Parse() error = %v; want nil", err)
	}
	want := langtable.Preset{
		{Module: "gate", Settings: []langtable.PresetSetting{
			{Key: "scoper", Value: "extra"},
			{Key: "tiers.tier0", Value: `{command: "run {targets}", timeout_min: 5}`},
			{Key: "refuse_raw", Value: "[run, other run]"},
		}},
		{Module: "lenses", Settings: []langtable.PresetSetting{{Key: "lens_set", Value: "extra"}}},
	}
	if diff := cmp.Diff(want, table.Rows()[0].Preset); diff != "" {
		t.Errorf("Parse() preset mismatch (-want +got):\n%s", diff)
	}
}

// validRow is one row the parser takes, which each refusal case breaks in one place.
const validRow = `  - name: extra
    files:
      source_extensions: [.ex]
      shell_guard_extensions: [.ex]
    gate:
      scope: whole
      red_first: none
      build_cache: none
      extras: none
`

// machineBlock opens a machine block of one program under validRow.
// Each machine case closes it with the program's fields.
const machineBlock = "    machine:\n      - {name: tool, "

func TestParse_RefusesAMalformedTable(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		file    string
		wantErr string
	}{
		// The parser accepts a row with no machine block.
		{"AWellFormedRowParses", "languages:\n" + validRow, ""},
		{"AnUnknownTopLevelKey", "flavours: []\nlanguages:\n" + validRow, "field flavours not found"},
		{"ARowKeyNamingATestCommand", "languages:\n" + validRow + "      command: go test ./...\n", "field command not found"},
		{"ARowKeyNamingACounter", "languages:\n" + validRow + "      counter: go-json\n", "field counter not found"},
		{"ARowKeyNamingAResultFormat", "languages:\n" + validRow + "      results: junit\n", "field results not found"},
		{"ADuplicateRowName", "languages:\n" + validRow + strings.ReplaceAll(validRow, ".ex", ".ey"), `row "extra" appears twice`},
		{"AnUndeclaredScopeKind", "languages:\n" + strings.Replace(validRow, "scope: whole", "scope: zig-modules", 1), `its scope kind "zig-modules" is no kind lym declares`},
		{"AnUndeclaredRedFirstKind", "languages:\n" + strings.Replace(validRow, "red_first: none", "red_first: overlay", 1), `its red_first kind "overlay"`},
		{"AnUndeclaredBuildCacheKind", "languages:\n" + strings.Replace(validRow, "build_cache: none", "build_cache: cargo", 1), `its build_cache kind "cargo"`},
		{"AnUndeclaredExtrasKind", "languages:\n" + strings.Replace(validRow, "extras: none", "extras: rust", 1), `its extras kind "rust"`},
		{"AnUndeclaredCounterKind", "languages:\n" + validRow + "      counters: [zig-test]\n", `its counters kind "zig-test"`},
		{"ACounterTwoRowsList", "languages:\n" + validRow + "      counters: [vstest]\n" +
			strings.ReplaceAll(strings.Replace(validRow, "name: extra", "name: other", 1), ".ex", ".ey") + "      counters: [vstest]\n",
			`rows "extra" and "other" both list the counter vstest`},
		{"AMissingKind", "languages:\n" + strings.Replace(validRow, "      extras: none\n", "", 1), `its extras kind ""`},
		{"ASharedSourceExtension", "languages:\n" + validRow + strings.Replace(validRow, "name: extra", "name: other", 1), `rows "extra" and "other" both name the source extension .ex`},
		{"AnUppercaseExtension", "languages:\n" + strings.Replace(validRow, "[.ex]\n    gate", "[.EX]\n    gate", 1), `extension ".EX"`},
		{"AnExtensionWithNoDot", "languages:\n" + strings.Replace(validRow, "source_extensions: [.ex]", "source_extensions: [ex]", 1), `extension "ex"`},
		{"AScriptInterpreterWithARegexCharacter", "languages:\n" + strings.Replace(validRow, "[.ex]\n    gate", "[.ex]\n      script_interpreters: [ex+]\n    gate", 1), `script interpreter "ex+"`},
		{"AnUnrowedScriptInterpreterWithARegexCharacter", "unrowed_script_interpreters: [ex+]\nlanguages:\n" + validRow, `unrowed script interpreter "ex+"`},
		{"AnExtensionWithARegexCharacter", "languages:\n" + strings.Replace(validRow, "source_extensions: [.ex]", "source_extensions: [.e+x]", 1), `extension ".e+x"`},
		{"ARowWithNoName", "languages:\n" + strings.Replace(validRow, "name: extra", "name: \"\"", 1), "a row has no name"},
		{"NoRow", "languages: []\n", "no row"},
		{"AFarmReferenceToARowWithoutABlock", "languages:\n" + validRow + "    farm_from: extra\n", `its farm_from names "extra", which is no row with a farm block`},
		{"AFarmReferenceToNoRow", "languages:\n" + validRow + "    farm_from: missing\n", `its farm_from names "missing"`},
		{"AFarmBlockAndAFarmReference", "languages:\n" + strings.Replace(farmRows, "    farm:\n", "    farm_from: user\n    farm:\n", 1), "has a farm block and names the farm_from"},
		{"AnUndeclaredToolchainKind", "languages:\n" + strings.Replace(farmRows, "toolchain: dotnet-sdk", "toolchain: cargo", 1), `its farm toolchain kind "cargo"`},
		{"AnUndeclaredDependencyKind", "languages:\n" + strings.Replace(farmRows, "dependencies: none", "dependencies: gem-lock", 1), `its farm dependencies kind "gem-lock"`},
		{"AFarmBlockWithNoProgram", "languages:\n" + strings.Replace(farmRows, "[tool, helper]", "[]", 1), "want at least one program name"},
		{"AVersionPatternThatDoesNotCompile", "languages:\n" + strings.Replace(farmRows, "'^[0-9]+$'", "'^[0-9+$'", 1), "does not compile"},
		{"AnEmptyVersionPattern", "languages:\n" + strings.Replace(farmRows, "'^[0-9]+$'", "''", 1), "version_pattern is empty"},
		{"AProgramPathOutsideTheDistribution", "languages:\n" + strings.Replace(farmRows, "bin/tool", "../tool", 1), `program_path "../tool"`},
		{"ARunSettingWithNoName", "languages:\n" + strings.Replace(farmRows, "FIXED=1", "=1", 1), `run setting "=1"`},
		{"ACommandOptionForNoSubcommand", "languages:\n" + strings.Replace(farmRows, "subcommands: [build]", "subcommands: []", 1), `the option "--quiet" for the subcommands []`},
		{"AnUnknownPlaceholder", "languages:\n" + strings.Replace(farmRows, "FIXED=1", "FIXED={cache}", 1), "holds the placeholder {cache}"},
		{"ABeforePathThatDoesNotCompile", "languages:\n" + strings.Replace(validRow, "    gate:", "      path_bound_build: {before_path: '('}\n    gate:", 1), `before_path "(" does not compile`},
		{"ALauncherWithARegexCharacter", "languages:\n" + validRow + "    raw_runs: {launchers: [ex run+]}\n", `its raw_runs launcher "ex run+"`},
		{"AHarmlessOptionWithNoDash", "languages:\n" + validRow + "    raw_runs: {harmless_options: [help]}\n", `its raw_runs option "help"`},
		{"AnExampleTargetThatNeedsQuoting", "languages:\n" + validRow + "    raw_runs: {example_target: it's/x}\n", `its raw_runs example_target "it's/x"`},
		{"ASessionSettingWithNoName", "languages:\n" + validRow + "    session: {settings: [=false]}\n", `its session setting "=false"; want NAME=value`},
		{"ASessionSettingWithNoValue", "languages:\n" + validRow + "    session: {settings: [npm_config_yes]}\n", `its session setting "npm_config_yes"`},
		{"ASessionSettingNamedTwice", "languages:\n" + validRow + "    session: {settings: [A=1, A=2]}\n", "its session settings name A twice"},
		{"TwoYAMLDocuments", "languages:\n" + validRow + "---\nlanguages:\n" + validRow, "more than one YAML document"},
		{"AnUndeclaredPlanKind", "languages:\n" + validRow + "    plan: {kind: rust}\n", `its plan kind "rust"`},
		{"AnUndeclaredFormatterKind", "languages:\n" + validRow + "    plan: {formatter: clang-format}\n", `its formatter kind "clang-format"`},
		{"AnUndeclaredImportRemoverKind", "languages:\n" + validRow + "    plan: {import_remover: goimports}\n", `its import_remover kind "goimports"`},
		{"AGlyphAlphabetTwoRowsShare", "languages:\n" + validRow + "    plan: {glyph_alphabet: ex}\n" +
			strings.ReplaceAll(strings.Replace(validRow, "name: extra", "name: other", 1), ".ex", ".ey") + "    plan: {glyph_alphabet: ex}\n",
			`rows "extra" and "other" both name the glyph alphabet "ex"`},
		{"AGlyphAlphabetNamedAsAnotherRow", "languages:\n" + validRow + "    plan: {glyph_alphabet: other}\n" +
			strings.ReplaceAll(strings.Replace(validRow, "name: extra", "name: other", 1), ".ex", ".ey"),
			`its glyph alphabet "other" is another row's name`},
		{"ATestDeclarationWithNoNameGroup", "languages:\n" + validRow + "    test_forms: {declaration: 'def test'}\n", `its test_forms declaration "def test" has no group name`},
		{"ASkipPatternThatDoesNotCompile", "languages:\n" + validRow + "    test_forms: {declaration: 'def (?P<name>test)', skips: ['(']}\n", `its test_forms skips pattern "(" does not compile`},
		{"APresetThatIsNoMapping", "languages:\n" + validRow + "    preset: [gate]\n", "its preset is no mapping"},
		{"APresetModuleWithNoKey", "languages:\n" + validRow + "    preset: {gate: {}}\n", "its preset module gate holds no mapping of keys"},
		{"APresetModuleNamedTwice", "languages:\n" + validRow + "    preset:\n      gate: {a: 1}\n      gate: {b: 2}\n", "its preset names the module gate twice"},
		{"APresetKeyNamedTwice", "languages:\n" + validRow + "    preset:\n      gate:\n        a: 1\n        a: 2\n", "its preset names the key gate.a twice"},
		{"APresetKeyWithNoValue", "languages:\n" + validRow + "    preset:\n      gate:\n        a:\n", "its preset key gate.a holds no value"},
		{"APresetScalarInQuotes", "languages:\n" + validRow + "    preset:\n      gate:\n        a: \"null\"\n", "its preset key gate.a holds a quoted scalar"},
		{"AMachineProgramWithBothRoutes", "languages:\n" + validRow + machineBlock + "docs: d, apt: tool, install: get, bin_dir: bin}\n",
			`its machine program "tool" names both an apt package and an install command`},
		{"AMachineProgramWithNoDocs", "languages:\n" + validRow + machineBlock + "apt: tool}\n", `its machine program "tool" has no docs`},
		{"AnInstallCommandWithNoBinDir", "languages:\n" + validRow + machineBlock + "docs: d, install: get}\n",
			`its machine program "tool" has an install command but no bin_dir`},
		{"AMachineProgramWithNoRouteAndNoRequires", "languages:\n" + validRow + machineBlock + "docs: d}\n",
			`its machine program "tool" names no apt package, no install command and no requires`},
		{"AnAptValueThatIsNoDebianPackageName", "languages:\n" + validRow + machineBlock + "docs: d, apt: Tool_1}\n",
			`its machine program "tool" names the apt package "Tool_1", which is no Debian package name`},
		{"AProbeEnvEntryThatIsNoAssignment", "languages:\n" + validRow + machineBlock + "docs: d, apt: tool, probe_env: [QUIET]}\n",
			`its machine program "tool" has the probe_env entry "QUIET"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			table, err := langtable.Parse([]byte(tt.file))
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("Parse() error = %v; want nil", err)
				}
				want := langtable.Row{Name: "extra", Files: langtable.Files{SourceExtensions: []string{".ex"}, ShellGuardExtensions: []string{".ex"}}}
				if diff := cmp.Diff(want, table.Rows()[0], cmpopts.EquateEmpty()); diff != "" {
					t.Errorf("Parse() row mismatch (-want +got):\n%s", diff)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Parse() error = %v; want one containing %q", err, tt.wantErr)
			}
		})
	}
}
