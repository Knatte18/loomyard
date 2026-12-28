// motif.go holds the motif config module: the motif.yaml template, spec, loader and local-value check.
// motif.yaml holds the keys of the Discussion-Write agent and the Discussion-Review perch.
// loom.yaml keeps the keys every loom recipe shares.

package loomengine

import (
	_ "embed"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/reviewbudget"
	"gopkg.in/yaml.v3"
)

//go:embed motif.yaml
var motifTemplate string

// discussionPerchNames names the one review perch whose keys motif.yaml holds.
var discussionPerchNames = []string{string(PerchDiscussion)}

// MotifConfig is the resolved motif.yaml configuration: the discussion area.
type MotifConfig struct {
	Discussion DiscussionConfig `yaml:"discussion"`
}

// MotifConfigTemplate returns the default YAML template for the motif config module.
func MotifConfigTemplate() string {
	return motifTemplate
}

// MotifConfigOpenMaps returns the motif.yaml paths whose value is a scalar, a per-round list or a list of entries.
// Those values are carried whole through reconcile and --set.
func MotifConfigOpenMaps() []string {
	return []string{
		"discussion.reviewer_model", "discussion.fixer_model",
		"discussion.reviewer_fan", "discussion.fixer_fan",
		"discussion.assist_reviewer_model", "discussion.assist_reviewer_fan",
		"discussion.advisors",
	}
}

// motifMovedKeys returns the motif.yaml move table, each old flat key mapped to its new dotted path.
// The old keys are the flat discussion_* names of loom.yaml.
func motifMovedKeys() map[string]string {
	discussion := string(PerchDiscussion)
	return map[string]string{
		"discussion_timeout_min":               discussionTimeoutMinKey,
		"discussion_interactive":               DiscussionInteractiveKey,
		"discussion_advisors":                  discussionAdvisorsKey,
		"discussion_lenses":                    discussionLensesKey,
		"discussion_gate_fixer":                discussionGateFixerKey,
		"discussion_reviewer_model":            segmentKey(areaDiscussion, leafReviewerModel),
		"discussion_fixer_model":               segmentKey(areaDiscussion, leafFixerModel),
		"discussion_reviewer_fan":              segmentKey(areaDiscussion, leafReviewerFan),
		"discussion_fixer_fan":                 segmentKey(areaDiscussion, leafFixerFan),
		"discussion_assist_reviewer_model":     segmentKey(areaDiscussion, leafAssistReviewerModel),
		"discussion_assist_reviewer_fan":       segmentKey(areaDiscussion, leafAssistReviewerFan),
		"discussion_judge":                     segmentKey(areaDiscussion, leafJudge),
		"discussion_seed":                      segmentKey(areaDiscussion, leafSeed),
		"discussion_max_bounces":               reviewbudget.SoftKey(discussion),
		"discussion_hard_max_bounces":          reviewbudget.HardKey(discussion),
		"discussion_auto_accept":               reviewbudget.AutoAcceptKey(discussion),
		"discussion_review_ask_parent":         segmentKey(areaDiscussion, leafReviewAskParent),
		"discussion_review_parent_timeout_min": discussionReviewParentTimeoutKey,
	}
}

// motifCrossMoves returns the table of keys loom.yaml hands to the motif module.
// The discussion area moves leaf by leaf, and a scalar discussion lands at discussion.model.
// Each flat discussion_* name moves to the same flat name, which the motif.yaml move table then nests.
func motifCrossMoves() []configengine.CrossMove {
	moves := []configengine.CrossMove{{Module: LoomModule, Key: areaDiscussion, Path: areaDiscussion, ScalarLeaf: leafModel}}
	for _, flat := range slices.Sorted(maps.Keys(motifMovedKeys())) {
		moves = append(moves, configengine.CrossMove{Module: LoomModule, Key: flat, Path: flat})
	}
	return moves
}

