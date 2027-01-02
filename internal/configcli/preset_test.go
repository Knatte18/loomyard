// preset_test.go covers lym config preset and its refusals.
// Each shipped preset is written into a new hub's config and into a hub of every other row.

package configcli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hardenshed"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/languageconfig"
	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestApplyPreset(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		language string
		// noHub runs the verb in a worktree that belongs to no hub.
		noHub       bool
		guard       func(module string) (string, error)
		commitErr   error
		wantCode    int
		wantCommits int
		// wantWritten is the envelope's written list;
		// nil skips the check.
		wantWritten []string
		// wantErr is a substring of the error envelope's error field; empty for a success.
		wantErr string
		// wantBuild and wantTier0 are the hub's build and tier0 commands after a success.
		// An empty wantTier0 skips the config check.
		wantBuild, wantTier0 string
		// wantSkills is the hub's language.skills after a success.
		wantSkills []string
	}{
		{
			name:        "the typescript preset sets the vitest gate, the typescript lenses and the typescript skills",
			language:    "typescript",
			wantCommits: 3,
			wantWritten: []string{"gate", "lenses", "language"},
			wantBuild:   `{ [ -f node_modules/.package-lock.json ] && [ ! package-lock.json -nt node_modules/.package-lock.json ] && [ -z "$(find . -name node_modules -prune -o -name package.json -newer node_modules/.package-lock.json -print)" ]; } || npm ci --ignore-scripts && if npx tsc --showConfig | grep '^    "references": ' >/dev/null; then npx tsc -b --force; else npx tsc --noEmit; fi`,
			wantTier0:   "npx vitest run {targets} {args}",
			wantSkills:  []string{"scribe:typescript-code", "scribe:typescript-testing"},
		},
		{
			name:        "the python preset sets the pytest gate, the python lenses, the python skills, rope and the python guard",
			language:    "python",
			wantCommits: 4,
			wantWritten: []string{"gate", "lenses", "language", "shuttle"},
			wantBuild:   "uv venv --relocatable --allow-existing .venv && uv export --frozen --no-emit-workspace --format requirements-txt --output-file .venv/requirements.txt && uv pip sync --allow-empty-requirements --python .venv/bin/python .venv/requirements.txt",
			wantTier0:   `.venv/bin/python -m pytest {targets} -m "not slow" {args}`,
			wantSkills:  []string{"scribe:python-code", "scribe:python-testing"},
		},
		{
			name:        "the rust preset sets the nextest gate, the rust lenses and the rust skills",
			language:    "rust",
			wantCommits: 3,
			wantWritten: []string{"gate", "lenses", "language"},
			wantBuild:   "cargo test --workspace --locked --no-run",
			wantTier0:   "cargo nextest run --locked --no-fail-fast {targets} {args}",
			wantSkills:  []string{"scribe:rust-code", "scribe:rust-testing"},
		},
		{
			name:        "the go preset sets the go test gate with no build, the go lenses and the go skills",
			language:    "go",
			wantCommits: 3,
			wantWritten: []string{"gate", "lenses", "language"},
			wantTier0:   "go test -json {targets} {args}",
			wantSkills:  []string{"scribe:golang-code", "scribe:golang-testing"},
		},
		{name: "a row with no preset is refused naming the languages that have one", language: "dotnet", wantCode: 1, wantErr: "one of go, python, typescript, rust"},
		{name: "a language the table lacks is refused", language: "zig", wantCode: 1, wantErr: `the language "zig" has no preset`},
		{name: "a worktree of no hub is refused", language: "typescript", noHub: true, wantCode: 1, wantErr: "belongs to no hub"},
		{
			name:     "a write the guard refuses writes nothing",
			language: "typescript",
			guard:    func(string) (string, error) { return "refused: write from the prime", nil },
			wantCode: 1,
			wantErr:  "refused: write from the prime",
		},
		{
			name:     "a guard that refuses a later module writes no earlier one",
			language: "typescript",
			guard: func(module string) (string, error) {
				if module == "language" {
					return "refused: the language config", nil
				}
				return "", nil
			},
			wantCode: 1,
			wantErr:  "refused: the language config",
		},
		{
			name:        "a write left uncommitted stops the preset at its module",
			language:    "typescript",
			commitErr:   errors.New("commit failed"),
			wantCode:    1,
			wantCommits: 1,
			wantWritten: []string{},
			wantErr:     "the typescript preset stopped at the gate config",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newHubFixture(t)
			dirs := dirsOf(fx.layout)
			if tt.noHub {
				dirs = worktreeDirs(fx.worktree)
			}
			dirs.hubWriteGuard = tt.guard
			commit := &fakeHubCommit{err: tt.commitErr}
			var out bytes.Buffer

			code, _ := applyPreset(dirs, &out, langtable.Shipped(), tt.language, commit.commitFunc())

			if code != tt.wantCode {
				t.Errorf("applyPreset(%q) = %d; want %d; output: %q", tt.language, code, tt.wantCode, out.String())
			}
			if commit.calls != tt.wantCommits {
				t.Errorf("hub commit ran %d times; want %d", commit.calls, tt.wantCommits)
			}
			var envelope struct {
				OK      bool     `json:"ok"`
				Error   string   `json:"error"`
				Written []string `json:"written"`
			}
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
				t.Fatalf("output is no JSON envelope: %v; got %q", err, out.String())
			}
			if envelope.OK != (tt.wantErr == "") || !strings.Contains(envelope.Error, tt.wantErr) {
				t.Errorf("envelope ok = %v, error = %q; want ok %v and an error holding %q", envelope.OK, envelope.Error, tt.wantErr == "", tt.wantErr)
			}
			if tt.wantWritten != nil && !slices.Equal(envelope.Written, tt.wantWritten) {
				t.Errorf("envelope written = %v; want %v", envelope.Written, tt.wantWritten)
			}
			if tt.wantTier0 == "" {
				return
			}
			board := configengine.Dirs{Board: fx.board}
			gate, err := gateslot.LoadConfig(board)
			if err != nil {
				t.Fatalf("gateslot.LoadConfig() error = %v; want nil", err)
			}
			if got := gate.Language().Name; got != tt.language {
				t.Errorf("gate row = %q; want %q", got, tt.language)
			}
			if got := gate.Build.Command; got != tt.wantBuild {
				t.Errorf("gate build command = %q; want %q", got, tt.wantBuild)
			}
			if got := gate.Tiers["tier0"].Command; got != tt.wantTier0 {
				t.Errorf("gate tier0 command = %q; want %q", got, tt.wantTier0)
			}
			if got := gate.Gates["weave"].Scope; got != "diff" {
				t.Errorf("gate weave scope = %q; want diff", got)
			}
			lensConfig, err := lenses.Load(board)
			if err != nil {
				t.Fatalf("lenses.Load() error = %v; want nil", err)
			}
			if !slices.Equal(lensConfig.LensSet, []string{tt.language}) {
				t.Errorf("lens set = %q; want %q", lensConfig.LensSet, tt.language)
			}
			languageConfig, err := languageconfig.Load(board)
			if err != nil {
				t.Fatalf("languageconfig.Load() error = %v; want nil", err)
			}
			if !slices.Equal(languageConfig.Skills, tt.wantSkills) {
				t.Errorf("language skills = %v; want %v", languageConfig.Skills, tt.wantSkills)
			}
		})
	}
	// Every hub below is compared with the same new hub of each preset, so each is built once.
	alone := map[string]hubLanguageConfig{}
	for _, language := range presetLanguages(langtable.Shipped()) {
		alone[language] = presetHub{t: t, fx: newHubFixture(t)}.apply(language)
	}
	for _, hub := range langtable.Shipped().Names() {
		checkPresetsBeside(t, hub, alone)
	}
	checkPresetBesideHandSetTiers(t)
	checkPresetBesideUnnamedTier(t)
	checkPresetsAtOnceKeepBoth(t)
}

