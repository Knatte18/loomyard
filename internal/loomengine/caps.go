// caps.go defines the loom review perches and resolves their soft and hard bounce caps through reviewbudget.

package loomengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/reviewbudget"
)

// Perch names a loom review perch by the loom.yaml area that holds its keys.
type Perch string

const (
	// PerchDiscussion is the Discussion-Review perch.
	PerchDiscussion Perch = "discussion"
	// PerchPlan is the Plan-Review perch.
	PerchPlan Perch = "plan"
	// PerchCode is the Code-Review perch.
	PerchCode Perch = "code"
	// PerchSplit is the split perch, the Raddle-Review perch over a raddle proposal.
	PerchSplit Perch = "split"
)

// reviewPerches lists the review perches whose keys loom.yaml holds.
// Config loading, its spec and local-value validation take the perches from here.
// The plan perch's keys live in tapestry.yaml, so it is not listed here.
var reviewPerches = []Perch{PerchDiscussion, PerchCode, PerchSplit}

// reviewPerchNames returns reviewPerches' names as reviewbudget takes them.
func reviewPerchNames() []string {
	names := make([]string, len(reviewPerches))
	for i, perch := range reviewPerches {
		names[i] = string(perch)
	}
	return names
}

// The leaf keys of a perch's bounce budget.
const (
	maxBouncesLeaf     = "max_bounces"
	hardMaxBouncesLeaf = "hard_max_bounces"
)

// ApplyCodeBudget returns cfg with the Code-Review perch's bounce budget taken from settings.
// settings is a run profile's block for one recipe: module name to that module's keys.
// Each of the loom module's `code.max_bounces` and `code.hard_max_bounces` the block holds replaces cfg's value.
// That includes a null soft cap.
// A key the block leaves out, and a null hard cap, keep cfg's value.
// A value that is negative, or neither null nor an integer, is an error that starts with the key's path in the block.
func ApplyCodeBudget(cfg Config, settings map[string]any) (Config, error) {
	module, _ := settings[loomModule].(map[string]any)
	code, _ := module[string(PerchCode)].(map[string]any)
	soft, held, err := codeBudgetValue(code, maxBouncesLeaf)
	if err != nil {
		return Config{}, err
	}
	if held {
		cfg.Code.MaxBounces = soft
	}
	hard, _, err := codeBudgetValue(code, hardMaxBouncesLeaf)
	if err != nil {
		return Config{}, err
	}
	if hard != nil {
		cfg.Code.HardMaxBounces = *hard
	}
	return cfg, nil
}

// codeBudgetValue returns the bounce count code holds at leaf, nil for a null one, and whether code holds the leaf.
func codeBudgetValue(code map[string]any, leaf string) (value *int, held bool, err error) {
	raw, held := code[leaf]
	if raw == nil {
		return nil, held, nil
	}
	number, isInt := raw.(int)
	if !isInt || number < 0 {
		return nil, held, fmt.Errorf("%s.%s.%s: want a non-negative integer or null, got %#v", loomModule, PerchCode, leaf, raw)
	}
	return &number, held, nil
}

// Caps resolves p's soft and hard bounce caps.
// The soft cap is the perch's own `<perch>.max_bounces` when that is non-null, else `loom.review.max_bounces`.
// The hard cap is the perch's own `<perch>.hard_max_bounces` when that is above 0, else `loom.review.hard_max_bounces`.
func (cfg Config) Caps(p Perch) reviewbudget.Caps {
	var ownSoft *int
	var ownHard int
	switch p {
	case PerchDiscussion:
		ownSoft, ownHard = cfg.Discussion.MaxBounces, cfg.Discussion.HardMaxBounces
	case PerchPlan:
		ownSoft, ownHard = cfg.Plan.MaxBounces, cfg.Plan.HardMaxBounces
	case PerchCode:
		ownSoft, ownHard = cfg.Code.MaxBounces, cfg.Code.HardMaxBounces
	case PerchSplit:
		ownSoft, ownHard = cfg.Split.MaxBounces, cfg.Split.HardMaxBounces
	}
	return reviewbudget.Resolve(string(p), cfg.Review.MaxBounces, cfg.Review.HardMaxBounces, ownSoft, ownHard)
}