// MotifConfigSpec returns motif's layered-load spec.
// The module is per-worktree.
// The discussion area's advisors, lenses and two fan keys can hollow or widen a review gate.
// They are barred from the local layer; every other key may be overridden there.
// It holds the discussion perch's budget keys, without the run-wide keys, which loom.yaml owns.
func MotifConfigSpec() configengine.Spec {
	none := configengine.CategoryNone
	guard := configengine.CategoryGuard
	spec := configengine.Spec{
		Name:       MotifModule,
		Template:   []byte(MotifConfigTemplate()),
		OpenMaps:   MotifConfigOpenMaps(),
		MovedKeys:  motifMovedKeys(),
		CrossMoves: motifCrossMoves(),
		Categories: map[string]configengine.Category{
			"discussion.model":                     none,
			"discussion.timeout_min":               none,
			"discussion.interactive":               none,
			"discussion.goal_interview":            none,
			"discussion.advisors":                  guard,
			"discussion.lenses":                    guard,
			"discussion.gate_fixer":                none,
			"discussion.reviewer_model":            none,
			"discussion.fixer_model":               none,
			"discussion.reviewer_fan":              guard,
			"discussion.fixer_fan":                 guard,
			"discussion.assist_reviewer_model":     none,
			"discussion.assist_reviewer_fan":       none,
			"discussion.judge":                     none,
			"discussion.seed":                      none,
			"discussion.review_ask_parent":         none,
			"discussion.review_parent_timeout_min": none,
		},
		HubView: configengine.HubViewKeys{
			Writable: []string{
				"discussion.model", "discussion.timeout_min",
				"discussion.gate_fixer", "discussion.reviewer_model", "discussion.fixer_model",
				"discussion.assist_reviewer_model", "discussion.assist_reviewer_fan", "discussion.judge", "discussion.seed",
				"discussion.review_parent_timeout_min",
				reviewbudget.HardKey(string(PerchDiscussion)),
			},
			Shown: []string{
				// The keys decide whether the operator is asked, or has the record to approve.
				"discussion.interactive", "discussion.goal_interview",
				// The key decides whether the parent has a say in the review.
				"discussion.review_ask_parent",
				// A budget of 0 runs no review round.
				reviewbudget.SoftKey(string(PerchDiscussion)),
			},
		},
	}
	for key, category := range reviewbudget.Categories(discussionPerchNames) {
		switch key {
		case reviewbudget.RunSoftKey, reviewbudget.RunHardKey, reviewbudget.RunAmendKey:
			continue
		}
		spec.Categories[key] = category
	}
	return spec
}

// ValidateMotifLocalValues checks the discussion perch's budget and hard-cap keys a local-layer document sets.
// Every other key is left to the full config load.
// A refusal is marked configengine.ErrInvalid and names the key.
func ValidateMotifLocalValues(document []byte) error {
	var budgets map[string]any
	if err := yaml.Unmarshal(document, &budgets); err != nil {
		return configengine.MarkInvalid(fmt.Errorf("unmarshal motif local values: %w", err))
	}
	return reviewbudget.CheckLocal(MotifModule, budgets, discussionPerchNames)
}

