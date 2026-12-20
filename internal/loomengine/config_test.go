// config_test.go holds the tier0 load and refusal tables of the loom, motif and arras config loaders.
//
// Each case seeds bare temp dirs with config files, with no real hub and no git spawn.

package loomengine

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"gopkg.in/yaml.v3"
)

// seedModuleConfig writes body as <anchor>/_lym/config/<module>.yaml, creating the directory.
func seedModuleConfig(t *testing.T, anchor, module, body string) {
	t.Helper()
	path := configengine.ConfigFile(anchor, module)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
}

// seedLoomConfig creates <baseDir>/_lym/config/loom.yaml with the given contents.
// It also writes the shipped motif.yaml beside it when none is there yet, since LoadConfig reads both.
func seedLoomConfig(t *testing.T, baseDir, contents string) {
	t.Helper()
	seedModuleConfig(t, baseDir, "loom", contents)
	if _, err := os.Stat(configengine.ConfigFile(baseDir, "motif")); errors.Is(err, os.ErrNotExist) {
		seedModuleConfig(t, baseDir, "motif", MotifConfigTemplate())
	}
}

// writeLensesYAML plants content as the lenses.yaml of layout's anchor.
func writeLensesYAML(t *testing.T, layout *lymcwd.Location, content string) {
	t.Helper()
	seedModuleConfig(t, layout.AnchorPath(), "lenses", content)
}

// seedConfigsWith seeds baseDir's loom.yaml and motif.yaml from their shipped templates.
// Each dotted path under discussion replaces its value in motif.yaml, and every other path in loom.yaml.
func seedConfigsWith(t *testing.T, baseDir string, values map[string]string) {
	t.Helper()
	loomValues, motifValues := map[string]string{}, map[string]string{}
	for path, value := range values {
		if strings.HasPrefix(path, "discussion.") {
			motifValues[path] = value
		} else {
			loomValues[path] = value
		}
	}
	seedLoomConfig(t, baseDir, loomTemplateWith(t, loomValues))
	seedModuleConfig(t, baseDir, "motif", templateWith(t, MotifConfigTemplate(), motifValues))
}

// malformedLensesYAML is a lenses.yaml that fails to parse, for tests that show when LoadConfig reads the file.
const malformedLensesYAML = "fans: [unclosed\n"

// writeLoomConfigWithKey seeds the shipped templates with one dotted path's value replaced.
// It lets a test vary a single knob without restating the whole file.
// The path must be one the template holds, since configengine.Load is strict about it.
func writeLoomConfigWithKey(t *testing.T, baseDir, path, value string) {
	t.Helper()
	seedConfigsWith(t, baseDir, map[string]string{path: value})
}

// loomTemplateWith returns the shipped template with each given dotted path's value replaced by its YAML text.
func loomTemplateWith(t *testing.T, values map[string]string) string {
	t.Helper()
	return templateWith(t, ConfigTemplate(), values)
}

// templateWith returns template with the value at each dotted path replaced by the YAML text given for it.
// A path the template lacks fails the test, since the fixture would silently test nothing.
func templateWith(t *testing.T, template string, values map[string]string) string {
	t.Helper()
	var document yaml.Node
	if err := yaml.Unmarshal([]byte(template), &document); err != nil {
		t.Fatalf("parse the template: %v", err)
	}
	for path, value := range values {
		node := document.Content[0]
		for _, step := range strings.Split(path, ".") {
			var next *yaml.Node
			for i := 0; i+1 < len(node.Content); i += 2 {
				if node.Content[i].Value == step {
					next = node.Content[i+1]
				}
			}
			if next == nil {
				t.Fatalf("path %q is not in the template", path)
			}
			node = next
		}
		var replacement yaml.Node
		if err := yaml.Unmarshal([]byte("key: "+value), &replacement); err != nil {
			t.Fatalf("parse the value %q of %q: %v", value, path, err)
		}
		*node = *replacement.Content[0].Content[1]
	}
	contents, err := yaml.Marshal(&document)
	if err != nil {
		t.Fatalf("marshal the template: %v", err)
	}
	return string(contents)
}

// requireMovesIntoTemplate fails unless template holds every new path of moves and no old name.
// An old name that is also the area its new path lies under is held as that area's mapping.
func requireMovesIntoTemplate(t *testing.T, moves map[string]string, template string) {
	t.Helper()
	var document map[string]any
	if err := yaml.Unmarshal([]byte(template), &document); err != nil {
		t.Fatalf("parse the template: %v", err)
	}
	if len(moves) == 0 {
		t.Fatal("the move table is empty")
	}
	for oldKey, newPath := range moves {
		area, leaf, nested := strings.Cut(newPath, ".")
		value, held := document[area]
		if nested {
			mapping, isMapping := value.(map[string]any)
			if isMapping {
				_, held = mapping[leaf]
			}
			held = held && isMapping
		}
		if !held {
			t.Errorf("the template lacks %q, the new path of %q", newPath, oldKey)
		}
		if old, stillHeld := document[oldKey]; stillHeld {
			if _, isArea := old.(map[string]any); !isArea || !strings.HasPrefix(newPath, oldKey+".") {
				t.Errorf("the template still holds the old key %q", oldKey)
			}
		}
	}
}

func intPtr(v int) *int { return &v }

// templateDefaults maps a Config field path to the value the shipped template's own line for that key loads to.
// It pins how the template's values parse; a key added to the template needs no entry here.
var templateDefaults = map[string]any{
	"Discussion.Model":                  "opus[medium]",
	"Discussion.TimeoutMin":             480,
	"Discussion.Interactive":            false,
	"Raddle.Model":                      "opus[high]",
	"Raddle.AutoApprove":                false,
	"Review.ReviewerModel":              burlerengine.ModelSpecList{"opus[medium]"},
	"Review.FixerModel":                 burlerengine.ModelSpecList{"opus[medium]"},
	"Discussion.Lenses":                 "twill-discussion",
	"Discussion.GateFixer":              "sonnet[medium]",
	"SubagentModel":                     "sonnet",
	"Discussion.ReviewerModel":          burlerengine.ModelSpecList{"opus[medium]", "opus[medium]", "sonnet[high]"},
	"Discussion.FixerModel":             burlerengine.ModelSpecList{""},
	"Code.ReviewerModel":                burlerengine.ModelSpecList{"sonnet[medium]"},
	"Code.FixerModel":                   burlerengine.ModelSpecList{"sonnet[medium]"},
	"Discussion.ReviewerFan":            lenses.FanList{"review-discussion", ""},
	"Code.ReviewerFan":                  lenses.FanList{"review-code", ""},
	"Discussion.FixerFan":               lenses.FanList{"fix-discussion"},
	"Code.FixerFan":                     lenses.FanList{"fix-code"},
	"Discussion.AssistReviewerModel":    burlerengine.ModelSpecList{""},
	"Code.AssistReviewerModel":          burlerengine.ModelSpecList{""},
	"Discussion.AssistReviewerFan":      lenses.FanList{""},
	"Code.AssistReviewerFan":            lenses.FanList{""},
	"Review.AssistReviewerTimeoutMin":   60,
	"Review.Judge":                      "sonnet[medium]",
	"Review.TimeoutMin":                 240,
	"Friction.Model":                    "sonnet[medium]",
	"Friction.TimeoutMin":               30,
	"Friction.ReflectEvery":             5,
	"Driver":                            "haiku[medium]",
	"StepIdleTimeoutMin":                60,
	"Review.CirclingCheckpoint":         3,
	"Review.StalemateRounds":            2,
	"Review.MaxBounces":                 3,
	"Review.HardMaxBounces":             4,
	"Review.AmendMaxBounces":            1,
	"Discussion.MaxBounces":             intPtr(2),
	"Code.MaxBounces":                   intPtr(1),
	"Discussion.AutoAccept":             false,
	"Code.AutoAccept":                   true,
	"Discussion.ReviewAskParent":        false,
	"Discussion.ReviewParentTimeoutMin": 30,
	"Code.ReviewAskParent":              false,
	"Code.ReviewParentTimeoutMin":       30,
}

// loadTemplateConfig returns the Config the shipped template loads to, read from an anchor that holds only the template.
func loadTemplateConfig(t *testing.T) Config {
	t.Helper()
	baseDir := t.TempDir()
	seedLoomConfig(t, baseDir, ConfigTemplate())
	config, err := LoadConfig(configengine.Dirs{Anchor: baseDir}, "loom")
	if err != nil {
		t.Fatalf("LoadConfig(template) = _, %v; want nil error", err)
	}
	return config
}

// loadTemplateTapestry returns the TapestryConfig the shipped arras template loads to.
func loadTemplateTapestry(t *testing.T) TapestryConfig {
	t.Helper()
	baseDir := t.TempDir()
	seedLoomConfig(t, baseDir, ConfigTemplate())
	seedModuleConfig(t, baseDir, "arras", TapestryConfigTemplate())
	tapestry, err := LoadTapestryConfig(configengine.Dirs{Anchor: baseDir}, "arras")
	if err != nil {
		t.Fatalf("LoadTapestryConfig(template) = _, %v; want nil error", err)
	}
	return tapestry
}

// configLoader names the loader a load row calls; the zero value is LoadConfig alone.
type configLoader int

const (
	// loadTapestry calls LoadTapestryConfig and applies it to the loom config with WithTapestry.
	loadTapestry configLoader = iota + 1
	// loadMotif calls LoadMotifConfig and takes its discussion values.
	loadMotif
)