// checkPresetsAtOnceKeepBoth writes the python preset where the typescript one is about to take the hub's lock.
// The hub must then have both languages, each with its tier and skills.
func checkPresetsAtOnceKeepBoth(t *testing.T) {
	t.Helper()
	h := presetHub{t: t, fx: newHubFixture(t)}
	h.write("gate", "scoper: go\nbuild: {command: first build, timeout_min: 1}\ntiers:\n  tier0: {command: \"first {args}\", timeout_min: 5, counter: go-json}\n")
	locked := (&fakeHubCommit{}).commitFunc()
	started := false
	commit := func(module string, write func() error) error {
		if !started {
			started = true
			h.apply("python")
		}
		return locked(module, write)
	}

	var out bytes.Buffer
	if code, _ := applyPreset(dirsOf(h.fx.layout), &out, langtable.Shipped(), "typescript", commit); code != 0 {
		t.Fatalf("applyPreset(typescript) = %d, output %q; want 0", code, out.String())
	}

	got := h.load()
	var scopers []string
	for _, tier := range got.gate.Tiers {
		scopers = append(scopers, tier.Scoper)
	}
	slices.Sort(scopers)
	if want := []string{"go", "python", "typescript"}; !slices.Equal(scopers, want) {
		t.Errorf("two presets at once left tiers of %q; want one of each of %q", scopers, want)
	}
	if want := []string{"scribe:python-code", "scribe:python-testing", "scribe:typescript-code", "scribe:typescript-testing"}; !slices.Equal(got.skills, want) {
		t.Errorf("two presets at once left the skills %q; want %q", got.skills, want)
	}
}

