// reinterpret_test.go tests the one-time rewrites of a hub's profiles file over files held as strings.

package runprofile_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestReinterpretArrasBlocks pins the one-time carry of a hub's tapestry values into its arras blocks and default.
// The shipped template comes back unchanged.
// A tuned or operator-added tapestry block yields an arras block without loom.discussion or module motif,
// and the arras default follows the tapestry one or is dropped.
func TestReinterpretArrasBlocks(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		existing string
		// wantArras maps a profile name to its arras block after the rewrite, nil for none.
		wantArras map[string]any
		// wantDefault is defaults.arras after the rewrite, empty for none.
		wantDefault string
		// wantRewrote and wantFlagged hold the opening of each line, in order.
		wantRewrote, wantFlagged []string
		wantKept                 []string
		// wantUnchanged asks for the file back byte for byte.
		wantUnchanged bool
	}{
		{
			name: "a shipped profile's tuned tapestry block carries into its arras block",
			existing: "defaults: {tapestry: solid, arras: solid}\n" +
				"solid:\n  tapestry:\n    loom: {discussion: {max_bounces: 2}, code: {max_bounces: 4}}\n    tapestry: {plan: {max_bounces: 5}}\n" +
				"  arras:\n    loom: {code: {max_bounces: 1}}\n    tapestry: {plan: {max_bounces: 2}}\n",
			wantArras: map[string]any{"solid": map[string]any{
				"loom":     map[string]any{"code": map[string]any{"max_bounces": 4}},
				"tapestry": map[string]any{"plan": map[string]any{"max_bounces": 5}},
			}},
			wantDefault: "solid",
			wantRewrote: []string{"profiles.solid.arras: set to the profile's tapestry block"},
		},
		{
			name: "a tapestry block already holding the motif module derives an arras block without it",
			existing: "defaults: {tapestry: solid, arras: solid}\n" +
				"solid:\n  tapestry:\n    loom: {code: {max_bounces: 4}}\n    motif: {discussion: {max_bounces: 2}}\n    arras: {plan: {max_bounces: 5}}\n" +
				"  arras:\n    loom: {code: {max_bounces: 1}}\n    arras: {plan: {max_bounces: 2}}\n",
			wantArras: map[string]any{"solid": map[string]any{
				"loom":  map[string]any{"code": map[string]any{"max_bounces": 4}},
				"arras": map[string]any{"plan": map[string]any{"max_bounces": 5}},
			}},
			wantDefault: "solid",
			wantRewrote: []string{"profiles.solid.arras: set to the profile's tapestry block"},
		},
		{
			name:        "an operator-added profile gains an arras block and comments stay",
			existing:    "# my profiles\nbroad:\n  tapestry:\n    loom: {discussion: {max_bounces: 1}} # one round\n    drift: {scope: \"off\"}\n",
			wantArras:   map[string]any{"broad": map[string]any{"drift": map[string]any{"scope": "off"}}},
			wantRewrote: []string{"profiles.broad.arras: set to the profile's tapestry block"},
			wantKept:    []string{"# my profiles", "# one round"},
		},
		{
			name: "a changed tapestry default carries into the arras default",
			existing: "defaults: {tapestry: light, arras: solid}\n" +
				"light:\n  tapestry:\n    tapestry: {plan: {max_bounces: 1}}\n  arras:\n    tapestry: {plan: {max_bounces: 1}}\n" +
				"solid:\n  tapestry:\n    tapestry: {plan: {max_bounces: 2}}\n  arras:\n    tapestry: {plan: {max_bounces: 2}}\n",
			wantArras: map[string]any{
				"light": map[string]any{"tapestry": map[string]any{"plan": map[string]any{"max_bounces": 1}}},
				"solid": map[string]any{"tapestry": map[string]any{"plan": map[string]any{"max_bounces": 2}}},
			},
			wantDefault: "light",
			wantRewrote: []string{"profiles.defaults.arras: set to light"},
		},
		{
			name: "an arras default is dropped when tapestry has none",
			existing: "defaults: {darn: docs, arras: solid}\n" +
				"solid:\n  tapestry:\n    tapestry: {plan: {max_bounces: 2}}\n  arras:\n    tapestry: {plan: {max_bounces: 2}}\n" +
				"docs:\n  darn:\n    darn: {writer: opus}\n",
			wantArras: map[string]any{
				"solid": map[string]any{"tapestry": map[string]any{"plan": map[string]any{"max_bounces": 2}}},
				"docs":  nil,
			},
			wantRewrote: []string{"profiles.defaults.arras: dropped"},
		},
		{
			name:     "an aliased profile gains its block in the mapping it aliases",
			existing: "base: &b\n  tapestry:\n    tapestry: {plan: {max_bounces: 1}}\nquick: *b\n",
			wantArras: map[string]any{
				"base":  map[string]any{"tapestry": map[string]any{"plan": map[string]any{"max_bounces": 1}}},
				"quick": map[string]any{"tapestry": map[string]any{"plan": map[string]any{"max_bounces": 1}}},
			},
			wantRewrote: []string{"profiles.base.arras: set", "profiles.quick.arras: set"},
		},
		{
			name: "a profile supplied through a merge key is flagged and the default naming it dropped",
			existing: "defaults: {tapestry: quick, arras: quick}\n" +
				"<<: {quick: {tapestry: {tapestry: {plan: {max_bounces: 1}}}}}\n",
			wantArras:   map[string]any{"quick": nil},
			wantRewrote: []string{"profiles.defaults.arras: dropped"},
			wantFlagged: []string{"profiles.quick.arras: profile quick holds a tapestry block but is supplied through a merge key"},
		},
		{
			name:        "a defaults entry supplied through a merge key is flagged when the default would be set",
			existing:    "<<: {defaults: {tapestry: solid}}\nsolid:\n  tapestry:\n    tapestry: {plan: {max_bounces: 2}}\n",
			wantArras:   map[string]any{"solid": map[string]any{"tapestry": map[string]any{"plan": map[string]any{"max_bounces": 2}}}},
			wantRewrote: []string{"profiles.solid.arras: set"},
			wantFlagged: []string{"profiles.defaults.arras: the default is supplied through a merge key"},
		},
		{
			name:          "a defaults entry supplied through a merge key is flagged when the default would be dropped",
			existing:      "<<: {defaults: {arras: solid}}\nsolid:\n  darn:\n    darn: {writer: opus}\n",
			wantDefault:   "solid",
			wantFlagged:   []string{"profiles.defaults.arras: the default is supplied through a merge key"},
			wantUnchanged: true,
		},
		{
			name:          "a default held as an own key and through a merge key is flagged, not half dropped",
			existing:      "defaults: {<<: {arras: solid}, arras: solid}\nsolid:\n  darn:\n    darn: {writer: opus}\n",
			wantDefault:   "solid",
			wantFlagged:   []string{"profiles.defaults.arras: the default is supplied through a merge key"},
			wantUnchanged: true,
		},
		{
			name:        "an own default beside a merge key supplying other keys is dropped",
			existing:    "defaults: {<<: {darn: docs}, arras: solid}\ndocs:\n  darn:\n    darn: {writer: opus}\n",
			wantRewrote: []string{"profiles.defaults.arras: dropped"},
		},
		{
			name:          "an arras block on a profile holding no tapestry block is left as it is",
			existing:      "solo:\n  arras:\n    tapestry: {plan: {max_bounces: 1}}\n",
			wantArras:     map[string]any{"solo": map[string]any{"tapestry": map[string]any{"plan": map[string]any{"max_bounces": 1}}}},
			wantUnchanged: true,
		},
		{
			name: "an anchored arras block that differs is flagged, so its aliases keep their anchor",
			existing: "solid:\n  tapestry:\n    tapestry: {plan: {max_bounces: 5}}\n  arras: &j\n    tapestry: {plan: {max_bounces: 2}}\n" +
				"wide:\n  tapestry:\n    tapestry: {plan: {max_bounces: 2}}\n  arras: *j\n",
			wantFlagged:   []string{"profiles.solid.arras: profile solid's arras block carries a YAML anchor"},
			wantUnchanged: true,
		},
		{
			name: "an anchored default that would be set is flagged",
			existing: "defaults: {tapestry: light, arras: &d solid, darn: *d}\n" +
				"light:\n  tapestry:\n    tapestry: {plan: {max_bounces: 1}}\n  arras:\n    tapestry: {plan: {max_bounces: 1}}\n",
			wantDefault:   "solid",
			wantFlagged:   []string{"profiles.defaults.arras: the default carries a YAML anchor"},
			wantUnchanged: true,
		},
		{
			name:          "an anchored default that would be dropped is flagged",
			existing:      "defaults: {arras: &d docs, darn: *d}\ndocs:\n  darn:\n    darn: {writer: opus}\n",
			wantDefault:   "docs",
			wantFlagged:   []string{"profiles.defaults.arras: the default carries a YAML anchor"},
			wantUnchanged: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, rewrote, flagged, err := runprofile.ReinterpretArrasBlocks([]byte(tt.existing), nil)
			if err != nil {
				t.Fatalf("ReinterpretArrasBlocks() error = %v; want none", err)
			}
			if !slices.EqualFunc(rewrote, tt.wantRewrote, strings.HasPrefix) {
				t.Errorf("rewrote = %q; want lines opening %q", rewrote, tt.wantRewrote)
			}
			if !slices.EqualFunc(flagged, tt.wantFlagged, strings.HasPrefix) {
				t.Errorf("flagged = %q; want lines opening %q", flagged, tt.wantFlagged)
			}
			var entries map[string]map[string]any
			if err := yaml.Unmarshal(got, &entries); err != nil {
				t.Fatalf("parse the rewritten file: %v\n%s", err, got)
			}
			for profile, want := range tt.wantArras {
				if block := entries[profile]["arras"]; !reflect.DeepEqual(block, want) {
					t.Errorf("%s.arras = %v; want %v\n%s", profile, block, want, got)
				}
			}
			if gotDefault, _ := entries["defaults"]["arras"].(string); gotDefault != tt.wantDefault {
				t.Errorf("defaults.arras = %q; want %q\n%s", gotDefault, tt.wantDefault, got)
			}
			if tt.wantUnchanged && string(got) != tt.existing {
				t.Errorf("output = %q; want the file unchanged", got)
			}
			for _, kept := range tt.wantKept {
				if !strings.Contains(string(got), kept) {
					t.Errorf("output = %q; want it to keep %q", got, kept)
				}
			}
		})
	}
}