// TestLoadConfig_Loads verifies each loom.yaml, motif.yaml and arras.yaml shape that must load.
// Each case names only the fields its files change, and every other field must equal the template's own load,
// so a key added to the template leaves the table alone.
// Zero timeouts must load as zero, since shuttleengine.Spec reads zero as "defer to shuttle.run_timeout_min",
// so the negative guard must not sweep them up.
func TestLoadConfig_Loads(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	templateLoad := loadTemplateConfig(t)
	templateTapestry := loadTemplateTapestry(t)

	motifMoves := map[string]string{
		"discussion_timeout_min":               "discussion.timeout_min",
		"discussion_interactive":               "discussion.interactive",
		"discussion_advisors":                  "discussion.advisors",
		"discussion_lenses":                    "discussion.lenses",
		"discussion_gate_fixer":                "discussion.gate_fixer",
		"discussion_reviewer_model":            "discussion.reviewer_model",
		"discussion_fixer_model":               "discussion.fixer_model",
		"discussion_reviewer_fan":              "discussion.reviewer_fan",
		"discussion_fixer_fan":                 "discussion.fixer_fan",
		"discussion_assist_reviewer_model":     "discussion.assist_reviewer_model",
		"discussion_assist_reviewer_fan":       "discussion.assist_reviewer_fan",
		"discussion_judge":                     "discussion.judge",
		"discussion_seed":                      "discussion.seed",
		"discussion_max_bounces":               "discussion.max_bounces",
		"discussion_hard_max_bounces":          "discussion.hard_max_bounces",
		"discussion_auto_accept":               "discussion.auto_accept",
		"discussion_review_ask_parent":         "discussion.review_ask_parent",
		"discussion_review_parent_timeout_min": "discussion.review_parent_timeout_min",
	}
	tapestryMoves := map[string]string{
		"plan":                       "plan.model",
		"plan_timeout_min":           "plan.timeout_min",
		"plan_lenses":                "plan.lenses",
		"plan_gate_fixer":            "plan.gate_fixer",
		"plan_split":                 "plan.split",
		"plan_reviewer_model":        "plan.reviewer_model",
		"plan_fixer_model":           "plan.fixer_model",
		"plan_reviewer_fan":          "plan.reviewer_fan",
		"plan_fixer_fan":             "plan.fixer_fan",
		"plan_assist_reviewer_model": "plan.assist_reviewer_model",
		"plan_assist_reviewer_fan":   "plan.assist_reviewer_fan",
		"plan_judge":                 "plan.judge",
		"plan_seed":                  "plan.seed",
		"plan_max_bounces":           "plan.max_bounces",
		"plan_hard_max_bounces":      "plan.hard_max_bounces",
		"plan_auto_accept":           "plan.auto_accept",
		"parts":                      "parts.model",
		"parts_depth":                "parts.depth",
		"parts_max":                  "parts.max",
		"parts_chair":                "parts.chair",
		"parts_chair_timeout_min":    "parts.chair_timeout_min",
		"part_writer":                "parts.writer",
	}

	t.Run("the move table of each loader", func(t *testing.T) {
		t.Parallel()
		loomMoves := map[string]string{
			"code_reviewer_model":            "code.reviewer_model",
			"code_fixer_model":               "code.fixer_model",
			"code_reviewer_fan":              "code.reviewer_fan",
			"code_fixer_fan":                 "code.fixer_fan",
			"code_assist_reviewer_model":     "code.assist_reviewer_model",
			"code_assist_reviewer_fan":       "code.assist_reviewer_fan",
			"code_judge":                     "code.judge",
			"code_seed":                      "code.seed",
			"code_max_bounces":               "code.max_bounces",
			"code_hard_max_bounces":          "code.hard_max_bounces",
			"code_auto_accept":               "code.auto_accept",
			"code_review_ask_parent":         "code.review_ask_parent",
			"code_review_parent_timeout_min": "code.review_parent_timeout_min",
			"raddle":                         "raddle.model",
			"raddle_auto_approve":            "raddle.auto_approve",
			"friction":                       "friction.model",
			"friction_timeout_min":           "friction.timeout_min",
			"review_timeout_min":             "review.timeout_min",
			"review_circling_checkpoint":     "review.circling_checkpoint",
			"review_stalemate_rounds":        "review.stalemate_rounds",
			"review_max_bounces":             "review.max_bounces",
			"review_hard_max_bounces":        "review.hard_max_bounces",
			"review_amend_max_bounces":       "review.amend_max_bounces",
			"reviewer_model":                 "review.reviewer_model",
			"fixer_model":                    "review.fixer_model",
			"judge":                          "review.judge",
			"seed":                           "review.seed",
			"assist_reviewer_timeout_min":    "review.assist_reviewer_timeout_min",
		}
		for _, tt := range []struct {
			loader    string
			got, want map[string]string
			template  string
		}{
			{"LoadConfig", loomMovedKeys(), loomMoves, ConfigTemplate()},
			{"LoadMotifConfig", motifMovedKeys(), motifMoves, MotifConfigTemplate()},
			{"LoadTapestryConfig", tapestryMovedKeys(), tapestryMoves, TapestryConfigTemplate()},
		} {
			t.Run(tt.loader, func(t *testing.T) {
				t.Parallel()
				// Each new path is in the template and each old name is gone from it.
				requireMovesIntoTemplate(t, tt.got, tt.template)
				if !maps.Equal(tt.got, tt.want) {
					t.Errorf("the move table of %s = %v; want %v", tt.loader, tt.got, tt.want)
				}
			})
		}
	})

	t.Run("template defaults", func(t *testing.T) {
		t.Parallel()
		for _, path := range slices.Sorted(maps.Keys(templateDefaults)) {
			field := reflect.ValueOf(templateLoad)
			for _, name := range strings.Split(path, ".") {
				if field = field.FieldByName(name); !field.IsValid() {
					break
				}
			}
			if !field.IsValid() {
				t.Errorf("Config has no field %q; rename or drop its templateDefaults entry", path)
				continue
			}
			if got, want := field.Interface(), templateDefaults[path]; !reflect.DeepEqual(got, want) {
				t.Errorf("LoadConfig(template).%s = %#v; want %#v", path, got, want)
			}
		}
	})

	// The two keys decide at every autonomy level, so the shipped templates alone settle them.
	t.Run("the shipped templates run a Discussion with no interview and have the parent approve a raddle proposal", func(t *testing.T) {
		t.Parallel()
		if templateLoad.Discussion.Interactive {
			t.Error("LoadConfig(template).Discussion.Interactive = true; want false")
		}
		if templateLoad.Raddle.AutoApprove {
			t.Error("LoadConfig(template).Raddle.AutoApprove = true; want false")
		}
		mode, err := RaddleModeAt(func() (bool, error) { return templateLoad.Raddle.AutoApprove, nil })
		if mode != RaddleModeParent || err != nil {
			t.Errorf("RaddleModeAt(shipped auto_approve) = %q, %v; want %q, nil", mode, err, RaddleModeParent)
		}
	})

	// legacyContents is a file seeded before the friction, driver, judge, parent-review and review-budget keys existed.
	const legacyContents = `review:
  reviewer_model: opus[effort=high]
  timeout_min: 240
`
	const legacyMotifContents = `discussion:
  model: opus[effort=high]
  timeout_min: 480
  interactive: false
`
	tests := []struct {
		name     string
		contents string
		values   map[string]string
		// hubBase is written as the hub base loom.yaml under a board dir beside the worktree anchor.
		hubBase string
		// hubMotif is written as the hub base motif.yaml under that board dir.
		hubMotif string
		// motifContents is written as the worktree motif.yaml beside contents.
		motifContents string
		lensesYAML    string
		mutate        func(*Config)
		wantSoft      map[Perch]int
		loader        configLoader
		// tapestry replaces values of the arras template, and tapestryContents replaces the whole arras.yaml.
		tapestry         map[string]string
		tapestryContents string
		wantTapestry     func(*TapestryConfig)
		check            func(*testing.T, Config)
	}{
		{
			name:     "a nested key of a hub base file",
			hubMotif: "discussion: {review_ask_parent: true}\n",
			mutate:   func(c *Config) { c.Discussion.ReviewAskParent = true },
		},
		{
			name:     "a perch's own budget wins",
			hubBase:  "code: {max_bounces: 2}\n",
			mutate:   func(c *Config) { c.Code.MaxBounces = intPtr(2) },
			wantSoft: map[Perch]int{PerchDiscussion: 2, PerchCode: 2},
		},
		{
			name:     "a perch with a null budget takes the run-wide one",
			hubBase:  "review: {max_bounces: 4}\ncode: {max_bounces: ~}\n",
			hubMotif: "discussion: {max_bounces: ~}\n",
			mutate: func(c *Config) {
				c.Review.MaxBounces = 4
				c.Discussion.MaxBounces, c.Code.MaxBounces = nil, nil
			},
			wantSoft: map[Perch]int{PerchDiscussion: 4, PerchCode: 4},
		},
		{
			name:       "empty fan keys never read a malformed lenses.yaml",
			lensesYAML: malformedLensesYAML,
			values: map[string]string{
				"discussion.reviewer_fan": `""`, "code.reviewer_fan": `""`,
				"discussion.fixer_fan": `""`, "code.fixer_fan": `""`,
			},
			mutate: func(c *Config) {
				c.Discussion.ReviewerFan, c.Code.ReviewerFan = lenses.FanList{""}, lenses.FanList{""}
				c.Discussion.FixerFan, c.Code.FixerFan = lenses.FanList{""}, lenses.FanList{""}
			},
		},
		{
			name:   "raddle keys overridden",
			values: map[string]string{"raddle.model": "sonnet[high]", "raddle.auto_approve": "true"},
			mutate: func(c *Config) { c.Raddle.Model, c.Raddle.AutoApprove = "sonnet[high]", true },
		},
		{
			name:   "Discussion-Review parent-review keys overridden",
			values: map[string]string{"discussion.review_ask_parent": "true", "discussion.review_parent_timeout_min": "1"},
			mutate: func(c *Config) { c.Discussion.ReviewAskParent, c.Discussion.ReviewParentTimeoutMin = true, 1 },
		},
		{
			name:   "Code-Review parent-review keys overridden",
			values: map[string]string{"code.review_ask_parent": "true", "code.review_parent_timeout_min": "1"},
			mutate: func(c *Config) { c.Code.ReviewAskParent, c.Code.ReviewParentTimeoutMin = true, 1 },
		},
		{
			name:   "notify_parent_on overridden",
			values: map[string]string{"notify_parent_on": `["Drift-Verify"]`},
			mutate: func(c *Config) { c.NotifyParentOn = []string{"Drift-Verify"} },
		},
		{
			name:   "review.reviewer_model as a per-round list",
			values: map[string]string{"review.reviewer_model": `["sonnet[low]", "opus[high]"]`},
			mutate: func(c *Config) { c.Review.ReviewerModel = burlerengine.ModelSpecList{"sonnet[low]", "opus[high]"} },
		},
		{
			name:   "review.fixer_model as a per-round list",
			values: map[string]string{"review.fixer_model": `["opus[low]", "opus[high]"]`},
			mutate: func(c *Config) { c.Review.FixerModel = burlerengine.ModelSpecList{"opus[low]", "opus[high]"} },
		},
		{
			name:   "code.fixer_model as one model-spec",
			values: map[string]string{"code.fixer_model": "opus[low]"},
			mutate: func(c *Config) { c.Code.FixerModel = burlerengine.ModelSpecList{"opus[low]"} },
		},
		{
			name:   "empty segment list takes the shared list",
			values: map[string]string{"discussion.fixer_model": "[]"},
			mutate: func(c *Config) { c.Discussion.FixerModel = burlerengine.ModelSpecList{} },
		},
		{
			name:   "each fan key as one fan name",
			values: map[string]string{"discussion.reviewer_fan": "standard", "code.reviewer_fan": "review-code", "discussion.fixer_fan": "fix-discussion", "code.fixer_fan": "fix-code"},
			mutate: func(c *Config) {
				c.Discussion.ReviewerFan = lenses.FanList{"standard"}
				c.Code.ReviewerFan = lenses.FanList{"review-code"}
				c.Discussion.FixerFan = lenses.FanList{"fix-discussion"}
				c.Code.FixerFan = lenses.FanList{"fix-code"}
			},
		},
		{
			name: "each fan key as a per-round list, an empty entry running its round solo",
			values: map[string]string{
				"discussion.reviewer_fan": `["", review-discussion]`,
				"code.reviewer_fan":       `[review-code, ""]`,
				"discussion.fixer_fan":    `["", fix-discussion]`,
				"code.fixer_fan":          `[fix-code, ""]`,
			},
			mutate: func(c *Config) {
				c.Discussion.ReviewerFan = lenses.FanList{"", "review-discussion"}
				c.Code.ReviewerFan = lenses.FanList{"review-code", ""}
				c.Discussion.FixerFan = lenses.FanList{"", "fix-discussion"}
				c.Code.FixerFan = lenses.FanList{"fix-code", ""}
			},
		},
		{
			name: "assistant model keys as a per-round list, an empty entry running no assistant that round",
			values: map[string]string{
				"discussion.assist_reviewer_model": `["luna[low]", ""]`,
				"code.assist_reviewer_model":       `["", "luna[high]"]`,
			},
			mutate: func(c *Config) {
				c.Discussion.AssistReviewerModel = burlerengine.ModelSpecList{"luna[low]", ""}
				c.Code.AssistReviewerModel = burlerengine.ModelSpecList{"", "luna[high]"}
			},
		},
		{
			name: "assistant fan keys as one fan name and as a per-round list",
			values: map[string]string{
				"discussion.assist_reviewer_fan": "standard",
				"code.assist_reviewer_fan":       `["review-code", ""]`,
			},
			mutate: func(c *Config) {
				c.Discussion.AssistReviewerFan = lenses.FanList{"standard"}
				c.Code.AssistReviewerFan = lenses.FanList{"review-code", ""}
			},
		},
		{
			name:   "explicit review.assist_reviewer_timeout_min",
			values: map[string]string{"review.assist_reviewer_timeout_min": "15"},
			mutate: func(c *Config) { c.Review.AssistReviewerTimeoutMin = 15 },
		},
		{
			name:   "a zero review.timeout_min loads beside the assistant's timeout",
			values: map[string]string{"review.timeout_min": "0", "review.assist_reviewer_timeout_min": "60"},
			mutate: func(c *Config) { c.Review.TimeoutMin, c.Review.AssistReviewerTimeoutMin = 0, 60 },
		},
		{
			name:   "discussion.interactive true",
			values: map[string]string{"discussion.interactive": "true"},
			mutate: func(c *Config) { c.Discussion.Interactive = true },
		},
		{
			name:   "empty discussion.lenses turns the writer forks off",
			values: map[string]string{"discussion.lenses": `""`},
			mutate: func(c *Config) { c.Discussion.Lenses = "" },
		},
		{
			name:   "bare discussion.advisors key is null and means no advisors",
			values: map[string]string{"discussion.advisors": ""},
			mutate: func(c *Config) { c.Discussion.Advisors = nil },
		},
		{
			name:   "discussion.advisors as an empty list means no advisors",
			values: map[string]string{"discussion.advisors": "[]"},
			mutate: func(c *Config) { c.Discussion.Advisors = nil },
		},
		{
			name:   "discussion.advisors as one named entry",
			values: map[string]string{"discussion.advisors": "[{name: critic, model: \"opus[low]\"}]"},
			mutate: func(c *Config) { c.Discussion.Advisors = DiscussionAdvisorList{{Name: "critic", Model: "opus[low]"}} },
		},
		{
			name:   "discussion.advisors as a two-entry list",
			values: map[string]string{"discussion.advisors": `[{name: critic, model: "sonnet[low]"}, {name: skeptic, model: "opus[high]"}]`},
			mutate: func(c *Config) {
				c.Discussion.Advisors = DiscussionAdvisorList{{Name: "critic", Model: "sonnet[low]"}, {Name: "skeptic", Model: "opus[high]"}}
			},
		},
		{
			name:   "empty discussion.gate_fixer turns the fixer off",
			values: map[string]string{"discussion.gate_fixer": `""`},
			mutate: func(c *Config) { c.Discussion.GateFixer = "" },
		},
		{
			name:   "empty friction.model turns Tier 2 off",
			values: map[string]string{"friction.model": `""`},
			mutate: func(c *Config) { c.Friction.Model = "" },
		},
		{
			name: "judge and seed override keys set",
			values: map[string]string{
				"review.seed": "haiku[low]", "discussion.judge": "opus[low]", "code.judge": "sonnet[low]",
				"discussion.seed": "haiku[medium]", "code.seed": "sonnet[high]",
			},
			mutate: func(c *Config) {
				c.Review.Seed = "haiku[low]"
				c.Discussion.Judge, c.Code.Judge = "opus[low]", "sonnet[low]"
				c.Discussion.Seed, c.Code.Seed = "haiku[medium]", "sonnet[high]"
			},
		},
		{
			name:   "valid driver spec",
			values: map[string]string{"driver": "opus[effort=high]"},
			mutate: func(c *Config) { c.Driver = "opus[effort=high]" },
		},
		{
			name:   "bare driver key is null",
			values: map[string]string{"driver": ""},
			mutate: func(c *Config) { c.Driver = "" },
		},
		{
			name:   "empty driver string",
			values: map[string]string{"driver": `""`},
			mutate: func(c *Config) { c.Driver = "" },
		},
		{
			name:   "explicit step_idle_timeout_min",
			values: map[string]string{"step_idle_timeout_min": "15"},
			mutate: func(c *Config) { c.StepIdleTimeoutMin = 15 },
		},
		{
			name:   "zero step_idle_timeout_min is floored to one",
			values: map[string]string{"step_idle_timeout_min": "0"},
			mutate: func(c *Config) { c.StepIdleTimeoutMin = 1 },
		},
		{
			name:   "explicit review checkpoint and budget",
			values: map[string]string{"review.circling_checkpoint": "2", "review.max_bounces": "7", "review.hard_max_bounces": "7"},
			mutate: func(c *Config) { c.Review.CirclingCheckpoint, c.Review.MaxBounces, c.Review.HardMaxBounces = 2, 7, 7 },
		},
		{
			name:   "explicit hard caps",
			values: map[string]string{"review.hard_max_bounces": "5", "discussion.hard_max_bounces": "6"},
			mutate: func(c *Config) { c.Review.HardMaxBounces, c.Discussion.HardMaxBounces = 5, 6 },
		},
		{
			name:   "a hard cap equal to the soft cap loads",
			values: map[string]string{"review.max_bounces": "3", "review.hard_max_bounces": "3"},
			mutate: func(c *Config) { c.Review.MaxBounces, c.Review.HardMaxBounces = 3, 3 },
		},
		{
			name: "explicit per-perch budgets and auto-accept flags",
			values: map[string]string{
				"discussion.max_bounces": "1", "code.max_bounces": "4",
				"discussion.auto_accept": "true", "code.auto_accept": "true",
			},
			mutate: func(c *Config) {
				c.Discussion.MaxBounces, c.Code.MaxBounces = intPtr(1), intPtr(4)
				c.Discussion.AutoAccept, c.Code.AutoAccept = true, true
			},
		},
		{
			name:     "a zero per-perch budget loads as zero rounds, not as null",
			values:   map[string]string{"discussion.max_bounces": "0"},
			mutate:   func(c *Config) { c.Discussion.MaxBounces = intPtr(0) },
			wantSoft: map[Perch]int{PerchDiscussion: 0, PerchCode: 1},
		},
		{
			name:     "a zero run-wide budget gives every null perch zero rounds",
			values:   map[string]string{"review.max_bounces": "0"},
			mutate:   func(c *Config) { c.Review.MaxBounces = 0 },
			wantSoft: map[Perch]int{PerchDiscussion: 2, PerchPlan: 0, PerchCode: 1},
		},
		{
			name:   "checkpoint above budget",
			values: map[string]string{"review.circling_checkpoint": "9", "review.max_bounces": "2"},
			mutate: func(c *Config) { c.Review.CirclingCheckpoint, c.Review.MaxBounces = 9, 2 },
		},
		{
			name:   "zero review.stalemate_rounds turns the check off",
			values: map[string]string{"review.stalemate_rounds": "0"},
			mutate: func(c *Config) { c.Review.StalemateRounds = 0 },
		},
		{
			name:          "keys absent from a seeded file take template defaults",
			contents:      legacyContents,
			motifContents: legacyMotifContents,
			mutate: func(c *Config) {
				c.Discussion.Model, c.Review.ReviewerModel = "opus[effort=high]", burlerengine.ModelSpecList{"opus[effort=high]"}
			},
		},
		{
			name:   "zero discussion timeout",
			values: map[string]string{"discussion.timeout_min": "0"},
			mutate: func(c *Config) { c.Discussion.TimeoutMin = 0 },
		},
		{
			name:   "zero review timeout",
			values: map[string]string{"review.timeout_min": "0"},
			mutate: func(c *Config) { c.Review.TimeoutMin = 0 },
		},
		{
			name:   "zero friction timeout",
			values: map[string]string{"friction.timeout_min": "0"},
			mutate: func(c *Config) { c.Friction.TimeoutMin = 0 },
		},
		{
			name:    "LoadMotifConfig reads the hub value",
			loader:  loadMotif,
			hubBase: ConfigTemplate(), hubMotif: "discussion: {max_bounces: 1}\n",
			mutate: func(c *Config) { c.Discussion.MaxBounces = intPtr(1) },
		},
		{
			name:   "LoadTapestryConfig reads every plan value and WithTapestry applies it",
			loader: loadTapestry,
			tapestry: map[string]string{
				"plan.model": "opus[effort=high]", "plan.timeout_min": "7", "plan.lenses": `""`,
				"plan.reviewer_model": "sonnet[low]", "plan.fixer_model": "sonnet[high]",
				"plan.reviewer_fan": "full", "plan.fixer_fan": "fix-plan",
				"plan.judge": "opus[low]", "plan.seed": "haiku[low]",
				"plan.max_bounces": "2", "plan.hard_max_bounces": "3", "plan.auto_accept": "true",
			},
			wantTapestry: func(c *TapestryConfig) {
				*c = TapestryConfig{
					Plan: PlanConfig{
						Model: "opus[effort=high]", TimeoutMin: 7, Lenses: "", GateFixer: "sonnet[medium]",
						ReviewerModel: burlerengine.ModelSpecList{"sonnet[low]"}, FixerModel: burlerengine.ModelSpecList{"sonnet[high]"},
						ReviewerFan: lenses.FanList{"full"}, FixerFan: lenses.FanList{"fix-plan"},
						AssistReviewerModel: burlerengine.ModelSpecList{""}, AssistReviewerFan: lenses.FanList{""},
						Judge: "opus[low]", Seed: "haiku[low]",
						MaxBounces: intPtr(2), HardMaxBounces: 3, AutoAccept: true,
						Split: false,
					},
					Parts:     PartsConfig{Depth: "light", Max: 6, Model: "opus[medium]", Writer: "opus[medium]", Chair: "opus[medium]"},
					PlanAhead: PlanAheadConfig{CheckModel: "", SnapshotWaitMin: 60, RealignCap: 8},
					GateFixer: "opus[high]",
				}
			},
			check: func(t *testing.T, c Config) {
				if caps := c.Caps(PerchPlan); caps.Soft != 2 || caps.SoftKey != "plan.max_bounces" || caps.Hard != 3 || caps.HardKey != "plan.hard_max_bounces" {
					t.Errorf("Caps(PerchPlan) = %+v; want the plan perch's own budget and hard cap", caps)
				}
			},
		},
		{
			name:             "LoadTapestryConfig's plan budget wins over the run-wide one",
			loader:           loadTapestry,
			hubBase:          "review: {max_bounces: 4}\n",
			tapestryContents: "plan: {max_bounces: 2}\n",
			mutate:           func(c *Config) { c.Review.MaxBounces = 4 },
			wantTapestry:     func(c *TapestryConfig) { c.Plan.MaxBounces = intPtr(2) },
			wantSoft:         map[Perch]int{PerchPlan: 2},
		},
		{
			name:             "LoadTapestryConfig with no plan budget takes the run-wide one",
			loader:           loadTapestry,
			hubBase:          "review: {max_bounces: 4}\n",
			tapestryContents: "plan: {}\n",
			mutate:           func(c *Config) { c.Review.MaxBounces = 4 },
			wantSoft:         map[Perch]int{PerchPlan: 4},
		},
		{
			name:         "LoadTapestryConfig reads an empty plan.gate_fixer as the fixer off",
			loader:       loadTapestry,
			tapestry:     map[string]string{"plan.gate_fixer": `""`},
			wantTapestry: func(c *TapestryConfig) { c.Plan.GateFixer = "" },
		},
		{
			name:     "LoadTapestryConfig reads the assistant lists per round",
			loader:   loadTapestry,
			tapestry: map[string]string{"plan.assist_reviewer_model": `["luna[low]", ""]`, "plan.assist_reviewer_fan": `["full", ""]`},
			wantTapestry: func(c *TapestryConfig) {
				c.Plan.AssistReviewerModel, c.Plan.AssistReviewerFan = burlerengine.ModelSpecList{"luna[low]", ""}, lenses.FanList{"full", ""}
			},
		},
		{
			name:         "a null plan budget, a zero hard cap and empty lists, judge and seed take loom.yaml's",
			loader:       loadTapestry,
			values:       map[string]string{"review.max_bounces": "5", "review.hard_max_bounces": "6"},
			tapestry:     map[string]string{"plan.reviewer_model": `""`},
			mutate:       func(c *Config) { c.Review.MaxBounces, c.Review.HardMaxBounces = 5, 6 },
			wantTapestry: func(c *TapestryConfig) { c.Plan.ReviewerModel = burlerengine.ModelSpecList{""} },
			check:        checkPlanTakesSharedValues,
		},
		{
			name:     "a set parts.chair_timeout_min loads with a zero plan.timeout_min",
			loader:   loadTapestry,
			tapestry: map[string]string{"plan.timeout_min": "0", "parts.chair_timeout_min": "30"},
			wantTapestry: func(c *TapestryConfig) {
				c.Plan.TimeoutMin, c.Parts.ChairTimeoutMin = 0, intPtr(30)
			},
		},
		{
			name:     "a set parts.chair_timeout_min loads above a set plan.timeout_min",
			loader:   loadTapestry,
			tapestry: map[string]string{"plan.timeout_min": "60", "parts.chair_timeout_min": "61"},
			wantTapestry: func(c *TapestryConfig) {
				c.Plan.TimeoutMin, c.Parts.ChairTimeoutMin = 60, intPtr(61)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			baseDir := t.TempDir()
			dirs := configengine.Dirs{Anchor: baseDir}
			switch {
			case tt.hubBase != "" || tt.hubMotif != "":
				dirs.Board = t.TempDir()
				hubLoom := tt.hubBase
				if hubLoom == "" {
					hubLoom = ConfigTemplate()
				}
				seedLoomConfig(t, dirs.Board, hubLoom)
				if tt.hubMotif != "" {
					seedModuleConfig(t, dirs.Board, "motif", tt.hubMotif)
				}
			case tt.contents != "":
				seedLoomConfig(t, baseDir, tt.contents)
				if tt.motifContents != "" {
					seedModuleConfig(t, baseDir, "motif", tt.motifContents)
				}
			default:
				seedConfigsWith(t, baseDir, tt.values)
			}
			if tt.lensesYAML != "" {
				seedModuleConfig(t, baseDir, "lenses", tt.lensesYAML)
			}
			if tt.loader == loadTapestry {
				contents := tt.tapestryContents
				if contents == "" {
					contents = templateWith(t, TapestryConfigTemplate(), tt.tapestry)
				}
				seedModuleConfig(t, baseDir, "arras", contents)
				if dirs.Board != "" {
					seedModuleConfig(t, dirs.Board, "arras", "")
				}
			}

			want := templateLoad
			if tt.mutate != nil {
				tt.mutate(&want)
			}

			got, err := LoadConfig(dirs, "loom")
			if err != nil {
				t.Fatalf("LoadConfig(%q, \"loom\") = _, %v; want nil error", baseDir, err)
			}
			switch tt.loader {
			case loadMotif:
				motif, err := LoadMotifConfig(dirs, "motif")
				if err != nil {
					t.Fatalf("LoadMotifConfig() = _, %v; want nil error", err)
				}
				got.Discussion = motif.Discussion
			case loadTapestry:
				if !reflect.DeepEqual(got.Plan, PlanConfig{}) || !reflect.DeepEqual(got.Parts, PartsConfig{}) {
					t.Errorf("LoadConfig() plan and parts areas = %+v/%+v; want the zero values, since loom.yaml never reads arras.yaml", got.Plan, got.Parts)
				}
				tapestry, err := LoadTapestryConfig(dirs, "arras")
				if err != nil {
					t.Fatalf("LoadTapestryConfig() = _, %v; want nil error", err)
				}
				wantTapestry := templateTapestry
				if tt.wantTapestry != nil {
					tt.wantTapestry(&wantTapestry)
				}
				if !reflect.DeepEqual(tapestry, wantTapestry) {
					t.Errorf("LoadTapestryConfig() = %+v; want %+v", tapestry, wantTapestry)
				}
				got = got.WithTapestry(tapestry)
				want.Plan, want.Parts = wantTapestry.Plan, wantTapestry.Parts
			}
			if tt.check != nil {
				tt.check(t, got)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("LoadConfig() = %+v; want %+v", got, want)
			}
			for perch, soft := range tt.wantSoft {
				if resolved := got.Caps(perch).Soft; resolved != soft {
					t.Errorf("Caps(%s).Soft = %d; want %d", perch, resolved, soft)
				}
			}
		})
	}

	t.Run("the timeout accessors resolve against the effective plan timeout", func(t *testing.T) {
		t.Parallel()
		const runTimeout = 90 * time.Minute
		tests := []struct {
			name         string
			planMin      int
			chairMin     *int
			wantPlan     time.Duration
			wantChair    time.Duration
			wantChairErr bool
		}{
			{name: "a set plan timeout and an unset chair", planMin: 60, wantPlan: 60 * time.Minute, wantChair: 120 * time.Minute},
			{name: "a zero plan timeout defers to the run timeout", planMin: 0, wantPlan: runTimeout, wantChair: 2 * runTimeout},
			{name: "a set chair above the effective plan timeout", planMin: 60, chairMin: intPtr(200), wantPlan: 60 * time.Minute, wantChair: 200 * time.Minute},
			{name: "a set chair not above the run timeout under a zero plan timeout", planMin: 0, chairMin: intPtr(90), wantPlan: runTimeout, wantChairErr: true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				cfg := Config{Plan: PlanConfig{TimeoutMin: tt.planMin}, Parts: PartsConfig{ChairTimeoutMin: tt.chairMin}}
				if got := cfg.PlanTimeout(runTimeout); got != tt.wantPlan {
					t.Errorf("PlanTimeout(%s) = %s; want %s", runTimeout, got, tt.wantPlan)
				}
				got, err := cfg.PartsChairTimeout(runTimeout)
				if tt.wantChairErr {
					if err == nil || !strings.Contains(err.Error(), "parts.chair_timeout_min") {
						t.Errorf("PartsChairTimeout(%s) = %s, %v; want an error naming parts.chair_timeout_min", runTimeout, got, err)
					}
					return
				}
				if err != nil || got != tt.wantChair {
					t.Errorf("PartsChairTimeout(%s) = %s, %v; want %s, nil", runTimeout, got, err, tt.wantChair)
				}
			})
		}
	})
}

