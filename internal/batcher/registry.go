// registry.go maps each batchifier kind a batcher.yaml profile can name to the constructor that builds it.

package batcher

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/configengine"
)

// DefaultName is the profile name that an empty profile choice resolves to.
const DefaultName = "identity"

// constructors maps a profile's batchifier kind to the constructor that builds it, given the profile's name and settings.
var constructors = map[string]func(name string, p profile) (Batcher, error){
	"identity": func(string, profile) (Batcher, error) {
		return Identity(), nil
	},
	"cost": newCostFromProfile,
	"dag":  newDAGFromProfile,
}

// newCostFromProfile builds the cost batchifier that a `batchifier: cost` profile describes.
// It returns an error naming batcher.yaml and the profile when a parameter is missing or out of range.
// It also refuses a profile that still sets the retired alone_above key.
func newCostFromProfile(name string, p profile) (Batcher, error) {
	params, err := costParamsFromProfile(name, p)
	if err != nil {
		return nil, err
	}
	return NewCost(name, params), nil
}

// newDAGFromProfile builds the dag batchifier that a `batchifier: dag` profile describes.
// It validates the profile exactly as a cost profile is validated.
func newDAGFromProfile(name string, p profile) (Batcher, error) {
	params, err := costParamsFromProfile(name, p)
	if err != nil {
		return nil, err
	}
	return NewDAG(name, params), nil
}

// costParamsFromProfile reads and validates the budget, max_cards and weights of a profile that sets hard limits.
func costParamsFromProfile(name string, p profile) (CostParams, error) {
	if p.AloneAbove != nil {
		return CostParams{}, retiredProfileKeyError(p.file, p.layer, name, "alone_above")
	}
	if p.Budget == nil {
		return CostParams{}, configengine.MarkInvalid(fmt.Errorf("batcher.yaml: %s is missing", profileKeyName(name, budgetLeaf)))
	}
	if p.MaxCards == nil {
		return CostParams{}, configengine.MarkInvalid(fmt.Errorf("batcher.yaml: %s is missing", profileKeyName(name, maxCardsLeaf)))
	}
	if *p.Budget <= 0 {
		return CostParams{}, configengine.MarkInvalid(fmt.Errorf("batcher.yaml: %s must be positive: %v", profileKeyName(name, budgetLeaf), *p.Budget))
	}
	if *p.MaxCards < 2 {
		return CostParams{}, configengine.MarkInvalid(fmt.Errorf("batcher.yaml: %s must be at least 2: %d", profileKeyName(name, maxCardsLeaf), *p.MaxCards))
	}
	weights, err := profileWeights(name, p)
	if err != nil {
		return CostParams{}, err
	}
	return CostParams{Budget: *p.Budget, MaxCards: *p.MaxCards, Weights: weights}, nil
}
