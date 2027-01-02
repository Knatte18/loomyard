// runprofile_test.go tests loading run profiles from a hub file or the template, and looking them up.

package runprofile_test

import (
	"errors"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// boardWithProfiles returns a board dir whose profiles.yaml holds contents.
func boardWithProfiles(t *testing.T, contents string) string {
	t.Helper()
	board := t.TempDir()
	if err := os.MkdirAll(configengine.ConfigDir(board), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configengine.ConfigFile(board, runprofile.ModuleName), []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
	return board
}

func TestTaskProfile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	profiles, err := runprofile.Load(configengine.Dirs{Board: boardWithProfiles(t, "defaults: {arras: solid, darn: docs}\n"+
		"light:\n  arras:\n    arras: {plan: {max_bounces: 1}}\n"+
		"solid:\n  arras:\n    arras: {plan: {max_bounces: 2}}\n"+
		"docs:\n  darn:\n    darn: {writer: opus}\n")})
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name, named, recipe string
		discussed           bool
		want                string
	}{
		{"NamedProfileWins", "solid", "arras", true, "solid"},
		{"DiscussedTaskTakesLight", "", "arras", true, "light"},
		{"UndiscussedTaskTakesTheDefault", "", "arras", false, "solid"},
		{"DiscussedTaskWhoseRecipeLightLacksTakesTheDefault", "", "darn", true, "docs"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got, err := profiles.TaskProfile(tt.named, tt.recipe, tt.discussed); got != tt.want || err != nil {
				t.Errorf("TaskProfile(%q, %q, %v) = %q, %v; want %q", tt.named, tt.recipe, tt.discussed, got, err, tt.want)
			}
		})
	}
}