// checkPlanTakesSharedValues asserts that a plan perch with no values of its own runs on loom.yaml's shared ones.
func checkPlanTakesSharedValues(t *testing.T, cfg Config) {
	t.Helper()
	if caps := cfg.Caps(PerchPlan); caps.Soft != 5 || caps.SoftKey != "review.max_bounces" || caps.Hard != 6 || caps.HardKey != "review.hard_max_bounces" {
		t.Errorf("Caps(PerchPlan) = %+v; want review.max_bounces 5 and review.hard_max_bounces 6", caps)
	}

	reg, err := modelspec.LoadRegistry(configengine.Dirs{Anchor: t.TempDir()})
	if err != nil {
		t.Fatalf("modelspec.LoadRegistry() = _, %v; want nil error", err)
	}
	review, err := ResolveReview(cfg, reg)
	if err != nil {
		t.Fatalf("ResolveReview() = _, %v; want nil error", err)
	}
	if review.PlanKeys != sharedSegmentKeys {
		t.Errorf("ResolveReview().PlanKeys = %+v; want the shared keys %+v", review.PlanKeys, sharedSegmentKeys)
	}
	if !reflect.DeepEqual(review.Plan, review.Models) {
		t.Errorf("ResolveReview().Plan = %+v; want the shared lists %+v", review.Plan, review.Models)
	}

	judge, err := ResolveJudge(cfg, reg)
	if err != nil {
		t.Fatalf("ResolveJudge() = _, %v; want nil error", err)
	}
	sharedJudge, err := resolveKeyedModelChoice("review.judge", cfg.Review.Judge, reg)
	if err != nil {
		t.Fatalf("resolveKeyedModelChoice() = _, %v; want nil error", err)
	}
	if judge.Plan.Judge != sharedJudge || judge.Plan.Seed != sharedJudge {
		t.Errorf("ResolveJudge().Plan = %+v; want loom.yaml's judge %+v for both passes", judge.Plan, sharedJudge)
	}
}