// LoadMotifConfig loads the motif module's configuration strictly through the layer stack under dirs.
// It validates model-spec grammar at load time, and reads lenses.yaml and models.yaml through the same dirs.
// It reads the run-wide loom.review.max_bounces, loom.review.hard_max_bounces and loom.review.amend_max_bounces.
// They come from loom.yaml and load through the same dirs,
// so a motif.discussion.max_bounces of null and a motif.discussion.hard_max_bounces of 0 resolve against them.
func LoadMotifConfig(dirs configengine.Dirs, module string) (MotifConfig, error) {
	spec := MotifConfigSpec()
	spec.Name = module
	resolved, err := loadResolved(dirs, spec)
	if err != nil {
		return MotifConfig{}, err
	}

	var cfg MotifConfig
	if err := yaml.Unmarshal(resolved, &cfg); err != nil {
		var shape *burlerengine.ModelSpecShapeError
		if errors.As(err, &shape) {
			return MotifConfig{}, configengine.MarkInvalid(fmt.Errorf("config key %q: %w", configengine.KeyName(MotifModule, configengine.KeyAtLine(resolved, shape.Line)), err))
		}
		var fanShape *lenses.FanShapeError
		if errors.As(err, &fanShape) {
			return MotifConfig{}, configengine.MarkInvalid(fmt.Errorf("config key %q: %w", configengine.KeyName(MotifModule, configengine.KeyAtLine(resolved, fanShape.Line)), err))
		}
		var advisorShape *advisorShapeError
		if errors.As(err, &advisorShape) {
			return MotifConfig{}, configengine.MarkInvalid(fmt.Errorf("config key %q: %w", FullKeyName(discussionAdvisorsKey), err))
		}
		return MotifConfig{}, configengine.MarkInvalid(fmt.Errorf("unmarshal motif config: %w", err))
	}
	discussion := &cfg.Discussion

	if _, err := modelspec.Parse(discussion.Model); err != nil {
		return MotifConfig{}, fmt.Errorf("config key %q: %w", FullKeyName(discussionModelKey), err)
	}

	for _, segment := range []segmentModelList{
		{segmentKey(areaDiscussion, leafReviewerModel), discussion.ReviewerModel},
		{segmentKey(areaDiscussion, leafFixerModel), discussion.FixerModel},
	} {
		if segment.specs.Unset() {
			continue
		}
		if err := burlerengine.ValidateModelSpecList(MotifModule, segment.key, segment.specs); err != nil {
			return MotifConfig{}, err
		}
	}
	if err := burlerengine.ValidateAssistModelList(MotifModule, segmentKey(areaDiscussion, leafAssistReviewerModel), discussion.AssistReviewerModel); err != nil {
		return MotifConfig{}, err
	}

	if err := lenses.ValidateFanKeys(dirs, MotifModule, []lenses.FanKey{
		{Key: segmentKey(areaDiscussion, leafReviewerFan), Fans: discussion.ReviewerFan},
		{Key: segmentKey(areaDiscussion, leafFixerFan), Fans: discussion.FixerFan},
		{Key: segmentKey(areaDiscussion, leafAssistReviewerFan), Fans: discussion.AssistReviewerFan},
	}); err != nil {
		return MotifConfig{}, err
	}

	if len(discussion.Advisors) == 0 {
		discussion.Advisors = nil
	} else {
		reg, err := modelspec.LoadRegistry(dirs)
		if err != nil {
			return MotifConfig{}, fmt.Errorf("config key %q: %w; fix models.yaml, or set the key to an empty list for no advisors", FullKeyName(discussionAdvisorsKey), err)
		}
		if err := validateDiscussionAdvisors(discussion.Advisors, reg); err != nil {
			return MotifConfig{}, err
		}
	}

	// The judge and seed override keys are validated only when non-empty:
	// an empty value takes loom.yaml's key at run start and must load cleanly.
	for _, override := range []struct {
		key   string
		value string
	}{
		{segmentKey(areaDiscussion, leafJudge), discussion.Judge},
		{segmentKey(areaDiscussion, leafSeed), discussion.Seed},
	} {
		if override.value == "" {
			continue
		}
		if _, err := modelspec.Parse(override.value); err != nil {
			return MotifConfig{}, fmt.Errorf("config key %q: %w", FullKeyName(override.key), err)
		}
	}

	// An empty motif.discussion.gate_fixer turns the fixer off and must load cleanly.
	if discussion.GateFixer != "" {
		if _, err := modelspec.Parse(discussion.GateFixer); err != nil {
			return MotifConfig{}, fmt.Errorf("config key %q: %w; set a model-spec with \"lym config motif\", or \"\" to turn the fixer off", FullKeyName(discussionGateFixerKey), err)
		}
	}

	// Zero is accepted: a zero timeout defers to shuttle.run_timeout_min.
	if discussion.TimeoutMin < 0 {
		return MotifConfig{}, fmt.Errorf("config key %q: must not be negative, got %d; use 0 to defer to %s", FullKeyName(discussionTimeoutMinKey), discussion.TimeoutMin, shuttleRunTimeoutName())
	}
	if discussion.ReviewParentTimeoutMin < 1 {
		return MotifConfig{}, fmt.Errorf("config key %q: must be at least 1, got %d; set it to a positive integer in motif.yaml", FullKeyName(discussionReviewParentTimeoutKey), discussion.ReviewParentTimeoutMin)
	}

	if err := checkPerchBudget(dirs, spec, string(PerchDiscussion), discussion.MaxBounces, discussion.HardMaxBounces); err != nil {
		return MotifConfig{}, err
	}

	return cfg, nil
}