// TestReinterpretFlatProfiles pins the one-time carry of profiles in the old flat shape, module name to keys.
// A flat profile the template names takes the template's profile; any other flat profile is flagged and kept.
// A profile of recipe blocks with a block that is no mapping is flagged and kept.
// A profile already holding one block per recipe, and the shipped template, come back unchanged, with no line.
func TestReinterpretFlatProfiles(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	var template map[string]any
	if err := yaml.Unmarshal([]byte(runprofile.ConfigTemplate()), &template); err != nil {
		t.Fatalf("parse the template: %v", err)
	}
	tests := []struct {
		name     string
		existing string
		// wantProfiles maps a profile name to its decoded value after the rewrite.
		wantProfiles map[string]any
		// wantFlagged holds the opening of each line, in order.
		wantFlagged []string
		// wantUnchanged asks for the file back byte for byte.
		wantUnchanged bool
	}{
		{
			name: "a flat profile the template names takes the template's profile",
			existing: "# kept comment\ndocs:\n  darn: {writer: \"sonnet[medium]\", review_max_bounces: 0}\n" +
				"mine:\n  darn:\n    darn: {writer: opus}\n",
			wantProfiles: map[string]any{
				"docs": template["docs"],
				"mine": map[string]any{"darn": map[string]any{"darn": map[string]any{"writer": "opus"}}},
			},
			wantFlagged: []string{"profiles.docs: profile docs held the old flat shape"},
		},
		{
			name:          "a flat profile the template does not name is flagged and kept",
			existing:      "budget:\n  loom: {plan_max_bounces: 2}\n  darn: {review_max_bounces: 1}\n",
			wantFlagged:   []string{"profiles.budget: profile budget holds the old flat shape"},
			wantUnchanged: true,
		},
		{
			name:     "a flat profile the template names, written through an alias, is flagged and kept",
			existing: "base: &b\n  darn: {writer: opus}\nlight: *b\n",
			wantFlagged: []string{
				"profiles.base: profile base holds the old flat shape",
				"profiles.light: profile light holds the old flat shape, module name to keys, so the file does not load, and it is written through",
			},
			wantUnchanged: true,
		},
		{
			name:          "a profile of recipe blocks with one null module block is flagged and kept",
			existing:      "light:\n  darn:\n    darn: {writer: opus}\n  loom:\n    loom:\n",
			wantFlagged:   []string{"profiles.light: profile light holds a recipe block beside a block that is no mapping"},
			wantUnchanged: true,
		},
		{
			name:          "a profile of one block per recipe is kept",
			existing:      "light:\n  darn:\n    darn: {writer: opus}\n",
			wantUnchanged: true,
		},
		{
			name:          "the shipped template is kept",
			existing:      runprofile.ConfigTemplate(),
			wantUnchanged: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, rewrote, flagged, err := runprofile.ReinterpretFlatProfiles([]byte(tt.existing), nil)
			if err != nil || len(rewrote) != 0 {
				t.Fatalf("ReinterpretFlatProfiles() rewrote %q, error %v; want none", rewrote, err)
			}
			if !slices.EqualFunc(flagged, tt.wantFlagged, strings.HasPrefix) {
				t.Errorf("flagged = %q; want lines opening %q", flagged, tt.wantFlagged)
			}
			var entries map[string]any
			if err := yaml.Unmarshal(got, &entries); err != nil {
				t.Fatalf("parse the rewritten file: %v\n%s", err, got)
			}
			for profile, want := range tt.wantProfiles {
				if !reflect.DeepEqual(entries[profile], want) {
					t.Errorf("%s = %v; want %v\n%s", profile, entries[profile], want, got)
				}
			}
			if tt.wantUnchanged && string(got) != tt.existing {
				t.Errorf("output = %q; want the file unchanged", got)
			}
			if !tt.wantUnchanged && !strings.HasPrefix(string(got), "# kept comment\n") {
				t.Errorf("output = %q; want it to keep the file's comment", got)
			}
		})
	}
}