// writeLocalLoomConfig writes contents as anchor's local loom override and returns its path.
func writeLocalLoomConfig(t *testing.T, anchor, contents string) string {
	t.Helper()
	return writeLocalConfig(t, anchor, "loom", contents)
}

// writeLocalConfig writes contents as anchor's local override of module and returns its path.
// anchor gets an empty _lym/config/ so the layered load sees an initialised worktree.
func writeLocalConfig(t *testing.T, anchor, module, contents string) string {
	t.Helper()
	for _, dir := range []string{configengine.ConfigDir(anchor), configengine.ScratchDir(anchor)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v; want nil", dir, err)
		}
	}
	localPath := configengine.LocalFile(anchor, module)
	if err := os.WriteFile(localPath, []byte(contents), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", localPath, err)
	}
	return localPath
}

// TestLoadConfig_Refuses verifies that each invalid config is refused at load time, naming the offending key.
// The refused cases are an ungrammatical model-spec, which would otherwise reach a producer's spawn site;
// a review key below one, refused with the way forward, since zero does not defer to shuttle for it;
// a negative timeout, which would otherwise surface only when the producer it governs first spawns;
// and a set fan key beside an unparseable lenses.yaml.
func TestLoadConfig_Refuses(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const positiveIntegerForward = "set it to a positive integer in loom.yaml"
	tests := []struct {
		name       string
		key        string
		value      string
		wantIn     []string
		lensesYAML string
	}{
		{"malformed discussion spec", "discussion.model", `"opus[effort"`, nil, ""},
		{"malformed raddle spec", "raddle.model", `"opus[effort"`, []string{`config key "loom.raddle.model"`}, ""},
		{"empty subagent_model", "subagent_model", `""`, []string{"must not be empty", "lym config loom --set subagent_model=sonnet"}, ""},
		{"malformed review.reviewer_model spec", "review.reviewer_model", `"opus[effort"`, []string{"entry 1", "a non-empty list of model-specs"}, ""},
		{"malformed review.fixer_model spec", "review.fixer_model", `"opus[effort"`, []string{"entry 1", "a non-empty list of model-specs"}, ""},
		{"malformed later review.reviewer_model entry", "review.reviewer_model", `["sonnet[low]", "opus[effort"]`, []string{"entry 2", "a non-empty list of model-specs"}, ""},
		{"empty review.reviewer_model list", "review.reviewer_model", "[]", []string{"empty", "a non-empty list of model-specs"}, ""},
		{"empty review.fixer_model list", "review.fixer_model", "[]", []string{"empty", "a non-empty list of model-specs"}, ""},
		{"malformed discussion.reviewer_model spec", "discussion.reviewer_model", `"opus[effort"`, []string{"entry 1", "a non-empty list of model-specs"}, ""},
		{"malformed discussion.fixer_model spec", "discussion.fixer_model", `"opus[effort"`, []string{"entry 1", "a non-empty list of model-specs"}, ""},
		{"malformed code.reviewer_model spec", "code.reviewer_model", `"opus[effort"`, []string{"entry 1", "a non-empty list of model-specs"}, ""},
		{"malformed later code.fixer_model entry", "code.fixer_model", `["sonnet[low]", "opus[effort"]`, []string{"entry 2", "a non-empty list of model-specs"}, ""},
		{"malformed discussion.assist_reviewer_model entry", "discussion.assist_reviewer_model", `"opus[effort"`, []string{`config key "motif.discussion.assist_reviewer_model" entry 1`, "no assistant that round"}, ""},
		{"malformed later code.assist_reviewer_model entry", "code.assist_reviewer_model", `["luna[low]", "opus[effort"]`, []string{`config key "loom.code.assist_reviewer_model" entry 2`, "no assistant that round"}, ""},
		{"malformed entry after an empty one", "discussion.assist_reviewer_model", `["", "opus[effort"]`, []string{"entry 2"}, ""},
		{"unknown discussion.assist_reviewer_fan", "discussion.assist_reviewer_fan", "nosuchfan", []string{`"nosuchfan"`, "known fans: ", "entry 1"}, ""},
		{"negative review.assist_reviewer_timeout_min", "review.assist_reviewer_timeout_min", "-1", []string{"must not be negative"}, ""},
		{"unknown discussion.reviewer_fan", "discussion.reviewer_fan", "nosuchfan", []string{`"nosuchfan"`, "known fans: ", "standard", "entry 1", `set the entry to ""`}, ""},
		{"unknown second discussion.fixer_fan entry", "discussion.fixer_fan", `["", nosuchfan]`, []string{"entry 2", `"nosuchfan"`, "known fans: ", "define the fan in lenses.yaml", `set the entry to ""`}, ""},
		{"empty discussion.reviewer_fan list", "discussion.reviewer_fan", "[]", []string{"the list is empty", `write ""`}, ""},
		{"empty discussion.fixer_fan list", "discussion.fixer_fan", "[]", []string{"the list is empty", `write ""`}, ""},
		{"unknown code.reviewer_fan", "code.reviewer_fan", "nosuchfan", []string{`config key "loom.code.reviewer_fan" entry 1`, `"nosuchfan"`, "known fans: ", `set the entry to ""`}, ""},
		{"mapping code.fixer_fan value", "code.fixer_fan", "{model: opus}", []string{`config key "loom.code.fixer_fan"`, "neither a fan name nor a list of fan names"}, ""},
		{"mapping discussion.fixer_fan value", "discussion.fixer_fan", "{model: opus}", []string{"line ", "neither a fan name nor a list of fan names", "a list of fan names"}, ""},
		{"set discussion.reviewer_fan with a malformed lenses.yaml", "discussion.reviewer_fan", "standard", []string{"lenses: config file ", "parse doc YAML", "fix lenses.yaml, or set the key to empty"}, malformedLensesYAML},
		{"string discussion.advisors entry", "discussion.advisors", `["sonnet[high]"]`, []string{"entry 1", advisorEntryWayForward}, ""},
		{"string discussion.advisors entry after a mapping", "discussion.advisors", `[{name: critic, model: "sonnet[high]"}, "sonnet[low]"]`, []string{"entry 2", advisorEntryWayForward}, ""},
		{"blank discussion.advisors name", "discussion.advisors", `[{name: "", model: "sonnet[high]"}]`, []string{"entry 1", "missing or blank", advisorWayForward}, ""},
		{"discussion.advisors entry without a name", "discussion.advisors", `[{model: "sonnet[high]"}]`, []string{"entry 1", "missing or blank", advisorWayForward}, ""},
		{"duplicate discussion.advisors name", "discussion.advisors", `[{name: critic, model: "sonnet[high]"}, {name: critic, model: "sonnet[low]"}]`, []string{"entry 2", `"critic"`, "repeats entry 1", advisorWayForward}, ""},
		{"numeric discussion.advisors name", "discussion.advisors", `[{name: "2", model: "sonnet[high]"}]`, []string{"entry 1", `"2"`, "no seat name", advisorWayForward}, ""},
		{"malformed discussion.advisors model", "discussion.advisors", `[{name: critic, model: "opus[effort"}]`, []string{"entry 1", advisorWayForward}, ""},
		{"discussion.advisors entry without a model", "discussion.advisors", `[{name: critic}]`, []string{"entry 1", advisorWayForward}, ""},
		{"unknown discussion.advisors alias", "discussion.advisors", `[{name: critic, model: "sonnet[high]"}, {name: skeptic, model: ghost}]`, []string{"entry 2", "ghost", advisorWayForward}, ""},
		{"mapping discussion.advisors value", "discussion.advisors", "{model: opus}", []string{"line ", advisorWayForward}, ""},
		{"scalar discussion.advisors value", "discussion.advisors", `"sonnet[high]"`, []string{"line ", advisorWayForward}, ""},
		{"mapping review.reviewer_model value", "review.reviewer_model", "{model: opus}", []string{"a non-empty list of model-specs"}, ""},
		{"mapping inside a review.fixer_model list", "review.fixer_model", "[{model: opus}]", []string{"a non-empty list of model-specs"}, ""},
		{"malformed judge spec", "review.judge", `"sonnet[medium"`, nil, ""},
		{"malformed seed spec", "review.seed", `"opus[effort"`, nil, ""},
		{"malformed discussion.judge spec", "discussion.judge", `"opus[effort"`, nil, ""},
		{"malformed code.judge spec", "code.judge", `"opus[effort"`, nil, ""},
		{"malformed discussion.seed spec", "discussion.seed", `"opus[effort"`, nil, ""},
		{"malformed code.seed spec", "code.seed", `"opus[effort"`, nil, ""},
		{"malformed discussion.gate_fixer spec", "discussion.gate_fixer", `"opus[effort"`, []string{"lym config motif"}, ""},
		{"malformed friction spec", "friction.model", `"opus[effort"`, nil, ""},
		{"malformed driver spec", "driver", `"opus[effort"`, nil, ""},
		{"zero review.circling_checkpoint", "review.circling_checkpoint", "0", []string{positiveIntegerForward}, ""},
		{"negative review.circling_checkpoint", "review.circling_checkpoint", "-1", []string{positiveIntegerForward}, ""},
		{"negative review.stalemate_rounds", "review.stalemate_rounds", "-1", []string{"must not be negative", "set it to 0 to turn the check off", "lym config loom --set review.stalemate_rounds=<n>", "in the task worktree"}, ""},
		{"zero discussion.review_parent_timeout_min", "discussion.review_parent_timeout_min", "0", []string{"must be at least 1", "set it to a positive integer in motif.yaml"}, ""},
		{"negative discussion.review_parent_timeout_min", "discussion.review_parent_timeout_min", "-1", []string{"must be at least 1", "set it to a positive integer in motif.yaml"}, ""},
		{"zero code.review_parent_timeout_min", "code.review_parent_timeout_min", "0", []string{"must be at least 1", positiveIntegerForward}, ""},
		{"zero friction.reflect_every", "friction.reflect_every", "0", []string{"must be at least 1", positiveIntegerForward}, ""},
		{"negative review.max_bounces", "review.max_bounces", "-1", []string{"must not be negative", "set it to 0 for no review round, or to a positive integer"}, ""},
		{"negative discussion.max_bounces", "discussion.max_bounces", "-1", []string{"must not be negative", "set it to 0 for no review round, to a positive integer, or to null to take loom.review.max_bounces"}, ""},
		{"negative code.max_bounces", "code.max_bounces", "-1", []string{"must not be negative", "or to null to take loom.review.max_bounces"}, ""},
		{"negative review.amend_max_bounces", "review.amend_max_bounces", "-1", []string{"must not be negative", "set it to 0 to settle every amendment with no review round", "lym config loom --set review.amend_max_bounces=<n>", `lym loom resume`}, ""},
		{"zero review.hard_max_bounces", "review.hard_max_bounces", "0", []string{"must be at least 1", "lym config loom --set review.hard_max_bounces=<n>", `lym loom resume`}, ""},
		{"negative discussion.hard_max_bounces", "discussion.hard_max_bounces", "-1", []string{"set it to 0 to take loom.review.hard_max_bounces", "lym config motif --set discussion.hard_max_bounces=<n>", `lym loom resume`}, ""},
		{"negative code.hard_max_bounces", "code.hard_max_bounces", "-1", []string{"set it to 0 to take loom.review.hard_max_bounces", "lym config loom --set code.hard_max_bounces=<n>", `lym loom resume`}, ""},
		{"review.max_bounces above the default hard cap", "review.max_bounces", "5", []string{"review.hard_max_bounces", "lym config loom --set review.hard_max_bounces=<n>", "in the task worktree", `lym loom resume`}, ""},
		{"code.max_bounces above the default hard cap", "code.max_bounces", "5", []string{"review.hard_max_bounces", "code.max_bounces"}, ""},
		{"negative discussion timeout", "discussion.timeout_min", "-1", []string{"must not be negative"}, ""},
		{"negative review timeout", "review.timeout_min", "-1", []string{"must not be negative"}, ""},
		{"negative friction timeout", "friction.timeout_min", "-1", []string{"must not be negative"}, ""},
		{"a hard cap below the soft cap", "review.hard_max_bounces", "2", []string{"review.max_bounces"}, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeLoomConfigWithKey(t, dir, tt.key, tt.value)
			if tt.lensesYAML != "" {
				seedModuleConfig(t, dir, "lenses", tt.lensesYAML)
			}

			_, err := LoadConfig(configengine.Dirs{Anchor: dir}, "loom")
			if err == nil {
				t.Fatalf("LoadConfig() error = nil; want a refusal for %s: %s", tt.key, tt.value)
			}
			for _, want := range append([]string{tt.key}, tt.wantIn...) {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("LoadConfig() error = %q; want it to contain %q", err.Error(), want)
				}
			}
		})
	}

	t.Run("an old key name in each file layer is judged by the move table", func(t *testing.T) {
		t.Parallel()
		movedNames := []string{"loom.code_max_bounces", "loom.code.max_bounces"}
		layers := []struct {
			name     string
			layer    configengine.Layer
			document string
			// wantIn is empty for a document that loads.
			wantIn []string
		}{
			{"an old key in the hub base file", configengine.LayerDefault, "code_max_bounces: 2\n", append([]string{`lym config reconcile --layer default --apply`}, movedNames...)},
			{"an old key in the worktree file", configengine.LayerWorktree, "code_max_bounces: 2\n", append([]string{`run "lym config reconcile --apply" in this worktree`}, movedNames...)},
			{"an old key in the local file", configengine.LayerLocal, "code_max_bounces: 2\n", append([]string{`run "lym config reconcile --apply" in this worktree`}, movedNames...)},
			{"a discussion block in the local file is refused naming its motif path", configengine.LayerLocal, "discussion: {max_bounces: 1}\n", []string{"motif.discussion.max_bounces", "lym config reconcile --apply"}},
			{"a guarded discussion key in the local file is refused naming its motif path", configengine.LayerLocal, "discussion: {reviewer_fan: \"\"}\n", []string{"motif.discussion.reviewer_fan"}},
			{"a flat discussion key in the local file is refused naming its motif path", configengine.LayerLocal, "discussion_max_bounces: 1\n", []string{"motif.discussion.max_bounces"}},
			{"a plan key stays retired and names its arras path", configengine.LayerLocal, "plan_max_bounces: 1\n", []string{"arras.plan.max_bounces"}},
		}
		for _, tt := range layers {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				board, anchor := t.TempDir(), t.TempDir()
				seedLoomConfig(t, board, ConfigTemplate())
				switch tt.layer {
				case configengine.LayerDefault:
					seedLoomConfig(t, board, tt.document)
				case configengine.LayerWorktree:
					seedLoomConfig(t, anchor, tt.document)
				case configengine.LayerLocal:
					writeLocalLoomConfig(t, anchor, tt.document)
				}

				_, err := LoadConfig(configengine.Dirs{Anchor: anchor, Board: board}, "loom")
				if len(tt.wantIn) == 0 {
					if err != nil {
						t.Fatalf("LoadConfig() error = %v; want nil", err)
					}
					return
				}
				if err == nil {
					t.Fatalf("LoadConfig() error = nil; want a refusal holding %q", tt.wantIn)
				}
				for _, want := range tt.wantIn {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("LoadConfig() error = %q; want it to contain %q", err.Error(), want)
					}
				}
			})
		}
	})

	t.Run("a mapping discussion.advisors value names no entry index", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeLoomConfigWithKey(t, dir, "discussion.advisors", "{model: opus}")

		_, err := LoadConfig(configengine.Dirs{Anchor: dir}, "loom")
		if err == nil || strings.Contains(err.Error(), "entry") {
			t.Errorf("LoadConfig() error = %v; want a refusal that names no entry", err)
		}
	})

	t.Run("a malformed models.yaml refuses advisors and is never read for none", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeLoomConfigWithKey(t, dir, "discussion.advisors", `[{name: critic, model: "sonnet[high]"}]`)
		modelsPath := filepath.Join(dir, "_lym", "config", "models.yaml")
		if err := os.WriteFile(modelsPath, []byte("sonnet: [unclosed\n"), 0o644); err != nil {
			t.Fatalf("WriteFile(%q) = %v; want nil", modelsPath, err)
		}

		_, err := LoadConfig(configengine.Dirs{Anchor: dir}, "loom")
		if err == nil {
			t.Fatal("LoadConfig() error = nil; want the models.yaml refusal for discussion.advisors")
		}
		for _, want := range []string{"discussion.advisors", "fix models.yaml, or set the key to an empty list for no advisors"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("LoadConfig() error = %q; want it to contain %q", err.Error(), want)
			}
		}

		writeLoomConfigWithKey(t, dir, "discussion.advisors", "[]")
		if _, err := LoadConfig(configengine.Dirs{Anchor: dir}, "loom"); err != nil {
			t.Errorf("LoadConfig() with no advisors and a malformed models.yaml = %v; want nil", err)
		}
	})

	t.Run("an uninitialized worktree yields the recovery hint", func(t *testing.T) {
		t.Parallel()
		const want = `not initialized here; run "lym fabric reconcile"; a session lym refuses the verb from reports status: FAILED and the orch runs it`
		for _, tt := range []struct{ name, anchorRel string }{
			{"unanchored", "."},
			{"subpath-anchored", filepath.Join("sub", "dir")},
		} {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				anchor := filepath.Join(t.TempDir(), tt.anchorRel)
				if err := os.MkdirAll(anchor, 0o755); err != nil {
					t.Fatalf("MkdirAll(%q) = %v; want nil", anchor, err)
				}

				_, err := LoadConfig(configengine.Dirs{Anchor: anchor}, "loom")
				if err == nil || err.Error() != want {
					t.Errorf("LoadConfig() error = %v; want %q", err, want)
				}
			})
		}
	})

	// A row is a LoadTapestryConfig case unless module names motif.
	refusals := []struct {
		name   string
		module string
		loom   map[string]string
		key    string
		value  string
		local  string
		noLoom bool
		wantIn []string
	}{
		{name: "negative motif budget", module: MotifModule, key: "discussion.max_bounces", value: "-1", wantIn: []string{"motif.discussion.max_bounces", "must not be negative"}},
		{name: "motif advisor entry that is no mapping", module: MotifModule, key: "discussion.advisors", value: `["sonnet[high]"]`, wantIn: []string{"motif.discussion.advisors", "entry 1"}},
		{name: "an old arras key name in a local file", local: "part_writer: opus\n", wantIn: []string{"arras.parts.writer"}},
		{name: "arras with an unreadable loom.yaml", noLoom: true},
		{name: "malformed plan spec", key: "plan.model", value: `"opus[effort"`},
		{name: "malformed plan.reviewer_model spec", key: "plan.reviewer_model", value: `"opus[effort"`, wantIn: []string{"entry 1", "a non-empty list of model-specs"}},
		{name: "malformed plan.fixer_model spec", key: "plan.fixer_model", value: `"opus[effort"`, wantIn: []string{"entry 1", "a non-empty list of model-specs"}},
		{name: "malformed plan.assist_reviewer_model spec", key: "plan.assist_reviewer_model", value: `"opus[effort"`, wantIn: []string{"entry 1", "no assistant that round"}},
		{name: "malformed later plan.assist_reviewer_model entry", key: "plan.assist_reviewer_model", value: `["luna[low]", "opus[effort"]`, wantIn: []string{"entry 2", "no assistant that round"}},
		{name: "unknown plan.assist_reviewer_fan", key: "plan.assist_reviewer_fan", value: "nosuchfan", wantIn: []string{`"nosuchfan"`, "known fans: ", "entry 1"}},
		{name: "unknown plan.reviewer_fan", key: "plan.reviewer_fan", value: "nosuchfan", wantIn: []string{`"nosuchfan"`, "known fans: ", "full", "entry 1", `set the entry to ""`}},
		{name: "empty plan.reviewer_fan list", key: "plan.reviewer_fan", value: "[]", wantIn: []string{"the list is empty", `write ""`}},
		{name: "empty plan.fixer_fan list", key: "plan.fixer_fan", value: "[]", wantIn: []string{"the list is empty", `write ""`}},
		{name: "mapping inside a plan.reviewer_fan list", key: "plan.reviewer_fan", value: "[full, {model: opus}]", wantIn: []string{"line ", "neither a fan name nor a list of fan names", "a list of fan names"}},
		{name: "malformed plan.gate_fixer spec", key: "plan.gate_fixer", value: `"opus[effort"`, wantIn: []string{"lym config arras"}},
		{name: "malformed gate_fixer spec", key: "gate_fixer", value: `"opus[effort"`, wantIn: []string{"arras.gate_fixer", "lym config arras"}},
		{name: "malformed plan.judge spec", key: "plan.judge", value: `"opus[effort"`},
		{name: "malformed plan.seed spec", key: "plan.seed", value: `"opus[effort"`},
		{name: "negative plan.max_bounces", key: "plan.max_bounces", value: "-1", wantIn: []string{"must not be negative", "or to null to take loom.review.max_bounces"}},
		{name: "negative plan.hard_max_bounces", key: "plan.hard_max_bounces", value: "-1", wantIn: []string{"set it to 0 to take loom.review.hard_max_bounces", "lym config arras --set plan.hard_max_bounces=<n>", `lym loom resume`}},
		{name: "negative plan.timeout_min", key: "plan.timeout_min", value: "-1", wantIn: []string{"must not be negative"}},
		{name: "malformed parts spec", key: "parts.model", value: `"opus[effort"`},
		{name: "malformed parts.writer spec", key: "parts.writer", value: `"opus[effort"`},
		{name: "malformed parts.chair spec", key: "parts.chair", value: `"opus[effort"`},
		{name: "unknown parts.depth", key: "parts.depth", value: "deep", wantIn: []string{"light", "medium"}},
		{name: "zero parts.max", key: "parts.max", value: "0", wantIn: []string{"set it to 1 or more"}},
		{name: "malformed plan_ahead.check_model spec", key: "plan_ahead.check_model", value: `"opus[effort"`, wantIn: []string{"lym config arras", "arras.plan.reviewer_model"}},
		{name: "zero plan_ahead.snapshot_wait_min", key: "plan_ahead.snapshot_wait_min", value: "0", wantIn: []string{"arras.plan_ahead.snapshot_wait_min", "set it to 1 or more"}},
		{name: "zero plan_ahead.realign_cap", key: "plan_ahead.realign_cap", value: "0", wantIn: []string{"arras.plan_ahead.realign_cap", "set it to 1 or more"}},
		{name: "parts.chair_timeout_min not above plan.timeout_min", key: "parts.chair_timeout_min", value: "120", wantIn: []string{"120", "not above arras.plan.timeout_min", "set it above that key", "null"}},
		{
			name: "plan.hard_max_bounces below the budget inherited from loom.yaml",
			loom: map[string]string{"review.max_bounces": "5", "review.hard_max_bounces": "6"},
			key:  "plan.hard_max_bounces", value: "2",
			wantIn: []string{"resolved hard cap 2", `"loom.review.max_bounces"'s resolved soft cap 5`, "lym config arras --set plan.hard_max_bounces=<n>", "lym config loom --set review.max_bounces=<n>"},
		},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			module, template := ArrasModule, TapestryConfigTemplate()
			if tt.module == MotifModule {
				module, template = MotifModule, MotifConfigTemplate()
			}
			dir := t.TempDir()
			if !tt.noLoom {
				seedLoomConfig(t, dir, loomTemplateWith(t, tt.loom))
			}
			values, wantIn := map[string]string{}, tt.wantIn
			if tt.key != "" {
				values[tt.key] = tt.value
				wantIn = append([]string{module, tt.key}, wantIn...)
			}
			seedModuleConfig(t, dir, module, templateWith(t, template, values))
			if tt.local != "" {
				writeLocalConfig(t, dir, module, tt.local)
			}

			dirs := configengine.Dirs{Anchor: dir}
			var err error
			if module == MotifModule {
				_, err = LoadMotifConfig(dirs, module)
			} else {
				_, err = LoadTapestryConfig(dirs, module)
			}
			if err == nil {
				t.Fatalf("loading %s error = nil; want a refusal for %s: %s", module, tt.key, tt.value)
			}
			for _, want := range wantIn {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("loading %s error = %q; want it to contain %q", module, err.Error(), want)
				}
			}
		})
	}
}

