// codeprofile.go lays the Code-Review area of a run profile's block over a resolved loom config.

package loomengine

import (
	"bytes"
	"fmt"
	"maps"
	"slices"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"gopkg.in/yaml.v3"
)

// The leaf keys of a perch's bounce budget.
const (
	maxBouncesLeaf     = "max_bounces"
	hardMaxBouncesLeaf = "hard_max_bounces"
)

// ApplyCodeProfile returns cfg with the Code-Review perch's keys taken from settings.
// settings is a run profile's block for one recipe: module name to that module's keys.
// Each key the block holds under the loom module's `code` area replaces cfg's value, a null soft cap included.
// A key the block leaves out, and a null hard cap, keep cfg's value.
// A value the loom config load would refuse is an error that starts with the key's path in the block:
// an unknown key, a value of the wrong shape, a `code` area that is no mapping, or a negative bounce count.
// A review_parent_timeout_min below 1 and a model-spec that does not parse are refused too.
// So is a fan that lenses.yaml under dirs does not define.
func ApplyCodeProfile(dirs configengine.Dirs, cfg Config, settings map[string]any) (Config, error) {
	module, _ := settings[loomModule].(map[string]any)
	raw := module[areaCode]
	block, isMapping := raw.(map[string]any)
	if raw != nil && !isMapping {
		return Config{}, fmt.Errorf("%s: want a mapping, got %#v", FullKeyName(areaCode), raw)
	}
	laid := cfg.Code
	for _, leaf := range slices.Sorted(maps.Keys(block)) {
		if err := layCodeKey(&laid, leaf, block[leaf]); err != nil {
			return Config{}, fmt.Errorf("%s: %w", codeKeyPath(leaf), err)
		}
	}
	if timeout, held := block[leafReviewParentTimeoutMin]; held && timeout != nil && laid.ReviewParentTimeoutMin < 1 {
		return Config{}, fmt.Errorf("%s: must be at least 1, got %d", codeKeyPath(leafReviewParentTimeoutMin), laid.ReviewParentTimeoutMin)
	}
	if err := checkLaidCodeModels(laid, block); err != nil {
		return Config{}, err
	}
	if err := checkLaidCodeFans(dirs, laid, block); err != nil {
		return Config{}, err
	}
	cfg.Code = laid
	return cfg, nil
}

// codeKeyPath returns the path of the Code-Review perch's key leaf within a run profile block.
func codeKeyPath(leaf string) string {
	return FullKeyName(segmentKey(areaCode, leaf))
}

// layCodeKey sets code's key leaf to value, a value decoded from YAML.
// A null hard cap keeps code's value.
func layCodeKey(code *CodeConfig, leaf string, value any) error {
	switch leaf {
	case maxBouncesLeaf:
		count, err := bounceCount(value)
		if err != nil {
			return err
		}
		code.MaxBounces = count
		return nil
	case hardMaxBouncesLeaf:
		count, err := bounceCount(value)
		if err != nil {
			return err
		}
		if count != nil {
			code.HardMaxBounces = *count
		}
		return nil
	}
	document, err := yaml.Marshal(map[string]any{leaf: value})
	if err != nil {
		return err
	}
	decoder := yaml.NewDecoder(bytes.NewReader(document))
	decoder.KnownFields(true)
	return decoder.Decode(code)
}

// bounceCount returns the bounce count value holds, nil for a null one.
// A value that is negative, or neither null nor an integer, is an error.
func bounceCount(value any) (*int, error) {
	if value == nil {
		return nil, nil
	}
	number, isInt := value.(int)
	if !isInt || number < 0 {
		return nil, fmt.Errorf("want a non-negative integer or null, got %#v", value)
	}
	return &number, nil
}

// checkLaidCodeModels refuses an entry that is no model-spec in a model key of code that block holds.
// A reviewer or fixer list that is empty or one empty entry takes its fallback key and passes.
// Any other empty entry of such a list is refused.
// An empty entry of the assistant, judge and seed keys takes its fallback key and passes.
func checkLaidCodeModels(code CodeConfig, block map[string]any) error {
	models := []struct {
		leaf  string
		specs burlerengine.ModelSpecList
		// emptyEntryPasses says whether an empty entry of a list that is set passes.
		emptyEntryPasses bool
	}{
		{leafReviewerModel, code.ReviewerModel, false},
		{leafFixerModel, code.FixerModel, false},
		{leafAssistReviewerModel, code.AssistReviewerModel, true},
		{leafJudge, burlerengine.ModelSpecList{code.Judge}, true},
		{leafSeed, burlerengine.ModelSpecList{code.Seed}, true},
	}
	for _, model := range models {
		if _, held := block[model.leaf]; !held {
			continue
		}
		if !model.emptyEntryPasses && model.specs.Unset() {
			continue
		}
		for i, spec := range model.specs {
			if spec == "" && model.emptyEntryPasses {
				continue
			}
			if _, err := modelspec.Parse(spec); err != nil {
				return fmt.Errorf("%s entry %d: %w", codeKeyPath(model.leaf), i+1, err)
			}
		}
	}
	return nil
}

// checkLaidCodeFans refuses an empty list in a fan key of code that block holds,
// and a fan lenses.yaml under dirs does not define.
// An empty entry runs its round solo and passes.
func checkLaidCodeFans(dirs configengine.Dirs, code CodeConfig, block map[string]any) error {
	fanKeys := []struct {
		leaf string
		fans lenses.FanList
	}{
		{leafReviewerFan, code.ReviewerFan},
		{leafFixerFan, code.FixerFan},
		{leafAssistReviewerFan, code.AssistReviewerFan},
	}
	var library *lenses.Config
	for _, fanKey := range fanKeys {
		if _, held := block[fanKey.leaf]; !held {
			continue
		}
		path := codeKeyPath(fanKey.leaf)
		if len(fanKey.fans) == 0 {
			return fmt.Errorf(`%s: the list is empty; write "" to run the round solo or with the single fixer`, path)
		}
		for i, name := range fanKey.fans {
			if name == "" {
				continue
			}
			if library == nil {
				loaded, err := lenses.Load(dirs)
				if err != nil {
					return fmt.Errorf("%s: %w", path, err)
				}
				library = &loaded
			}
			if _, err := lenses.ResolveFan(*library, name); err != nil {
				return fmt.Errorf("%s entry %d: %w", path, i+1, err)
			}
		}
	}
	return nil
}