func TestLoad(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name         string
		contents     *string
		wantNames    []string
		wantDefaults map[string]string
		wantRefusal  []string
	}{
		{
			name:         "no file reads the template's ladder, darn-only profiles and defaults",
			wantNames:    []string{"docs", "driver", "evaluation", "groundwork", "lean", "light", "research", "solid", "speed", "wide"},
			wantDefaults: map[string]string{"tapestry": "solid", "motif": "solid", "arras": "solid", "darn": "light", "raddle": "light"},
		},
		{
			name:         "a removed starting profile stays removed",
			contents:     new("light:\n  tapestry:\n    tapestry: {plan: {max_bounces: 1}}\nbroad:\n  darn:\n    loom: {code: {max_bounces: 2}}\n"),
			wantNames:    []string{"broad", "light"},
			wantDefaults: map[string]string{},
		},
		{name: "a comments-only file holds no profile", contents: new("# no profiles\n"), wantNames: []string{}, wantDefaults: map[string]string{}},
		{name: "a profile that is not a mapping is refused", contents: new("light: 3\n"), wantRefusal: []string{`profile "light"`, "mapping of recipe name", "way forward"}},
		{name: "a recipe block that is not a mapping is refused", contents: new("light:\n  tapestry: 3\n"), wantRefusal: []string{`profile "light"`, `recipe "tapestry"`}},
		{name: "a profile in the old module-to-keys shape is refused", contents: new("light:\n  tapestry: {max_bounces: 1}\n"), wantRefusal: []string{`profile "light"`, `recipe "tapestry"`, `module "max_bounces"`, "lym config profiles"}},
		{name: "defaults that are not a mapping are refused", contents: new("defaults: solid\n"), wantRefusal: []string{"defaults must be a mapping", "way forward"}},
		{name: "a profile named defaults is refused", contents: new("defaults:\n  tapestry:\n    tapestry: {plan: {max_bounces: 1}}\n"), wantRefusal: []string{`recipe "tapestry" must name a profile`}},
		{name: "a default naming an unknown profile is refused", contents: new("defaults: {tapestry: heavy}\n"), wantRefusal: []string{`recipe "tapestry"`, `unknown profile "heavy"`}},
		{name: "a default naming a profile without its recipe's block is refused", contents: new("defaults: {tapestry: docs}\ndocs:\n  darn:\n    darn: {writer: opus}\n"), wantRefusal: []string{`recipe "tapestry"`, `profile "docs"`, "no tapestry block"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dirs := configengine.Dirs{}
			if tt.contents != nil {
				dirs.Board = boardWithProfiles(t, *tt.contents)
			}
			profiles, err := runprofile.Load(dirs)
			if tt.wantRefusal != nil {
				if !errors.Is(err, configengine.ErrInvalid) {
					t.Fatalf("Load() error = %v; want one marked invalid", err)
				}
				for _, want := range tt.wantRefusal {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("Load() error = %q; want it to name %q", err, want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() error = %v; want none", err)
			}
			if got := profiles.Names(); !slices.Equal(got, tt.wantNames) {
				t.Errorf("Load() names = %v; want %v", got, tt.wantNames)
			}
			if !maps.Equal(profiles.Defaults, tt.wantDefaults) {
				t.Errorf("Load() defaults = %v; want %v", profiles.Defaults, tt.wantDefaults)
			}
		})
	}
}

//testtiming:keep pins the template's per-block loom.code.reviewer_model values, which the lookup tests over a fixture file cannot see
func TestTemplateLadder(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	profiles, err := runprofile.Load(configengine.Dirs{})
	if err != nil {
		t.Fatal(err)
	}
	perch := func(rounds int) map[string]int {
		return map[string]int{"max": rounds, "hard": rounds + 1}
	}
	// No profile or default covers pawl, whose rows hold no review perch.
	if got, err := profiles.Default("pawl"); got != "" || err != nil {
		t.Errorf("Default(pawl) = %q, %v; want none, so a pawl run naming no profile runs on the hub's config", got, err)
	}
	if got, err := profiles.Default("motif"); got != "solid" || err != nil {
		t.Errorf("Default(motif) = %q, %v; want solid", got, err)
	}
	if got, err := profiles.Default("sampler"); got != "" || err != nil {
		t.Errorf("Default(sampler) = %q, %v; want none, so a sampler task naming no profile runs on the hub's config", got, err)
	}
	tests := []struct {
		profile                string
		discussion, plan, code int
		darnCode               int
		// absent names the planned recipes the profile holds no block for; their rounds are not read.
		absent []string
		// darnModule is the darn block's darn module, nil when the block holds none.
		darnModule any
		// darnReviewer is the darn block's code reviewer; no other block sets one.
		darnReviewer string
	}{
		{"speed", 0, 0, 0, 0, []string{"tapestry", "arras"}, map[string]any{"writer": "sonnet[medium]"}, "opus[medium]"},
		{"light", 1, 1, 1, 1, nil, nil, "sonnet[medium]"},
		{"solid", 2, 2, 1, 2, nil, nil, "opus[medium]"},
		{"wide", 3, 2, 1, 3, []string{"arras"}, nil, "opus[medium]"},
	}
	for _, tt := range tests {
		t.Run(tt.profile, func(t *testing.T) {
			t.Parallel()
			darn, err := profiles.Settings(tt.profile, "darn")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(darn["darn"], tt.darnModule) {
				t.Errorf("Settings(%s, darn) darn = %v; want %v", tt.profile, darn["darn"], tt.darnModule)
			}
			got := map[string]map[string]int{}
			want := map[string]map[string]int{"darn code": perch(tt.darnCode)}
			blockKeys := map[string]map[string]any{}
			segmentModules := map[string]string{"discussion": "motif", "plan": "arras", "code": "loom"}
			segmentRounds := map[string]int{"discussion": tt.discussion, "plan": tt.plan, "code": tt.code}
			for recipe, segments := range map[string][]string{"tapestry": {"discussion", "plan", "code"}, "arras": {"plan", "code"}} {
				block, err := profiles.Settings(tt.profile, recipe)
				if slices.Contains(tt.absent, recipe) {
					for _, part := range []string{"holds no " + recipe + " block", "way forward: name a profile that covers " + recipe} {
						if err == nil || !strings.Contains(err.Error(), part) {
							t.Errorf("Settings(%s, %s) = %v, %v; want a refusal naming %q", tt.profile, recipe, block, err, part)
						}
					}
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				for _, segment := range segments {
					got[recipe+" "+segment] = areaRounds(block[segmentModules[segment]], segment)
					want[recipe+" "+segment] = perch(segmentRounds[segment])
				}
				loom := block["loom"].(map[string]any)
				if len(block) != len(segments) || len(loom) != 1 {
					t.Errorf("Settings(%s, %s) = %v; want one module for each of %v, and the code area alone under loom", tt.profile, recipe, block, segments)
				}
				blockKeys[recipe] = loom
			}
			darnKeys := darn["loom"].(map[string]any)
			got["darn code"] = areaRounds(darnKeys, "code")
			sampler, err := profiles.Settings(tt.profile, "sampler")
			if err != nil {
				t.Fatal(err)
			}
			samplerLoom := sampler["loom"].(map[string]any)
			got["sampler code"] = areaRounds(samplerLoom, "code")
			want["sampler code"] = perch(tt.darnCode)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Settings(%s) rounds = %v; want %v", tt.profile, got, want)
			}
			motif, err := profiles.Settings(tt.profile, "motif")
			if err != nil {
				t.Fatal(err)
			}
			caps := func() map[string]any {
				return map[string]any{"max_bounces": tt.discussion, "hard_max_bounces": tt.discussion + 1}
			}
			wantMotif := map[string]any{"motif": map[string]any{"discussion": caps()}}
			if !reflect.DeepEqual(motif, wantMotif) {
				t.Errorf("Settings(%s, motif) = %v; want %v", tt.profile, motif, wantMotif)
			}
			if block, err := profiles.Settings(tt.profile, "pawl"); err == nil {
				t.Errorf("Settings(%s, pawl) = %v, nil; want the refusal for a profile holding no pawl block", tt.profile, block)
			}
			wantReview := tt.profile != "speed"
			samplerKeys, _ := sampler["sampler"].(map[string]any)
			if wantReview && samplerKeys["code_review"] != true {
				t.Errorf("Settings(%s, sampler) sampler.code_review = %v; want true", tt.profile, samplerKeys["code_review"])
			}
			if !wantReview && sampler["sampler"] != nil {
				t.Errorf("Settings(%s, sampler) sampler = %v; want no sampler key, leaving code_review false", tt.profile, sampler["sampler"])
			}
			blockKeys["darn"], blockKeys["sampler"] = darnKeys, samplerLoom
			for block, keys := range blockKeys {
				code := keys["code"].(map[string]any)
				if fan, present := code["reviewer_fan"]; present {
					t.Errorf("Settings(%s, %s) code.reviewer_fan = %v; want none, leaving the fan to the hub's config", tt.profile, block, fan)
				}
				model, present := code["reviewer_model"]
				if wantModel := block == "darn"; present != wantModel || (present && model != tt.darnReviewer) {
					t.Errorf("Settings(%s, %s) code.reviewer_model = %v, present %v; want %q present %v", tt.profile, block, model, present, tt.darnReviewer, wantModel)
				}
			}
		})
	}
}

// areaRounds returns the bounce budget and hard cap that the area of a block's module settings holds.
func areaRounds(settings any, area string) map[string]int {
	keys := settings.(map[string]any)[area].(map[string]any)
	return map[string]int{"max": keys["max_bounces"].(int), "hard": keys["hard_max_bounces"].(int)}
}

//testtiming:keep pins the darn-only blocks' full settings maps, including loom.code.reviewer_model, which the lookup tests over a fixture file cannot see
func TestTemplateDarnOnlyProfiles(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	profiles, err := runprofile.Load(configengine.Dirs{})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		profile  string
		darn     map[string]any
		rounds   int
		reviewer string
		// changesCode reports that the profile's tasks may change a captured value, so its block leaves drift on.
		changesCode bool
	}{
		{profile: runprofile.LeanProfile, darn: map[string]any{"writer": "sonnet[medium]", "switch_profile_to": "light"}, rounds: 1, reviewer: "sonnet[medium]", changesCode: true},
		{profile: runprofile.DocsProfile, darn: map[string]any{"writer": "sonnet[medium]"}, rounds: 1, reviewer: "opus[medium]"},
		{profile: runprofile.ResearchProfile, darn: map[string]any{"writer": "opus[medium]", "report_dir": "docs/research"}, rounds: 1, reviewer: "opus[medium]"},
		{profile: runprofile.GroundworkProfile, darn: map[string]any{"writer": "opus[medium]", "dossier": true}, rounds: 0, reviewer: "opus[medium]"},
		{profile: runprofile.DriverProfile, darn: map[string]any{"writer": "sonnet[medium]", "report_dir": "docs/research"}, rounds: 1, reviewer: "opus[medium]"},
		{profile: runprofile.EvaluationProfile, darn: map[string]any{"writer": "opus[medium]", "no_change": true, "report_dir": ""}, rounds: 0, reviewer: "opus[medium]"},
	}
	for _, tt := range tests {
		t.Run(tt.profile, func(t *testing.T) {
			t.Parallel()
			got, err := profiles.Settings(tt.profile, "darn")
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]any{
				"darn": tt.darn,
				"loom": map[string]any{"code": map[string]any{"max_bounces": tt.rounds, "hard_max_bounces": tt.rounds + 1, "reviewer_fan": "", "reviewer_model": tt.reviewer}},
			}
			if !tt.changesCode {
				want["drift"] = map[string]any{"scope": "off"}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Settings(%s, darn) = %v; want %v", tt.profile, got, want)
			}
			if _, err := profiles.Settings(tt.profile, "tapestry"); err == nil {
				t.Errorf("Settings(%s, tapestry) error = nil; want a refusal for the missing tapestry block", tt.profile)
			}
		})
	}
}

func TestFormerRecipeNameRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	profiles, err := runprofile.Load(configengine.Dirs{Board: boardWithProfiles(t, "defaults: {loom: light}\nlight:\n  loom:\n    tapestry: {plan: {max_bounces: 1}}\n")})
	if err != nil {
		t.Fatal(err)
	}
	const wayForward = `lym config profiles`

	_, err = profiles.Settings("light", "tapestry")
	for _, want := range []string{`"light"`, "no tapestry block but a loom block", wayForward} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Settings(light, tapestry) error = %v; want it to name %q", err, want)
		}
	}

	name, err := profiles.Default("tapestry")
	for _, want := range []string{"no tapestry entry but a loom entry", wayForward} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Default(tapestry) = %q, %v; want an error naming %q", name, err, want)
		}
	}
	if name, err := profiles.Default("darn"); name != "" || err != nil {
		t.Errorf("Default(darn) = %q, %v; want empty and no error for a recipe with no default under any name", name, err)
	}
}

func TestSettings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	profiles, err := runprofile.Load(configengine.Dirs{Board: boardWithProfiles(t, "defaults: {darn: docs}\ndocs:\n  darn:\n    darn: {writer: opus}\n")})
	if err != nil {
		t.Fatal(err)
	}

	settings, err := profiles.Settings("docs", "darn")
	want := map[string]any{"darn": map[string]any{"writer": "opus"}}
	if err != nil || !reflect.DeepEqual(settings, want) {
		t.Errorf("Settings(docs, darn) = %v, %v; want %v", settings, err, want)
	}

	refusals := []struct {
		name, profile, recipe string
		want                  []string
	}{
		{"an unknown profile", "heavy", "darn", []string{`"heavy"`, "known: docs", "lym config profiles --set heavy="}},
		{"a profile without the recipe's block", "docs", "tapestry", []string{`"docs"`, "no tapestry block", "covers: darn", "way forward"}},
	}
	for _, tt := range refusals {
		if _, err := profiles.Settings(tt.profile, tt.recipe); err == nil {
			t.Errorf("Settings(%s, %s) error = nil; want a refusal (%s)", tt.profile, tt.recipe, tt.name)
		} else {
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Settings(%s, %s) error = %q; want it to name %q", tt.profile, tt.recipe, err, want)
				}
			}
		}
	}

	if got, err := profiles.Default("darn"); got != "docs" || err != nil {
		t.Errorf("Default(darn) = %q, %v; want docs", got, err)
	}
	if got, err := profiles.Default("tapestry"); got != "" || err != nil {
		t.Errorf("Default(tapestry) = %q, %v; want empty", got, err)
	}
}