// TestLoomDriverLogAndBootstrapLock covers LoomDriverLog and LoomBootstrapLock.
// It runs each at an unanchored and at a subpath-anchored *lymcwd.Location, hand-built rather than spawned.
//
// It also checks that LoomBootstrapLock differs from shedrun's StatusLock and RunLock.
// Each is computed for the same location and shedrun.SelfRunID.
//
// LoomScratchDir names the directory the driver log and the bootstrap lock share, so the three never drift apart.
// That directory is loom's own scratch tree under .lym/loom/.
// It is distinct from the run directory's .lym/shed/<runID>/ mirror, which shedrun.ScratchDir names.
func TestLoomDriverLogAndBootstrapLock(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name      string
		anchorRel string
	}{
		{"unanchored", "."},
		{"subpath-anchored", filepath.Join("sub", "dir")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			l := &lymcwd.Location{
				HubPath:      filepath.Join("home", "user", "repo-LYMHUB"),
				WorktreeName: "repo",
				AnchorRel:    tt.anchorRel,
			}

			wantDriverLog := filepath.Join(l.AnchorPath(), lymdirs.DotLymDirName, "loom", "driver.log")
			if got := LoomDriverLog(l); got != wantDriverLog {
				t.Errorf("LoomDriverLog() = %q; want %q", got, wantDriverLog)
			}

			wantBootstrapLock := filepath.Join(l.AnchorPath(), lymdirs.DotLymDirName, "loom", "bootstrap.lock")
			if got := LoomBootstrapLock(l); got != wantBootstrapLock {
				t.Errorf("LoomBootstrapLock() = %q; want %q", got, wantBootstrapLock)
			}

			// Three distinct lock files is a correctness property, not a coincidence:
			// LoomBootstrapLock must never collide with the per-persist status lock or the whole-run lock.
			// Both of those live on shedrun's run directory.
			if got := LoomBootstrapLock(l); got == shedrun.StatusLock(l, shedrun.SelfRunID) {
				t.Errorf("LoomBootstrapLock() = %q; must differ from shedrun.StatusLock() = %q", got, shedrun.StatusLock(l, shedrun.SelfRunID))
			}
			if got := LoomBootstrapLock(l); got == shedrun.RunLock(l, shedrun.SelfRunID) {
				t.Errorf("LoomBootstrapLock() = %q; must differ from shedrun.RunLock() = %q", got, shedrun.RunLock(l, shedrun.SelfRunID))
			}

			got := LoomScratchDir(l)
			if want := filepath.Dir(LoomDriverLog(l)); got != want {
				t.Errorf("LoomScratchDir() = %q; want %q (filepath.Dir(LoomDriverLog()))", got, want)
			}
			if want := filepath.Dir(LoomBootstrapLock(l)); got != want {
				t.Errorf("LoomScratchDir() = %q; want %q (filepath.Dir(LoomBootstrapLock()))", got, want)
			}
			if got == shedrun.ScratchDir(l, shedrun.SelfRunID) {
				t.Errorf("LoomScratchDir() = %q; must differ from shedrun.ScratchDir() = %q", got, shedrun.ScratchDir(l, shedrun.SelfRunID))
			}
		})
	}
}