// TestReinterpretArrasDropped pins the drop of the retired arras recipe's blocks and default from a hub's profiles file.
// A tuned retired block and the default naming its profile go, with comments and the other keys kept.
// A current arras block, and a default naming a profile that holds one, stay.
// A file with neither, or with an entry written through an alias or a merge key, comes back as it was.
func TestReinterpretArrasDropped(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		existing string
		// wantFile is the file after the rewrite; empty asks for the file back unchanged.
		wantFile string
		// wantFlagged holds the opening of each line, in order.
		wantFlagged []string
	}{
		{
			name: "a tuned retired arras block and the default naming its profile are dropped",
			existing: "# kept comment\ndefaults:\n  darn: light\n  arras: solid\n" +
				"solid:\n  arras:\n    loom: {split: {max_bounces: 4}}\n  darn:\n    loom: {code: {max_bounces: 2}}\n",
			wantFile: "# kept comment\ndefaults:\n  darn: light\nsolid:\n  darn:\n    loom: {code: {max_bounces: 2}}\n",
			wantFlagged: []string{
				"profiles.solid.arras: dropped",
				"profiles.defaults.arras: solid is dropped",
			},
		},
		{
			name: "a retired block holding a Discussion setting goes, and a default naming a profile with a current block stays",
			existing: "defaults: {arras: solid}\nlight:\n  arras:\n    motif: {discussion: {max_bounces: 1}}\n  darn:\n    darn: {writer: opus}\n" +
				"solid:\n  arras:\n    loom: {code: {max_bounces: 1}}\n    arras: {plan: {max_bounces: 2}}\n",
			wantFile: "defaults: {arras: solid}\nlight:\n  darn:\n    darn: {writer: opus}\n" +
				"solid:\n  arras:\n    loom: {code: {max_bounces: 1}}\n    arras: {plan: {max_bounces: 2}}\n",
			wantFlagged: []string{"profiles.light.arras: dropped"},
		},
		{
			name:     "a file with no arras block or default is unchanged",
			existing: "defaults: {darn: light}\nlight:\n  darn:\n    darn: {writer: opus}\n",
		},
		{
			name:     "a retired arras block written through an alias is flagged and left",
			existing: "base: &b\n  arras: {loom: {split: {}}}\nlight: *b\n",
			wantFlagged: []string{
				"profiles.base.arras: the retired arras recipe's entry does not load",
				"profiles.light.arras: the retired arras recipe's entry does not load",
			},
		},
		{
			name:        "a retired arras block a merge key supplies is flagged and left",
			existing:    "light:\n  <<: {arras: {loom: {split: {}}}}\n  darn:\n    darn: {writer: opus}\n",
			wantFlagged: []string{"profiles.light.arras: the retired arras recipe's entry does not load"},
		},
		{
			name:        "an arras default a merge key also supplies is flagged and left",
			existing:    "defaults: {<<: {arras: docs}, arras: docs}\n",
			wantFlagged: []string{"profiles.defaults.arras: the retired arras recipe's entry does not load"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, rewrote, flagged, err := runprofile.ReinterpretArrasDropped([]byte(tt.existing), nil)
			if err != nil || len(rewrote) != 0 {
				t.Fatalf("ReinterpretArrasDropped() rewrote %q, error %v; want none", rewrote, err)
			}
			if !slices.EqualFunc(flagged, tt.wantFlagged, strings.HasPrefix) {
				t.Errorf("flagged = %q; want lines opening %q", flagged, tt.wantFlagged)
			}
			want := tt.wantFile
			if want == "" {
				want = tt.existing
			}
			if string(got) != want {
				t.Errorf("output = %q; want %q", got, want)
			}
		})
	}
}

