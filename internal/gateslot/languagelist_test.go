// languagelist_test.go covers the list of the hub's languages: that its order decides nothing,
// and that a gate.yaml with a retired main language keeps its tiers' languages and builds.

package gateslot

import (
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

func TestLoadConfig_LanguageOrderDecidesNothing(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	entries := []string{"go: {build: {command: build-go, timeout_min: 1}}", "dotnet: {build: {command: build-dotnet, timeout_min: 2}}", "python: {}"}
	const tiers = `tiers:
  tier0: {command: "x {args}", scoper: python, timeout_min: 5, counter: pytest, results: junit}
  tier1: {command: "x {args}", scoper: go, shared_build: true, timeout_min: 5, counter: go-json}
  tier2: {command: "x {args}", scoper: dotnet, shared_build: true, timeout_min: 5, counter: vstest}
`
	load := func(order ...int) Config {
		listed := make([]string, len(order))
		for i, at := range order {
			listed[i] = entries[at]
		}
		cfg, err := LoadConfig(configengine.Dirs{Board: seedGateConfig(t, baseKeys+"languages: {"+strings.Join(listed, ", ")+"}\n"+tiers)})
		if err != nil {
			t.Fatalf("LoadConfig(languages %q) = %v; want nil", listed, err)
		}
		return cfg
	}

	first := load(0, 1, 2)
	if got, want := first.HubLanguages(), []string{"go", "dotnet", "python"}; !slices.Equal(got, want) {
		t.Errorf("HubLanguages() = %q; want %q", got, want)
	}
	for _, order := range [][]int{{0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
		other := load(order...)
		if diff := cmp.Diff(first, other, equateEmpty); diff != "" {
			t.Errorf("LoadConfig() in the order %v differs (-first +other):\n%s", order, diff)
		}
		if got, want := other.HubLanguages(), first.HubLanguages(); !slices.Equal(got, want) {
			t.Errorf("HubLanguages() in the order %v = %q; want %q", order, got, want)
		}
		if got, want := other.TiersValue(), first.TiersValue(); got != want {
			t.Errorf("TiersValue() in the order %v = %q; want %q", order, got, want)
		}
		if got, want := other.ExtrasView().Scoper, "go"; got != want {
			t.Errorf("ExtrasView() in the order %v is of %q; want %q", order, got, want)
		}
	}
}

func TestListLanguages(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const build = "build: {command: b, timeout_min: 1}\n"
	tests := []struct {
		name     string
		contents string
		// wantListed are the languages the rewritten file lists.
		wantListed []string
		// wantTiers holds each tier's language and build command, in the form `<language> <command>`, by its key.
		wantTiers map[string]string
		// wantKept are texts the written file must still hold.
		wantKept []string
	}{
		{
			"OneLanguageKeepsItsBuild",
			"# above scoper\nscoper: go # beside scoper\n# above build\nbuild: {command: b, timeout_min: 1} # beside build\n" +
				"tiers:\n  tier0: {command: x, timeout_min: 5, counter: go-json}\n  tier1: {command: x, timeout_min: 5, counter: vstest}\n",
			[]string{"go"}, map[string]string{"tier0": "go b", "tier1": "go b"},
			[]string{"# above scoper", "# beside scoper", "# above build", "# beside build"},
		},
		{
			"AnAliasedBuildAndScoperOutliveTheirAnchors",
			"scoper: &l go\nbuild: &b {command: b, timeout_min: 1}\ntiers:\n  tier0: {command: x, build: *b, timeout_min: 5, counter: go-json}\n" +
				"  tier1: {command: x, scoper: *l, timeout_min: 5, counter: go-json}\n",
			[]string{"go"}, map[string]string{"tier0": "go b", "tier1": "go b"}, nil,
		},
		{
			"ATieThroughAnUnnamedTierReachesTheNamedOne",
			"scoper: go\ntiers:\n  tier0: {command: x, scoper: dotnet, timeout_min: 5, counter: vstest}\n" +
				"  tier1: {command: x, timeout_min: 5, counter: vstest}\n  tier2: {command: x, timeout_min: 5, counter: vstest, covers: [0, 1]}\n",
			[]string{"dotnet", "go"}, map[string]string{"tier0": "dotnet ", "tier1": "dotnet ", "tier2": "dotnet "}, nil,
		},
		{
			"ATierOfAnotherLanguageMakesTheOthersNameTheirs",
			"scoper: go\n" + build + "tiers:\n  tier0: {command: x, timeout_min: 5, counter: go-json}\n" +
				"  tier1: {command: x, scoper: dotnet, build: {command: own, timeout_min: 1}, timeout_min: 5, counter: vstest}\n",
			[]string{"dotnet", "go"}, map[string]string{"tier0": "go b", "tier1": "dotnet own"}, nil,
		},
		{
			"ATierOfAnotherLanguageWithNoBuildKeepsTheOneItRan",
			"scoper: go\n" + build + "tiers:\n  tier0: {command: x, timeout_min: 5, counter: go-json}\n  tier1: {command: x, scoper: dotnet, timeout_min: 5, counter: vstest}\n",
			[]string{"dotnet", "go"}, map[string]string{"tier0": "go b", "tier1": "dotnet b"}, nil,
		},
		{
			"ATierCountingAnotherLanguagesTestsStaysWhole",
			"scoper: go\ntiers:\n  tier0: {command: x, timeout_min: 5, counter: go-json}\n  tier1: {command: x, scoper: dotnet, timeout_min: 5, counter: vstest}\n" +
				"  tier2: {command: \"x {args}\", timeout_min: 5, counter: pytest, results: junit}\n",
			[]string{"dotnet", "go", "none"}, map[string]string{"tier0": "go ", "tier1": "dotnet ", "tier2": "none "}, nil,
		},
		{
			"ATierNamesALanguageBesideNoMainOne",
			"tiers:\n  tier0: {command: x, timeout_min: 5, counter: vstest}\n  tier1: {command: x, scoper: dotnet, timeout_min: 5, counter: vstest}\n",
			[]string{"dotnet", "none"}, map[string]string{"tier0": "none ", "tier1": "dotnet "}, nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dirs := configengine.Dirs{Board: seedGateConfig(t, baseKeys+tt.contents)}
			check := func(when string) {
				t.Helper()
				cfg, err := LoadConfig(dirs)
				if err != nil {
					t.Fatalf("LoadConfig() %s = %v; want nil", when, err)
				}
				got := map[string]string{}
				for key, tier := range cfg.Tiers {
					got[key] = cfg.LanguageOf(tier).Name + " " + cfg.BuildOf(tier).Command
				}
				if !maps.Equal(got, tt.wantTiers) {
					t.Errorf("tiers %s = %q; want %q", when, got, tt.wantTiers)
				}
				if got := slices.Sorted(slices.Values(cfg.HubLanguages())); !slices.Equal(got, tt.wantListed) {
					t.Errorf("HubLanguages() %s = %q; want %q", when, got, tt.wantListed)
				}
			}
			check("before the rewrite")
			if _, lines, err := ListLanguages([]byte(baseKeys + tt.contents)); err != nil || len(lines) == 0 {
				t.Errorf("ListLanguages() = %q, %v; want one line per change", lines, err)
			}

			// A set of any key writes the file in its new shape.
			if _, err := configengine.Set(dirs, ConfigSpec(), configengine.LayerDefault, []yamlengine.KV{{Key: "slots", Value: "3"}}); err != nil {
				t.Fatalf("Set(slots) = %v; want nil", err)
			}
			written, err := os.ReadFile(configengine.ConfigFile(dirs.Board, "gate"))
			if err != nil {
				t.Fatal(err)
			}
			if again, lines, err := ListLanguages(written); err != nil || len(lines) != 0 || string(again) != string(written) || !strings.Contains(string(written), "\nlanguages:") {
				t.Errorf("ListLanguages(the file after a set) = %q, %q, %v; want the file %q unchanged, with its languages listed", again, lines, err, written)
			}
			check("after the rewrite")
			for _, kept := range tt.wantKept {
				if !strings.Contains(string(written), kept) {
					t.Errorf("the written file %q; want it to hold %q", written, kept)
				}
			}
		})
	}
}