// checkPresetBesideHandSetTiers adds the python preset to a go hub whose Python tiers are set by hand.
// The manual tier and the one numbered for a billed tier must stay, and the third must be reused.
// A key that runs the lowest tier only through a tier that covers it must then list the reused one.
func checkPresetBesideHandSetTiers(t *testing.T) {
	t.Helper()
	h := presetHub{t: t, fx: newHubFixture(t)}
	goTier := `{command: "first {args}", timeout_min: 5, counter: go-json`
	pythonTier := `{command: "hand {targets} {args}", all_targets: tests, timeout_min: 5, scoper: python, counter: pytest, results: junit`
	h.write("gate", "scoper: go\ntiers:\n  tier0: "+goTier+"}\n  tier1: "+goTier+", covers: [0]}\n"+
		"  tier2: "+pythonTier+", manual: true}\n  tier3: "+pythonTier+", billed: false}\n  tier4: "+pythonTier+"}\n"+
		"gates:\n  finalize: {tiers: [1], scope: all}\n")
	first := h.load()

	got := h.apply("python")

	for _, name := range []string{"tier2", "tier3"} {
		if !reflect.DeepEqual(got.gate.Tiers[name], first.gate.Tiers[name]) {
			t.Errorf("the python preset changed the hand-set %s to %+v; want %+v", name, got.gate.Tiers[name], first.gate.Tiers[name])
		}
	}
	if len(got.gate.Tiers) != len(first.gate.Tiers) || got.gate.Tiers["tier4"].Command == first.gate.Tiers["tier4"].Command {
		t.Errorf("the python preset left the tiers %+v; want tier4 taken over and none added", got.gate.Tiers)
	}
	if finalize := got.gate.Gates[gateslot.FinalizeGateKey].Tiers; !slices.Equal(finalize, []int{1, 4}) {
		t.Errorf("finalize after the python preset runs tiers %v; want [1 4]", finalize)
	}
}

// checkPresetBesideUnnamedTier adds presets to rust hubs with pytest tiers that name no scoper.
// The typescript preset must keep the hub's own list entries and the build such a tier ran, markers unexpanded.
// The python preset must name the tier that covers the one it takes over, which keeps its build too.
func checkPresetBesideUnnamedTier(t *testing.T) {
	t.Helper()
	const tiers = "scoper: rust\ntiers:\n  tier0: {command: \"first {args}\", timeout_min: 5, counter: nextest, results: junit}\n" +
		"  tier1: {command: \"second {args}\", timeout_min: 5, counter: pytest, results: junit"
	const marker = "${env:LYM_PRESET_TEST_UNSET:-fallback}"
	const build = "build: {command: first build, timeout_min: 1, env: {SEEN: \"" + marker + "\", VERSION: 8.0}}\n"
	h := presetHub{t: t, fx: newHubFixture(t)}
	h.write("gate", tiers+", shared_build: true}\n"+build)
	h.write("language", "skills: [first-skill]\n")

	got := h.apply("typescript")

	if !slices.Contains(got.skills, "first-skill") {
		t.Errorf("the typescript preset into a hub with an unnamed pytest tier left the skills %q; want first-skill among them", got.skills)
	}
	if build := got.gate.BuildOf(got.gate.Tiers["tier1"]).Command; build != "first build" {
		t.Errorf("the typescript preset left the unnamed pytest tier the build %q; want the one it ran, %q", build, "first build")
	}
	if version := got.gate.BuildOf(got.gate.Tiers["tier1"]).Env["VERSION"]; version != "8.0" {
		t.Errorf("the typescript preset left the build of the unnamed pytest tier VERSION %q; want 8.0", version)
	}

	written, err := os.ReadFile(configengine.ConfigFile(h.fx.board, "gate"))
	if err != nil {
		t.Fatal(err)
	}
	// One for the hub's own language, and one for the language the unnamed tier is listed under.
	if count := strings.Count(string(written), marker); count != 2 {
		t.Errorf("the gate file holds the env marker %d times; want 2: %s", count, written)
	}

	covering := presetHub{t: t, fx: newHubFixture(t)}
	covering.write("gate", tiers+"}\n  tier2: {command: \"third {args}\", timeout_min: 5, counter: pytest, results: junit, covers: [1]}\n"+build)

	added := covering.apply("python").gate
	if scoper := added.Tiers["tier2"].Scoper; scoper != "python" {
		t.Errorf("the python preset named the tier that covers its own %q; want python", scoper)
	}
	if ran := added.BuildOf(added.Tiers["tier2"]).Command; ran != "first build" {
		t.Errorf("the python preset left the tier that covers its own the build %q; want the one it ran, %q", ran, "first build")
	}
}

