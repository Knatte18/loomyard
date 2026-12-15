// runprofile_test.go table-drives Load, Lookup, Settings and Default against hub files under t.TempDir.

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

// TestTaskProfile pins the profile a task's run takes.
// A named profile wins, a discussed task naming none takes light when light holds the recipe's block,
// and any other task takes the recipe's default.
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

// TestLoad pins what Load reads: the hub file as it stands, never filled from the template;
// the template when no file is present;
// a refusal naming the entry for a wrong shape or a default that names no fitting profile.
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
			name:         "no file reads the template's ladder, docs, research, driver and defaults",
			wantNames:    []string{"docs", "driver", "light", "research", "solid", "speed", "wide"},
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

// TestTemplateLadder pins the template's ladder: each profile's review rounds and hard caps per perch for loom;
// the Code perch's for darn, every hard cap its rounds plus one and no Code perch past one round.
// It also pins that each profile's sampler block carries its darn block's rounds;
// sampler.code_review is on from light up, and sampler has no default profile.
// Only the darn block sets the Code-Review reviewer, to opus[medium].
// Each profile's motif block holds its tapestry block's Discussion perch and nothing else.
// Each profile's arras block holds its tapestry block's Plan and Code perches and no Discussion perch.
// No profile or default covers pawl, whose rows hold no review perch.
//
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
		solo                   []string
	}{
		{"speed", 0, 0, 1, 0, []string{"tapestry", "arras"}},
		{"light", 1, 1, 1, 1, nil},
		{"solid", 2, 2, 1, 1, nil},
		{"wide", 3, 2, 1, 1, nil},
	}
	for _, tt := range tests {
		t.Run(tt.profile, func(t *testing.T) {
			t.Parallel()
			tapestry, err := profiles.Settings(tt.profile, "tapestry")
			if err != nil {
				t.Fatal(err)
			}
			darn, err := profiles.Settings(tt.profile, "darn")
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]map[string]int{}
			want := map[string]map[string]int{"discussion": perch(tt.discussion), "plan": perch(tt.plan), "code": perch(tt.code), "darn code": perch(tt.darnCode)}
			for _, segment := range []string{"discussion", "plan", "code"} {
				module := "loom"
				switch segment {
				case "plan":
					module = "arras"
				case "discussion":
					module = "motif"
				}
				got[segment] = areaRounds(tapestry[module], segment)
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
			arras, err := profiles.Settings(tt.profile, "arras")
			if err != nil {
				t.Fatal(err)
			}
			arrasLoom := arras["loom"].(map[string]any)
			got["arras code"] = areaRounds(arrasLoom, "code")
			got["arras plan"] = areaRounds(arras["arras"], "plan")
			want["arras code"] = perch(tt.code)
			want["arras plan"] = perch(tt.plan)
			if _, held := arrasLoom["discussion"]; held || len(arras) != 2 {
				t.Errorf("Settings(%s, arras) = %v; want the loom and arras modules only, with no motif module", tt.profile, arras)
			}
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
			blockKeys := map[string]map[string]any{"tapestry": tapestry["loom"].(map[string]any), "arras": arrasLoom, "darn": darnKeys, "sampler": samplerLoom}
			for block, keys := range blockKeys {
				code := keys["code"].(map[string]any)
				fan, present := code["reviewer_fan"]
				if wantSolo := slices.Contains(tt.solo, block); present != wantSolo || (present && fan != "") {
					t.Errorf("Settings(%s, %s) code.reviewer_fan = %v, present %v; want %q present %v", tt.profile, block, fan, present, "", wantSolo)
				}
				model, present := code["reviewer_model"]
				if wantOpus := block == "darn"; present != wantOpus || (present && model != "opus[medium]") {
					t.Errorf("Settings(%s, %s) code.reviewer_model = %v, present %v; want %q present %v", tt.profile, block, model, present, "opus[medium]", wantOpus)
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

// TestTemplateDarnOnlyProfiles pins the template's darn-only profiles, docs, research and driver.
// Each has one solo Code round with its hard cap, an Opus medium reviewer, and drift scope off.
// Drift scope is off since neither a docs task, a study nor a trial changes a captured value.
// docs has a Sonnet medium writer and asks for no report;
// research has an Opus medium writer that commits its report under docs/research;
// driver has a Sonnet medium writer that commits its report under docs/research.
//
//testtiming:keep pins the darn-only blocks' full settings maps, including loom.code.reviewer_model, which the lookup tests over a fixture file cannot see
func TestTemplateDarnOnlyProfiles(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	profiles, err := runprofile.Load(configengine.Dirs{})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		profile string
		darn    map[string]any
	}{
		{runprofile.DocsProfile, map[string]any{"writer": "sonnet[medium]"}},
		{runprofile.ResearchProfile, map[string]any{"writer": "opus[medium]", "report_dir": "docs/research"}},
		{runprofile.DriverProfile, map[string]any{"writer": "sonnet[medium]", "report_dir": "docs/research"}},
	}
	for _, tt := range tests {
		t.Run(tt.profile, func(t *testing.T) {
			t.Parallel()
			got, err := profiles.Settings(tt.profile, "darn")
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]any{
				"darn":  tt.darn,
				"drift": map[string]any{"scope": "off"},
				"loom":  map[string]any{"code": map[string]any{"max_bounces": 1, "hard_max_bounces": 2, "reviewer_fan": "", "reviewer_model": "opus[medium]"}},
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

// TestFormerRecipeNameRefusal pins that Settings and Default refuse a recipe held only under its former name.
// A profile or the defaults may hold such a recipe; the refusal names the hand rename as the way forward.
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

// TestSettings pins the lookups of a loaded file: a profile's block for a recipe, and a recipe's default.
// It also pins a refusal naming the way forward for an unknown profile or a missing recipe block.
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