// TestLandingAndApprovalAccessors pins the landing directory, its commit-pathspec form and the decision record paths.
// The location is hand-built.
func TestLandingAndApprovalAccessors(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	l := &lymcwd.Location{
		HubPath:      filepath.Join("home", "user", "repo-LYMHUB"),
		WorktreeName: "repo",
	}

	if got, want := LandingDirRel(), filepath.Join("_lym", "landing"); got != want {
		t.Errorf("LandingDirRel() = %q; want %q", got, want)
	}
	if got, want := LandingDir(l), filepath.Join(l.AnchorPath(), "_lym", "landing"); got != want {
		t.Errorf("LandingDir() = %q; want %q", got, want)
	}
	if got, want := BeamLandingPath(l), filepath.Join(l.AnchorPath(), "_lym", "landing", "beam-landing.json"); got != want {
		t.Errorf("BeamLandingPath() = %q; want %q", got, want)
	}
	if got, want := BeamLandingLockPath(l), filepath.Join(l.AnchorPath(), ".lym", "locks", "_lym", "landing", "beam-landing.json.lock"); got != want || got == BeamLandingPath(l)+".lock" {
		t.Errorf("BeamLandingLockPath() = %q; want %q, never beside the tracked record", got, want)
	}
	if got, want := LoomReworkDirRel(), filepath.Join("_lym", "loom", "rework"); got != want {
		t.Errorf("LoomReworkDirRel() = %q; want %q", got, want)
	}
	if got, want := LoomReworkDir(l), filepath.Join(l.AnchorPath(), "_lym", "loom", "rework"); got != want {
		t.Errorf("LoomReworkDir() = %q; want %q", got, want)
	}

	if slug, ok := LandingCheckpointSlug(LandingCheckpointSubject("my-slug")); slug != "my-slug" || !ok {
		t.Errorf("LandingCheckpointSlug(LandingCheckpointSubject(my-slug)) = %q, %v; want my-slug, true", slug, ok)
	}
	for _, subject := range []string{"loom: run records checkpoint for landing ", "batten: Land -> running"} {
		if slug, ok := LandingCheckpointSlug(subject); ok || slug != "" {
			t.Errorf("LandingCheckpointSlug(%q) = %q, %v; want empty, false", subject, slug, ok)
		}
	}
}

