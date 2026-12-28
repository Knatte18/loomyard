// layers_test.go contains table-driven tests for the layer operations:
// Merge, Strip, SetSparse, Prune, DropTemplateEqualNames, LeafPaths and AnnotateLeaves.

package yamlengine

import (
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMerge(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name         string
		lower, upper string
		openMaps     []string
		wholeEntries bool
		want         string
		wantErr      bool
	}{
		{name: "mapping merges key by key", lower: "a:\n    x: 1\n    y: 2\nb: 3\n", upper: "a:\n    y: 9\n    z: 4\nc: 5\n", want: "a:\n    x: 1\n    y: 9\n    z: 4\nb: 3\nc: 5\n"},
		{name: "scalar and list replace whole", lower: "l: [a, b, c]\ns: 1\nkeep: k\n", upper: "l: [x]\ns: 2\n", want: "l: [x]\ns: 2\nkeep: k\n"},
		{name: "open map is carried whole", lower: "labels:\n    a: x\n    b: y\n", upper: "labels:\n    c: z\n", openMaps: []string{"labels"}, want: "labels:\n    c: z\n"},
		{name: "whole entry is carried whole", lower: "m:\n    a: 1\n    b: 2\n", upper: "m:\n    a: 9\n", wholeEntries: true, want: "m:\n    a: 9\n"},
		{name: "comments and order come from lower", lower: "# head\na: 1 # note\n", upper: "b: 2\na: 3\n", want: "# head\na: 3 # note\nb: 2\n"},
		{name: "empty upper yields lower", lower: "a: 1\n", upper: "", want: "a: 1\n"},
		{name: "comment-only upper yields lower", lower: "a: 1\n", upper: "# nothing\n", want: "a: 1\n"},
		{name: "empty lower yields upper", lower: "", upper: "a: 1\n", want: "a: 1\n"},
		{name: "both empty yields empty", lower: "", upper: "# c\n", want: ""},
		{name: "empty flow mapping takes the new keys", lower: "a: {}\n", upper: "a:\n    x: 1\n", want: "a:\n    x: 1\n"},
		{name: "non-mapping root is an error", lower: "a: 1\n", upper: "- x\n", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := Merge([]byte(tc.lower), []byte(tc.upper), tc.openMaps, tc.wholeEntries)
			if (err != nil) != tc.wantErr {
				t.Fatalf("Merge error = %v, wantErr %v", err, tc.wantErr)
			}
			if string(got) != tc.want {
				t.Errorf("Merge = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestStrip(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name         string
		lower, upper string
		openMaps     []string
		wholeEntries bool
		want         string
		wantRemoved  []string
	}{
		{name: "equal scalar removed", lower: "a: 1\nb: 2\n", upper: "a: 1\nb: 3\n", want: "b: 3\n", wantRemoved: []string{"a"}},
		{name: "same marker removed", lower: "p: ${env:X}\n", upper: "p: ${env:X}\n", want: "", wantRemoved: []string{"p"}},
		{name: "marker over literal kept", lower: "p: /tmp\n", upper: "p: ${env:X}\n", want: "p: ${env:X}\n", wantRemoved: []string{}},
		{name: "literal over marker kept", lower: "p: ${env:X}\n", upper: "p: /tmp\n", want: "p: /tmp\n", wantRemoved: []string{}},
		{name: "same text with another tag kept", lower: "p: 1\n", upper: "p: \"1\"\n", want: "p: \"1\"\n", wantRemoved: []string{}},
		{name: "equal list removed and shorter list kept", lower: "a: [x, y]\nb: [x, y]\n", upper: "a: [x, y]\nb: [x]\n", want: "b: [x]\n", wantRemoved: []string{"a"}},
		{name: "open map equal except one entry is kept whole", lower: "labels:\n    a: x\n    b: y\n", upper: "labels:\n    a: x\n    b: z\n", openMaps: []string{"labels"}, want: "labels:\n    a: x\n    b: z\n", wantRemoved: []string{}},
		{name: "equal open map removed", lower: "labels:\n    a: x\n", upper: "labels:\n    a: x\n", openMaps: []string{"labels"}, want: "", wantRemoved: []string{"labels"}},
		{name: "empty mapping equal to an empty lower removed", lower: "vars: {}\nk: 2\n", upper: "vars: {}\n", want: "", wantRemoved: []string{"vars"}},
		{name: "emptied nested mapping removed", lower: "a:\n    b:\n        c: 1\nk: 2\n", upper: "a:\n    b:\n        c: 1\nk: 3\n", want: "k: 3\n", wantRemoved: []string{"a.b.c"}},
		{name: "partly equal mapping keeps the rest", lower: "a:\n    x: 1\n    y: 2\n", upper: "a:\n    x: 1\n    y: 9\n", want: "a:\n    y: 9\n", wantRemoved: []string{"a.x"}},
		{name: "all stripped yields empty", lower: "a: 1\nb:\n    c: 2\n", upper: "b:\n    c: 2\na: 1\n", want: "", wantRemoved: []string{"a", "b.c"}},
		{name: "whole entry compared whole", lower: "m:\n    a: 1\n    b: 2\n", upper: "m:\n    a: 1\n", wholeEntries: true, want: "m:\n    a: 1\n", wantRemoved: []string{}},
		{name: "equal whole entry removed", lower: "m:\n    a: 1\n", upper: "m:\n    a: 1\n", wholeEntries: true, want: "", wantRemoved: []string{"m"}},
		{name: "empty lower removes nothing", lower: "", upper: "a: 1\n", want: "a: 1\n", wantRemoved: []string{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, removed, err := Strip([]byte(tc.lower), []byte(tc.upper), tc.openMaps, tc.wholeEntries)
			if err != nil {
				t.Fatalf("Strip: %v", err)
			}
			if string(got) != tc.want {
				t.Errorf("Strip = %q, want %q", got, tc.want)
			}
			if !slices.Equal(removed, tc.wantRemoved) {
				t.Errorf("removed = %v, want %v", removed, tc.wantRemoved)
			}
		})
	}
}

const sparseTemplate = "name: tmpl\nport: 80\nsquash: false\nnested:\n    deep: 1\nlabels: {}\nlist: [a]\nplan_max_bounces: ~\nrounds: \"\"\nnames:\n    a: default a\nlists:\n    l: [x]\nprofiles:\n    plain:\n        kind: identity\n    costed:\n        kind: cost\n        budget: 200\ntiers: {}\nbuild: {}\nspec:\n    vars: {}\npages:\n    - name: a\n      tiles: [{panel: x}]\n"

func TestSetSparse(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	openMaps := []string{"build", "labels", "pages", "rounds", "spec.vars", "tiers"}
	perNameMaps := []string{"lists", "names", "profiles"}
	tests := []struct {
		name        string
		existing    string
		pairs       []KV
		want        string
		wantUnknown []string
		wantErr     bool
		wantErrText []string
		wantInts    map[string]*int
	}{
		{name: "an integer set on a null template leaf takes the int tag", pairs: []KV{{Key: "plan_max_bounces", Value: "2"}}, want: "plan_max_bounces: 2\n", wantInts: map[string]*int{"plan_max_bounces": intPointer(2)}},
		{name: "a spelled null set over an integer takes the null tag", existing: "plan_max_bounces: 2\n", pairs: []KV{{Key: "plan_max_bounces", Value: "~"}}, want: "plan_max_bounces: ~\n", wantInts: map[string]*int{"plan_max_bounces": nil}},
		{name: "a spelled null set on an int template leaf takes the null tag", pairs: []KV{{Key: "port", Value: "null"}}, want: "port: null\n"},
		{name: "set into empty bytes writes only that key", pairs: []KV{{Key: "name", Value: "x"}}, want: "name: x\n"},
		{name: "set into a comment-only file", existing: "# c\n", pairs: []KV{{Key: "name", Value: "x"}}, want: "name: x\n"},
		{name: "set beside an existing key", existing: "port: 90\n", pairs: []KV{{Key: "name", Value: "x"}}, want: "port: 90\nname: x\n"},
		{name: "set replaces an existing value", existing: "name: old\n", pairs: []KV{{Key: "name", Value: "x"}}, want: "name: x\n"},
		{name: "set creates the intermediate mapping", pairs: []KV{{Key: "nested.deep", Value: "5"}}, want: "nested:\n    deep: 5\n"},
		{name: "int tag is kept from the template", pairs: []KV{{Key: "port", Value: "81"}}, want: "port: 81\n"},
		{name: "string tag quotes a number-like value", pairs: []KV{{Key: "name", Value: "81"}}, want: "name: \"81\"\n"},
		{name: "text set on a boolean template leaf is written as text", pairs: []KV{{Key: "squash", Value: "unattended"}}, want: "squash: unattended\n"},
		{name: "a YAML 1.1 boolean spelling set on a boolean template leaf keeps the bool tag", pairs: []KV{{Key: "squash", Value: "yes"}}, want: "squash: !!bool yes\n"},
		{name: "text set on an int template leaf is written as text", pairs: []KV{{Key: "port", Value: "abc"}}, want: "port: abc\n"},
		{name: "open-map entry", pairs: []KV{{Key: "labels.bug", Value: "desc"}}, want: "labels:\n    bug: desc\n"},
		{name: "open-map entry beside another", existing: "labels:\n    a: x\n", pairs: []KV{{Key: "labels.bug", Value: "desc"}}, want: "labels:\n    a: x\n    bug: desc\n"},
		{name: "open-map flow mapping entry keeps its scalar tags", pairs: []KV{{Key: "labels.t0", Value: "{timeout_min: 60, counter: go-json}"}}, want: "labels:\n    t0:\n        timeout_min: 60\n        counter: go-json\n"},
		{name: "open-map unterminated flow mapping is refused", pairs: []KV{{Key: "labels.t0", Value: "{a: 1"}}, wantErr: true, wantErrText: []string{"labels.t0", "double-quote"}},
		{name: "open-map entry set to a flow list", pairs: []KV{{Key: "labels.push", Value: "[0, 1, 2]"}}, want: "labels:\n    push: [0, 1, 2]\n"},
		{name: "a dotted rest under an unshaped open map is one entry name", pairs: []KV{{Key: "labels.a.b", Value: "v"}}, want: "labels:\n    a.b: v\n"},
		{name: "open-map flow mapping refuses text after its closing brace", pairs: []KV{{Key: "labels.t0", Value: "{a: 1} x"}}, wantErr: true, wantErrText: []string{"labels.t0", "double-quote"}},
		{name: "list value", pairs: []KV{{Key: "list", Value: "[x, y]"}}, want: "list: [x, y]\n"},
		{name: "empty list value", pairs: []KV{{Key: "list", Value: "[]"}}, want: "list: []\n"},
		{name: "unknown key is reported and nothing written", pairs: []KV{{Key: "name", Value: "x"}, {Key: "nope", Value: "1"}}, wantUnknown: []string{"nope"}},
		{name: "list key refuses a scalar", pairs: []KV{{Key: "list", Value: "foo"}}, wantErr: true},
		{name: "open map holding a list is refused", existing: "labels: [a]\n", pairs: []KV{{Key: "labels.bug", Value: "desc"}}, wantErr: true},
		{name: "scalar-or-list key takes a quoted flow list", pairs: []KV{{Key: "rounds", Value: `["opus[medium]", "sonnet[high]"]`}}, want: "rounds: [\"opus[medium]\", \"sonnet[high]\"]\n"},
		{name: "scalar-or-list key holding a list takes a scalar", existing: "rounds: [a, b]\n", pairs: []KV{{Key: "rounds", Value: "opus[high]"}}, want: "rounds: opus[high]\n"},
		{name: "scalar-or-list key refuses unquoted bracketed entries", existing: "rounds: a\n", pairs: []KV{{Key: "rounds", Value: "[opus[medium], sonnet[high]]"}}, wantErr: true},
		{name: "scalar-or-list key takes the empty list", pairs: []KV{{Key: "rounds", Value: "[]"}}, want: "rounds: []\n"},
		{name: "scalar-or-list key refuses a nested list", pairs: []KV{{Key: "rounds", Value: "[[a], b]"}}, wantErr: true},
		{name: "scalar-or-list key refuses text after the closing bracket", pairs: []KV{{Key: "rounds", Value: `["a"] trailing`}}, wantErr: true},
		{name: "an entry of a list open map nests under the key the template nests under", pairs: []KV{{Key: "pages", Value: "[{name: b, tiles: [{panel: y}]}]"}}, want: "pages: [{name: b, tiles: [{panel: y}]}]\n"},
		{name: "an entry of a list open map nests under no other key", pairs: []KV{{Key: "pages", Value: "[{name: [b]}]"}}, wantErr: true},
		{name: "mapping open map holding a list refuses a scalar", existing: "labels: [a]\n", pairs: []KV{{Key: "labels", Value: "x"}}, wantErr: true},
		{name: "new per-name scalar name is written alone", pairs: []KV{{Key: "names.x", Value: "[prose]"}}, want: "names:\n    x: '[prose]'\n"},
		{name: "new per-name list name is written alone", existing: "name: x\n", pairs: []KV{{Key: "lists.m", Value: "[a, b]"}}, want: "name: x\nlists:\n    m: [a, b]\n"},
		{name: "per-name entry beside another", existing: "names:\n    a: mine\n", pairs: []KV{{Key: "names.x", Value: "prose"}}, want: "names:\n    a: mine\n    x: prose\n"},
		{name: "per-name list entry refuses a plain value", pairs: []KV{{Key: "lists.m", Value: "plain"}}, wantErr: true},
		{name: "per-name map holding a list is refused", existing: "names: [a]\n", pairs: []KV{{Key: "names.x", Value: "prose"}}, wantErr: true, wantErrText: []string{"names", "sequence", "rewrite names as a map of name to value"}},
		{name: "a per-name map itself and a deeper key under it are unknown", pairs: []KV{{Key: "names.x.y", Value: "v"}, {Key: "lists", Value: "[a]"}}, wantUnknown: []string{"lists", "names.x.y"}},
		{name: "one key of a per-name mapping entry the template holds is written alone", pairs: []KV{{Key: "profiles.costed.budget", Value: "300"}}, want: "profiles:\n    costed:\n        budget: 300\n"},
		{name: "one key of a per-name mapping entry the template lacks takes the template entry's tag", existing: "profiles:\n    wide:\n        kind: cost\n", pairs: []KV{{Key: "profiles.wide.budget", Value: "250"}, {Key: "profiles.plain.budget", Value: "9"}}, want: "profiles:\n    wide:\n        kind: cost\n        budget: 250\n    plain:\n        budget: 9\n"},
		{name: "per-name mapping entry is written whole from a flow mapping", pairs: []KV{{Key: "profiles.wide", Value: "{kind: identity}"}}, want: "profiles:\n    wide:\n        kind: identity\n"},
		{name: "per-name mapping entry refuses a plain value", pairs: []KV{{Key: "profiles.wide", Value: "identity"}}, wantErr: true, wantErrText: []string{"profiles.wide", "flow mapping"}},
		{name: "per-name mapping entry key under a scalar entry is refused", existing: "profiles:\n    costed: x\n", pairs: []KV{{Key: "profiles.costed.budget", Value: "300"}}, wantErr: true, wantErrText: []string{"profiles.costed"}},
		{name: "per-name mapping entry key into a per-name map that holds a list is refused", existing: "profiles: [a]\n", pairs: []KV{{Key: "profiles.costed.budget", Value: "300"}}, wantErr: true, wantErrText: []string{"profiles", "sequence"}},
		{name: "per-name mapping entry key no template entry holds is unknown", pairs: []KV{{Key: "profiles.wide.nope", Value: "1"}}, wantUnknown: []string{"profiles.wide.nope"}},
		{name: "a key inside a shaped open-map entry is written with the mappings on the way", pairs: []KV{{Key: "tiers.t0.env.NAME", Value: "0"}, {Key: "tiers.t0.timeout_min", Value: "30"}}, want: "tiers:\n    t0:\n        env:\n            NAME: \"0\"\n        timeout_min: 30\n"},
		{name: "a key inside a shaped flow entry keeps the entry's keys", existing: "tiers:\n    t0: {command: x}\n", pairs: []KV{{Key: "tiers.t0.env.NAME", Value: "a"}}, want: "tiers:\n    t0: {command: x, env: {NAME: a}}\n"},
		{name: "a whole shaped open-map entry is written from a flow mapping", pairs: []KV{{Key: "tiers.t0", Value: "{command: x}"}}, want: "tiers:\n    t0:\n        command: x\n"},
		{name: "a key a shaped open-map entry lacks is refused naming it", pairs: []KV{{Key: "tiers.t0.nope", Value: "1"}}, wantErr: true, wantErrText: []string{"tiers.t0.nope", "tiers.t0 holds no key nope"}},
		{name: "a shaped open map of fixed keys writes each value in the form its field takes", pairs: []KV{{Key: "build.timeout_min", Value: "5"}, {Key: "build.command", Value: "42"}, {Key: "build.slots", Value: "all"}, {Key: "build.covers", Value: "[0, 1]"}, {Key: "build.plain", Value: "7"}, {Key: "build.retries", Value: "3"}}, want: "build:\n    timeout_min: 5\n    command: \"42\"\n    slots: all\n    covers: [0, 1]\n    plain: \"7\"\n    retries: 3\n"},
		{name: "a plain value for a whole shaped open-map entry is a string", pairs: []KV{{Key: "tiers.t0", Value: "5"}}, want: "tiers:\n    t0: \"5\"\n"},
		{name: "an unexported field of a shaped open-map entry is refused", pairs: []KV{{Key: "tiers.t0.secret", Value: "1"}}, wantErr: true, wantErrText: []string{"tiers.t0 holds no key secret"}},
		{name: "a field a shaped open-map entry tags out is refused", pairs: []KV{{Key: "tiers.t0.hidden", Value: "1"}}, wantErr: true, wantErrText: []string{"tiers.t0 holds no key hidden"}},
		{name: "a key below a single value of a shaped open-map entry is refused", pairs: []KV{{Key: "tiers.t0.command.x", Value: "1"}}, wantErr: true, wantErrText: []string{"tiers.t0.command holds one value"}},
		{name: "an empty segment in a shaped open-map key is refused", pairs: []KV{{Key: "tiers.t0..command", Value: "1"}}, wantErr: true, wantErrText: []string{"tiers.t0..command", "empty segment"}},
		{name: "a key inside a shaped open-map entry that holds a scalar is refused", existing: "tiers:\n    t0: x\n", pairs: []KV{{Key: "tiers.t0.command", Value: "y"}}, wantErr: true, wantErrText: []string{"tiers.t0 holds a scalar", "rewrite it as a map to set tiers.t0.command"}},
		{name: "a whole open map set over an empty one keeps its line comment", existing: "labels: {} # note\n", pairs: []KV{{Key: "labels", Value: "{bug: desc}"}}, want: "labels: # note\n    bug: desc\n"},
		{name: "a whole open map is replaced from a flow mapping", existing: "labels:\n    a: x\n", pairs: []KV{{Key: "labels", Value: "{bug: desc}"}}, want: "labels:\n    bug: desc\n"},
		{name: "a whole open map is emptied by an empty flow mapping", existing: "labels:\n    a: x\n", pairs: []KV{{Key: "labels", Value: "{}"}}, want: "labels: {}\n"},
		{name: "a whole shaped open map is written with its scalar tags", pairs: []KV{{Key: "tiers", Value: `{t0: {command: "go test", timeout_min: 30}}`}}, want: "tiers:\n    t0: {command: \"go test\", timeout_min: 30}\n"},
		{name: "a whole shaped open map holding a key its shape lacks is refused naming it", pairs: []KV{{Key: "tiers", Value: "{t0: {nope: 1}}"}}, wantErr: true, wantErrText: []string{"tiers.t0.nope", "tiers.t0 holds no key nope"}},
		{name: "a whole open map refuses a value that is no flow mapping", pairs: []KV{{Key: "labels", Value: "[a]"}}, wantErr: true, wantErrText: []string{"labels", "flow mapping", "labels.<key>"}},
		{name: "a whole shaped open map refuses a mapping under a text field", pairs: []KV{{Key: "tiers", Value: "{t0: {command: {a: b}}}"}}, wantErr: true, wantErrText: []string{"tiers.t0.command", "one string"}},
		{name: "a whole dotted open map creates the missing parent mapping", existing: "name: x\n", pairs: []KV{{Key: "spec.vars", Value: "{k: v}"}}, want: "name: x\nspec:\n    vars:\n        k: v\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := SetSparse([]byte(sparseTemplate), []byte(tc.existing), tc.pairs, perNameMaps, shapedOpenMaps, openMaps...)
			if (err != nil) != tc.wantErr {
				t.Fatalf("SetSparse error = %v, wantErr %v", err, tc.wantErr)
			}
			if tc.wantErr {
				for _, want := range tc.wantErrText {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("SetSparse error = %q, want it to contain %q", err, want)
					}
				}
				return
			}
			if !slices.Equal(got.Unknown, tc.wantUnknown) {
				t.Fatalf("Unknown = %v, want %v", got.Unknown, tc.wantUnknown)
			}
			for _, key := range []string{"labels", "labels.<name>", "list", "name", "nested.deep", "port", "profiles.<name>.budget"} {
				if !slices.Contains(got.Known, key) {
					t.Errorf("Known = %v, lacks %q", got.Known, key)
				}
			}
			// rounds is both a scalar leaf and a declared open map;
			// Known must still list it once.
			roundsListed := 0
			for _, key := range got.Known {
				if key == "rounds" {
					roundsListed++
				}
			}
			if roundsListed != 1 {
				t.Errorf("Known = %v, lists rounds %d times; want once", got.Known, roundsListed)
			}
			if tc.wantUnknown != nil {
				if got.Merged != nil {
					t.Errorf("Merged = %q, want nil with unknown keys", got.Merged)
				}
				return
			}
			if string(got.Merged) != tc.want {
				t.Errorf("Merged = %q, want %q", got.Merged, tc.want)
			}
			assertDecodesAsInts(t, got.Merged, tc.wantInts)
		})
	}
}

func TestPrune(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const template = "name: tmpl\nnested:\n    deep: 1\nlabels: {}\nlist: [a]\nnames:\n    a: default a\n"
	tests := []struct {
		name        string
		existing    string
		want        string
		wantRemoved []string
		wantKept    []string
	}{
		{name: "retired key removed", existing: "name: x\nold: 1\n", want: "name: x\n", wantRemoved: []string{"old"}},
		{name: "open-map entry kept", existing: "labels:\n    anything: q\n", want: "labels:\n    anything: q\n", wantRemoved: []string{}},
		{name: "no template key added", existing: "name: x\n", want: "name: x\n", wantRemoved: []string{}},
		{name: "unknown nested key removed", existing: "nested:\n    deep: 2\n    gone: 3\n", want: "nested:\n    deep: 2\n", wantRemoved: []string{"nested.gone"}},
		{name: "retired mapping removed unit by unit", existing: "name: x\nold:\n    a: 1\n    b: 2\n", want: "name: x\n", wantRemoved: []string{"old.a", "old.b"}},
		{name: "emptied parent removed with its key", existing: "nested:\n    gone: 1\n", want: "", wantRemoved: []string{"nested.gone"}},
		{name: "list kept", existing: "list: [x, y, z]\n", want: "list: [x, y, z]\n", wantRemoved: []string{}},
		{name: "empty existing stays empty", existing: "", want: "", wantRemoved: []string{}},
		{name: "per-name name the template lacks stays and is reported kept", existing: "names:\n    z: mine\n    a: tuned\n", want: "names:\n    z: mine\n    a: tuned\n", wantRemoved: []string{}, wantKept: []string{"names.z"}},
		{name: "per-name name kept beside a removed key", existing: "old: 1\nnames:\n    z: mine\n", want: "names:\n    z: mine\n", wantRemoved: []string{"old"}, wantKept: []string{"names.z"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, removed, kept, err := Prune([]byte(template), []byte(tc.existing), []string{"names"}, "labels")
			if err != nil {
				t.Fatalf("Prune: %v", err)
			}
			if string(got) != tc.want {
				t.Errorf("Prune = %q, want %q", got, tc.want)
			}
			if !slices.Equal(removed, tc.wantRemoved) {
				t.Errorf("removed = %v, want %v", removed, tc.wantRemoved)
			}
			if !slices.Equal(kept, tc.wantKept) {
				t.Errorf("kept = %v, want %v", kept, tc.wantKept)
			}
		})
	}
}

func TestDropTemplateEqualNames(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const template = "name: tmpl\nnames:\n    a: default a\n    b: default b\n"
	tests := []struct {
		name        string
		existing    string
		want        string
		wantDropped []string
	}{
		{name: "template-equal name dropped and reported", existing: "names:\n    a: default a\n    z: mine\n", want: "names:\n    z: mine\n", wantDropped: []string{"names.a"}},
		{name: "same value in another quoting style dropped", existing: "names:\n    a: \"default a\"\n    z: mine\n", want: "names:\n    z: mine\n", wantDropped: []string{"names.a"}},
		{name: "differing name kept", existing: "names:\n    a: tuned a\n    b: default b\n", want: "names:\n    a: tuned a\n", wantDropped: []string{"names.b"}},
		{name: "name only the file holds kept", existing: "other: 1\nnames:\n    z: mine\n", want: "other: 1\nnames:\n    z: mine\n", wantDropped: []string{}},
		{name: "emptied map stays as an empty mapping", existing: "other: 1\nnames:\n    b: default b\n    a: default a\n", want: "other: 1\nnames: {}\n", wantDropped: []string{"names.a", "names.b"}},
		{name: "emptied map under a key carrying a line comment stays valid YAML", existing: "names: # mine\n    a: default a\n", want: "names: {} # mine\n", wantDropped: []string{"names.a"}},
		{name: "nothing to drop returns the file byte for byte", existing: "# head\nother:   1\nnames:\n    a: tuned   # note\n", want: "# head\nother:   1\nnames:\n    a: tuned   # note\n", wantDropped: []string{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, dropped, err := DropTemplateEqualNames([]byte(template), []byte(tc.existing), []string{"names"})
			if err != nil {
				t.Fatalf("DropTemplateEqualNames: %v", err)
			}
			if string(got) != tc.want {
				t.Errorf("DropTemplateEqualNames = %q, want %q", got, tc.want)
			}
			if !slices.Equal(dropped, tc.wantDropped) {
				t.Errorf("dropped = %v, want %v", dropped, tc.wantDropped)
			}
		})
	}
}

func TestLeafPaths(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const doc = "z: 1\nb:\n    d: [x]\n    c: 2\nlabels:\n    k: v\ne: {}\n"
	tests := []struct {
		name         string
		doc          string
		openMaps     []string
		wholeEntries bool
		want         []string
	}{
		{name: "descends every mapping", doc: doc, want: []string{"b.c", "b.d", "e", "labels.k", "z"}},
		{name: "open map is one unit", doc: doc, openMaps: []string{"labels"}, want: []string{"b.c", "b.d", "e", "labels", "z"}},
		{name: "whole entries are top-level units", doc: doc, openMaps: []string{"labels"}, wholeEntries: true, want: []string{"b", "e", "labels", "z"}},
		{name: "empty document has no units", doc: "# c\n", want: []string{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := LeafPaths([]byte(tc.doc), tc.openMaps, tc.wholeEntries)
			if err != nil {
				t.Fatalf("LeafPaths: %v", err)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("LeafPaths = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAnnotateLeaves(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name         string
		doc          string
		notes        map[string]string
		openMaps     []string
		wholeEntries bool
		want         string
	}{
		{name: "scalar and list units", doc: "a: 1\nb:\n    c: 2\n    d: [x]\n", notes: map[string]string{"a": "note a", "b.c": "note c", "b.d": "note d"}, want: "a: 1 # note a\nb:\n    c: 2 # note c\n    d: [x] # note d\n"},
		{name: "missing path ignored", doc: "a: 1\n", notes: map[string]string{"zz": "x"}, want: "a: 1\n"},
		{name: "non-unit mapping path ignored", doc: "b:\n    c: 2\n", notes: map[string]string{"b": "x"}, want: "b:\n    c: 2\n"},
		{name: "open map unit", doc: "labels:\n    k: v\n", notes: map[string]string{"labels": "note"}, openMaps: []string{"labels"}, want: "labels: # note\n    k: v\n"},
		{name: "whole entry unit", doc: "b:\n    c: 2\n", notes: map[string]string{"b": "note"}, wholeEntries: true, want: "b: # note\n    c: 2\n"},
		{name: "leading hash kept", doc: "a: 1\n", notes: map[string]string{"a": "# as is"}, want: "a: 1 # as is\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := AnnotateLeaves([]byte(tc.doc), tc.notes, tc.openMaps, tc.wholeEntries)
			if err != nil {
				t.Fatalf("AnnotateLeaves: %v", err)
			}
			if string(got) != tc.want {
				t.Errorf("AnnotateLeaves = %q, want %q", got, tc.want)
			}
		})
	}
}