// TestReinterpretJacquardRenamed pins the one-time move of a hub's jacquard blocks and default under arras.
// A moved block is laid over the arras block already there, so a value set under jacquard wins and the rest is kept.
// A file with no jacquard entry comes back unchanged, and one written through an alias is flagged and left.
func TestReinterpretJacquardRenamed(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		existing string
		// wantArras maps a profile name to its arras block after the rewrite.
		wantArras map[string]any
		// wantDefault is defaults.arras after the rewrite, empty for none.
		wantDefault string
		// wantRewrote and wantFlagged hold the opening of each line, in order.
		wantRewrote, wantFlagged []string
		wantKept                 []string
		// wantUnchanged asks for the file back byte for byte.
		wantUnchanged bool
	}{
		{
			name: "a tuned jacquard block is laid over the arras block, and the jacquard default replaces the arras one",
			existing: "defaults: {arras: solid, jacquard: light}\n" +
				"light:\n  jacquard:\n    arras: {plan: {max_bounces: 4}}\n" +
				"  arras:\n    loom: {code: {max_bounces: 1}}\n    arras: {plan: {max_bounces: 1, hard_max_bounces: 2}}\n",
			wantArras: map[string]any{"light": map[string]any{
				"loom":  map[string]any{"code": map[string]any{"max_bounces": 1}},
				"arras": map[string]any{"plan": map[string]any{"max_bounces": 4, "hard_max_bounces": 2}},
			}},
			wantDefault: "light",
			wantRewrote: []string{
				"profiles.defaults.jacquard: moved to profiles.defaults.arras",
				"profiles.light.jacquard: moved to profiles.light.arras",
			},
		},
		{
			name:        "a jacquard block on a profile with no arras block moves whole and the file's comments stay",
			existing:    "# my profiles\nsolo:\n  jacquard:\n    loom: {code: {max_bounces: 2}}\n",
			wantArras:   map[string]any{"solo": map[string]any{"loom": map[string]any{"code": map[string]any{"max_bounces": 2}}}},
			wantRewrote: []string{"profiles.solo.jacquard: moved to profiles.solo.arras"},
			wantKept:    []string{"# my profiles"},
		},
		{
			name:          "the shipped template is unchanged",
			existing:      runprofile.ConfigTemplate(),
			wantUnchanged: true,
		},
		{
			name:     "a jacquard block written through an alias is flagged and left",
			existing: "base: &b\n  jacquard: {loom: {}}\nlight: *b\n",
			wantFlagged: []string{
				"profiles.base.jacquard: the jacquard recipe is now arras",
				"profiles.light.jacquard: the jacquard recipe is now arras",
			},
			wantUnchanged: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, rewrote, flagged, err := runprofile.ReinterpretJacquardRenamed([]byte(tt.existing), nil)
			if err != nil {
				t.Fatalf("ReinterpretJacquardRenamed() error = %v; want none", err)
			}
			if !slices.EqualFunc(rewrote, tt.wantRewrote, strings.HasPrefix) {
				t.Errorf("rewrote = %q; want lines opening %q", rewrote, tt.wantRewrote)
			}
			if !slices.EqualFunc(flagged, tt.wantFlagged, strings.HasPrefix) {
				t.Errorf("flagged = %q; want lines opening %q", flagged, tt.wantFlagged)
			}
			if tt.wantUnchanged {
				if string(got) != tt.existing {
					t.Errorf("output = %q; want the file unchanged", got)
				}
				return
			}
			var entries map[string]map[string]any
			if err := yaml.Unmarshal(got, &entries); err != nil {
				t.Fatalf("parse the rewritten file: %v\n%s", err, got)
			}
			for profile, want := range tt.wantArras {
				if block := entries[profile]["arras"]; !reflect.DeepEqual(block, want) {
					t.Errorf("%s.arras = %v; want %v\n%s", profile, block, want, got)
				}
			}
			for name, entry := range entries {
				if _, held := entry["jacquard"]; held {
					t.Errorf("%s still holds a jacquard entry\n%s", name, got)
				}
			}
			if gotDefault, _ := entries["defaults"]["arras"].(string); gotDefault != tt.wantDefault {
				t.Errorf("defaults.arras = %q; want %q\n%s", gotDefault, tt.wantDefault, got)
			}
			for _, kept := range tt.wantKept {
				if !strings.Contains(string(got), kept) {
					t.Errorf("output = %q; want it to keep %q", got, kept)
				}
			}
		})
	}
}

// TestReinterpretArrasBlocks_ShippedTemplateUnchanged pins the shipped template as a fixed point of the rewrite.
// Its arras blocks and default are what the rewrite derives.
// A hub left as shipped therefore comes back byte for byte, with no line.
func TestReinterpretArrasBlocks_ShippedTemplateUnchanged(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	template := runprofile.ConfigTemplate()
	got, rewrote, flagged, err := runprofile.ReinterpretArrasBlocks([]byte(template), nil)
	if err != nil || len(rewrote) != 0 || len(flagged) != 0 {
		t.Fatalf("ReinterpretArrasBlocks(template) rewrote %q, flagged %q, error %v; want none", rewrote, flagged, err)
	}
	if string(got) != template {
		t.Errorf("ReinterpretArrasBlocks(template) = %q; want the template unchanged", got)
	}
}