// presetHub is a hub fixture whose config presets are written into.
type presetHub struct {
	t  *testing.T
	fx hubFixture
}

// hubLanguageConfig is what a hub's config says of its languages.
type hubLanguageConfig struct {
	gate   gateslot.Config
	lenses []string
	skills []string
}

// write replaces the hub's file of module with contents.
func (h presetHub) write(module, contents string) {
	h.t.Helper()
	if err := os.WriteFile(configengine.ConfigFile(h.fx.board, module), []byte(contents), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

// apply writes the preset of each language into the hub, in order, and returns the config the hub has after the last.
func (h presetHub) apply(languages ...string) hubLanguageConfig {
	h.t.Helper()
	for _, language := range languages {
		var out bytes.Buffer
		if code, _ := applyPreset(dirsOf(h.fx.layout), &out, langtable.Shipped(), language, (&fakeHubCommit{}).commitFunc()); code != 0 {
			h.t.Fatalf("applyPreset(%q) = %d, output %q; want 0", language, code, out.String())
		}
	}
	return h.load()
}

// load returns the hub's config.
func (h presetHub) load() hubLanguageConfig {
	h.t.Helper()
	board := configengine.Dirs{Board: h.fx.board}
	gate, err := gateslot.LoadConfig(board)
	if err != nil {
		h.t.Fatalf("gateslot.LoadConfig() error = %v; want nil", err)
	}
	lensConfig, err := lenses.Load(board)
	if err != nil {
		h.t.Fatalf("lenses.Load() error = %v; want nil", err)
	}
	languageConfig, err := languageconfig.Load(board)
	if err != nil {
		h.t.Fatalf("languageconfig.Load() error = %v; want nil", err)
	}
	return hubLanguageConfig{gate: gate, lenses: lensConfig.LensSet, skills: languageConfig.Skills}
}

// checkPresetsBeside adds every other row's preset to a hub of the row named hub.
// The hub has two tiers and settings of its own, which must stay.
// Each tier of the hub then names the hub's row, which it left out before.
// Each added language must have a tier with the scoper and build of its preset.
// A preset written again, the hub's own row's included, must change no other language's tier and add none.
// newHubs holds, by language, the config of a new hub with that language's preset alone.
func checkPresetsBeside(t *testing.T, hub string, newHubs map[string]hubLanguageConfig) {
	t.Helper()
	h := presetHub{t: t, fx: newHubFixture(t)}
	counter := langtable.CounterGoJSON
	if row, _ := langtable.Shipped().Lookup(hub); len(row.Gate.Counters) > 0 {
		counter = row.Gate.Counters[0]
	}
	tier := `{command: "first {args}", timeout_min: 5, counter: ` + counter.String()
	if results := counter.Declaration().Results; results != langtable.ResultsNone {
		tier += ", results: " + results.String()
	}
	h.write("gate", "scoper: "+hub+"\nbuild: {command: first build, timeout_min: 1}\ninert_paths: [first/*]\nrefuse_raw: [first run]\n"+
		"tiers:\n  tier0: "+tier+"}\n  tier2: "+tier+"}\n")
	h.write("language", "skills: [first-skill]\n")

	first := h.load()
	withPreset := presetLanguages(langtable.Shipped())
	addedLanguages := slices.DeleteFunc(slices.Clone(withPreset), func(language string) bool { return language == hub })
	wantLanguages := slices.DeleteFunc(langtable.Shipped().Names(), func(language string) bool {
		return language != hub && !slices.Contains(addedLanguages, language)
	})
	wantSkills := []string{"first-skill"}
	got := h.apply(addedLanguages...)
	if names := got.gate.HubLanguages(); !slices.Equal(names, wantLanguages) {
		t.Fatalf("a %s hub with every preset added has the languages %q; want %q", hub, names, wantLanguages)
	}
	ofHub := gateslot.Tier{Scoper: hub}
	if build, own := got.gate.BuildOf(ofHub), first.gate.BuildOf(ofHub); own.Command != "first build" || !reflect.DeepEqual(build, own) || !slices.Equal(got.gate.InertPaths, first.gate.InertPaths) {
		t.Errorf("a %s hub with every preset added has the build %+v and inert paths %q; want its own, %+v and %q",
			hub, build, got.gate.InertPaths, own, first.gate.InertPaths)
	}
	for name, own := range first.gate.Tiers {
		own.Scoper = hub
		if !reflect.DeepEqual(got.gate.Tiers[name], own) {
			t.Errorf("a %s hub with every preset added has %s = %+v; want its own, %+v", hub, name, got.gate.Tiers[name], own)
		}
	}
	if live := got.gate.Gates[hardenshed.LiveGateKey].Tiers; !slices.Equal(live, []int{0}) {
		t.Errorf("a %s hub with every preset added runs tiers %v under %s; want tier0 alone", hub, live, hardenshed.LiveGateKey)
	}
	finalize, err := got.gate.TierList(gateslot.FinalizeGateKey)
	if err != nil {
		t.Fatalf("TierList(%s) error = %v; want nil", gateslot.FinalizeGateKey, err)
	}
	var wantLenses []string
	for _, language := range addedLanguages {
		var numbers []int
		for _, number := range got.gate.TierNumbers() {
			if tier, err := got.gate.Tier(number); err == nil && got.gate.LanguageOf(tier).Name == language {
				numbers = append(numbers, number)
			}
		}
		alone := newHubs[language]
		freshNumbers := alone.gate.TierNumbers()
		if len(numbers) != len(freshNumbers) {
			t.Fatalf("a %s hub with the %s preset added has the %s tiers %v; want one per tier of the preset, %v", hub, language, language, numbers, freshNumbers)
		}
		for i, number := range numbers {
			added, err := got.gate.Tier(number)
			if err != nil {
				t.Fatalf("Tier(%d) of a %s hub with the %s preset added: %v; want a tier", number, hub, language, err)
			}
			fresh, err := alone.gate.Tier(freshNumbers[i])
			if err != nil {
				t.Fatalf("Tier(%d) of a new %s hub: %v; want a tier", freshNumbers[i], language, err)
			}
			build := alone.gate.BuildOf(fresh).Command
			if number == gateslot.BilledTier || added.Scoper != language || added.Command != fresh.Command ||
				got.gate.BuildOf(added).Command != build || !slices.Contains(finalize, number) {
				t.Errorf("tier%d of a %s hub = %+v, with %v under %s; want the %s preset's tier with its build %q, under that key too",
					number, hub, added, finalize, gateslot.FinalizeGateKey, language, build)
			}
		}
		wantSkills = append(wantSkills, alone.skills...)
		for _, lens := range alone.lenses {
			if !slices.Contains(wantLenses, lens) {
				wantLenses = append(wantLenses, lens)
			}
		}
		for _, prefix := range alone.gate.RefuseRaw {
			if !slices.Contains(got.gate.RefuseRaw, prefix) {
				t.Errorf("a %s hub with the %s preset added refuses the raw runs %q; want %q among them", hub, language, got.gate.RefuseRaw, prefix)
			}
		}
	}
	if !slices.Equal(got.skills, wantSkills) || !slices.Equal(got.lenses, wantLenses) || !slices.Contains(got.gate.RefuseRaw, "first run") {
		t.Errorf("a %s hub with every preset added has the skills %q, lenses %q and refused raw runs %q; want its own beside each preset's",
			hub, got.skills, got.lenses, got.gate.RefuseRaw)
	}

	if slices.Contains(withPreset, hub) {
		own := h.apply(hub)
		for name, before := range got.gate.Tiers {
			if got.gate.LanguageOf(before).Name != hub && !reflect.DeepEqual(own.gate.Tiers[name], before) {
				t.Errorf("the preset of a %s hub's own row changed %s to %+v; want %+v", hub, name, own.gate.Tiers[name], before)
			}
		}
		if !slices.Equal(own.gate.InertPaths, got.gate.InertPaths) || !reflect.DeepEqual(own.gate.Gates, got.gate.Gates) {
			t.Errorf("the preset of a %s hub's own row leaves the inert paths %q and gate keys %+v; want %q and %+v",
				hub, own.gate.InertPaths, own.gate.Gates, got.gate.InertPaths, got.gate.Gates)
		}
		if len(own.gate.Tiers) != len(got.gate.Tiers) {
			t.Errorf("the preset of a %s hub's own row leaves %d tiers; want %d", hub, len(own.gate.Tiers), len(got.gate.Tiers))
		}
		got = own
	}
	if again := h.apply(addedLanguages...); !reflect.DeepEqual(again, got) {
		t.Errorf("the presets %q written again into a %s hub changed its config to %+v; want %+v", addedLanguages, hub, again, got)
	}
}