// TestApplyCodeProfile pins that every Code-Review key a run profile block holds replaces the layered one.
// That includes a null soft cap.
// A key the block leaves out keeps its layered value.
// A value that is no bounce count is refused naming its key.
func TestApplyCodeProfile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dirs := configengine.Dirs{Anchor: t.TempDir()}
	two, five := 2, 5
	layered := Config{Code: CodeConfig{MaxBounces: &two, HardMaxBounces: 3, ReviewAskParent: true}}
	codeBlock := func(keys map[string]any) map[string]any {
		return map[string]any{"loom": map[string]any{"code": keys}}
	}

	tests := []struct {
		name     string
		settings map[string]any
		want     Config
		wantErr  string
	}{
		{"both keys replace the layered budget", codeBlock(map[string]any{"max_bounces": 5, "hard_max_bounces": 6}), Config{Code: CodeConfig{MaxBounces: &five, HardMaxBounces: 6, ReviewAskParent: true}}, ""},
		{"a null soft cap replaces the layered one", codeBlock(map[string]any{"max_bounces": nil}), Config{Code: CodeConfig{HardMaxBounces: 3, ReviewAskParent: true}}, ""},
		{"the hard cap alone keeps the layered soft cap", codeBlock(map[string]any{"hard_max_bounces": 1}), Config{Code: CodeConfig{MaxBounces: &two, HardMaxBounces: 1, ReviewAskParent: true}}, ""},
		{
			"the reviewer model and fan replace the layered ones",
			codeBlock(map[string]any{"reviewer_model": "opus[medium]", "reviewer_fan": []any{"review-code", ""}}),
			Config{Code: CodeConfig{MaxBounces: &two, HardMaxBounces: 3, ReviewAskParent: true, ReviewerModel: burlerengine.ModelSpecList{"opus[medium]"}, ReviewerFan: lenses.FanList{"review-code", ""}}},
			"",
		},
		{"a block without the keys keeps the layered budget", map[string]any{"darn": map[string]any{"writer": "sonnet"}}, layered, ""},
		{"an unknown key is refused", codeBlock(map[string]any{"reviewr_fan": ""}), Config{}, "loom.code.reviewr_fan: yaml: unmarshal errors:\n  line 1: field reviewr_fan not found in type loomengine.CodeConfig"},
		{"a model entry that is no model-spec is refused", codeBlock(map[string]any{"reviewer_model": "bad spec"}), Config{}, `loom.code.reviewer_model entry 1: modelspec: whitespace character ' ' at position 3 in spec "bad spec"`},
		{"a reviewer model list with an empty entry is refused", codeBlock(map[string]any{"reviewer_model": []any{"opus", ""}}), Config{}, "loom.code.reviewer_model entry 2: modelspec: empty spec string"},
		{
			"an undefined fan is refused",
			codeBlock(map[string]any{"reviewer_fan": "no-such-fan"}),
			Config{},
			`loom.code.reviewer_fan entry 1: lenses: unknown fan "no-such-fan" (known fans: discussion, fix-code, fix-discussion, fix-plan, full, plan, review-code, review-discussion, review-plan, standard, twill-discussion, twill-plan)`,
		},
		{"a parent review timeout below one is refused", codeBlock(map[string]any{"review_parent_timeout_min": 0}), Config{}, "loom.code.review_parent_timeout_min: must be at least 1, got 0"},
		{"a null parent review timeout keeps the layered value", codeBlock(map[string]any{"review_parent_timeout_min": nil}), layered, ""},
		{"a code area that is no mapping is refused", map[string]any{"loom": map[string]any{"code": 5}}, Config{}, "loom.code: want a mapping, got 5"},
		{"a negative soft cap is refused", codeBlock(map[string]any{"max_bounces": -1}), Config{}, "loom.code.max_bounces: want a non-negative integer or null, got -1"},
		{"a hard cap that is no integer is refused", codeBlock(map[string]any{"hard_max_bounces": "3"}), Config{}, `loom.code.hard_max_bounces: want a non-negative integer or null, got "3"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ApplyCodeProfile(dirs, layered, tt.settings)
			message := ""
			if err != nil {
				message = err.Error()
			}
			if message != tt.wantErr || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ApplyCodeProfile(dirs, layered, %v) = %+v, %q; want %+v, %q", tt.settings, got.Code, message, tt.want.Code, tt.wantErr)
			}
		})
	}
}

// TestConfigTemplate_ContainsEveryConfigYAMLTag reflects over Config, TapestryConfig and MotifConfig.
// Their areas are included.
// It asserts every yaml tag appears in its module's template, so a field without a template line fails here.
// A struct field with no matching template key is a silent hole, not a load error.
// This check guards against that.
//
//testtiming:keep pins that every Config, TapestryConfig and MotifConfig yaml tag has a template line, a reflection check no LoadConfig case makes
//lym:seam internal/loomengine#Config
//lym:seam internal/loomengine#TapestryConfig
//lym:seam internal/loomengine#MotifConfig
//lym:seam internal/loomengine#DiscussionConfig
//lym:seam internal/loomengine#CodeConfig
//lym:seam internal/loomengine#RaddleConfig
//lym:seam internal/loomengine#FrictionConfig
//lym:seam internal/loomengine#ReviewConfig
//lym:seam internal/loomengine#PlanConfig
//lym:seam internal/loomengine#PartsConfig
func TestConfigTemplate_ContainsEveryConfigYAMLTag(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	var check func(name string, typ reflect.Type, mapping map[string]any)
	check = func(name string, typ reflect.Type, mapping map[string]any) {
		for i := 0; i < typ.NumField(); i++ {
			field := typ.Field(i)
			tag := field.Tag.Get("yaml")
			if tag == "" {
				t.Fatalf("%s field %q has no yaml tag", name, field.Name)
			}
			// A "-" tag marks a Config field that arras.yaml or motif.yaml supplies, checked through its own config.
			if tag == "-" {
				continue
			}
			value, held := mapping[tag]
			if !held {
				t.Errorf("the %s template does not contain key %q for field %q", name, tag, field.Name)
				continue
			}
			if field.Type.Kind() == reflect.Struct {
				area, _ := value.(map[string]any)
				check(name+"."+field.Name, field.Type, area)
			}
		}
	}
	for _, tt := range []struct {
		name     string
		template string
		typ      reflect.Type
	}{
		{"Config", ConfigTemplate(), reflect.TypeOf(Config{})},
		{"TapestryConfig", TapestryConfigTemplate(), reflect.TypeOf(TapestryConfig{})},
		{"MotifConfig", MotifConfigTemplate(), reflect.TypeOf(MotifConfig{})},
	} {
		var template map[string]any
		if err := yaml.Unmarshal([]byte(tt.template), &template); err != nil {
			t.Fatalf("parse the %s template: %v", tt.name, err)
		}
		check(tt.name, tt.typ, template)
	}
}

// TestConfigTemplate_ImplementerDefaultsToWeaverAndAcceptsALocalValue pins the arras.implementer key.
// No config struct carries it, since the recipe reads it where it builds the Implementer row.
// arras.yaml's template defaults it to weaver.
// TapestryConfigSpec leaves it unguarded, so the local layer may set it.
func TestConfigTemplate_ImplementerDefaultsToWeaverAndAcceptsALocalValue(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	var template map[string]any
	if err := yaml.Unmarshal([]byte(TapestryConfigTemplate()), &template); err != nil {
		t.Fatalf("parse TapestryConfigTemplate(): %v", err)
	}
	if got := template["implementer"]; got != "weaver" {
		t.Errorf("TapestryConfigTemplate() implementer = %v; want weaver", got)
	}
	// CategoryNone is the zero Category, so a dropped entry reads the same as a declared one unless presence is checked.
	got, declared := TapestryConfigSpec().Categories["implementer"]
	if !declared || got != configengine.CategoryNone {
		t.Errorf("TapestryConfigSpec() category of implementer = %v, declared %v; want %v, true", got, declared, configengine.CategoryNone)
	}
}

// TestPathsOutsideRunRecords pins what PathsOutsideRunRecords drops:
// every path under the run directory, the loom durable directory, the reviews directory or the kept directory.
// A kept file's temp name is dropped too.
// It keeps a code path and a path that only shares a records directory's name as a prefix.
// Every file of a raddle run is kept too, since none of those directories holds it.
func TestPathsOutsideRunRecords(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	l := &lymcwd.Location{HubPath: filepath.Join("home", "user", "repo-LYMHUB"), WorktreeName: "repo", AnchorRel: "."}
	runID := shedrun.SelfRunID
	runDir := shedrun.RunDir(l, runID)
	codePath := filepath.Join(l.AnchorPath(), "internal", "x.go")
	prefixOnly := LoomDurableDir(l) + "-extra"
	raddlePaths := []string{
		RaddleProposal(l), RaddleColdProposal(l), RaddleReturnedProposal(l), RaddleApproval(l),
		RaddleStatePath(l), RaddleStageDir(l), RaddlePartRecord(l, "part-a"),
	}

	got := PathsOutsideRunRecords(l, runID, append([]string{
		filepath.Join(runDir, "status.json"),
		filepath.Join(LoomDurableDir(l), "friction", "note.md"),
		filepath.Join(LoomReviewsDir(l), "round.yaml"),
		filepath.Join(shedrun.KeptDir(l), lymdirs.KeptAsksDirName, "asks.json"),
		filepath.Join(shedrun.KeptDir(l), lymdirs.KeptAsksDirName, ".tmp-1"),
		codePath,
		prefixOnly,
	}, raddlePaths...))

	if want := append([]string{codePath, prefixOnly}, raddlePaths...); !reflect.DeepEqual(got, want) {
		t.Errorf("PathsOutsideRunRecords() = %q; want %q", got, want)
	}
}
