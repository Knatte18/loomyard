// modelchoice.go defines ModelChoice, the engine-neutral form of one resolved model choice.
// It also resolves the text of a model-spec into one.

package shuttleengine

import (
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/modelspec"
)

// ModelChoice is one resolved choice of engine and model, with the provider's effort and version.
// An empty field means the provider default.
type ModelChoice struct {
	// Engine is the registered engine name the run uses, empty for the engine set's default.
	// No validation step checks the name.
	Engine string
	// Model, when non-empty, selects a specific provider model; empty defers to the engine/provider default.
	Model string
	// Effort, when non-empty, selects a reasoning-effort override; empty defers to the engine/provider default.
	// Effort values are provider vocabulary, and only the engine knows which values its provider realizes,
	// so this package does not check them.
	Effort string
	// Version, when non-empty, pins a model version; empty means no pin.
	// Version values are provider vocabulary, and only the engine knows which (Model, Version) pairs its provider realizes,
	// so this package does not check them.
	Version string
}

// NewModelChoice returns the ModelChoice of resolved: its engine and model, and the effort and version params.
// An absent param leaves its field empty.
func NewModelChoice(resolved modelspec.Resolved) ModelChoice {
	return ModelChoice{
		Engine:  resolved.Engine,
		Model:   resolved.Model,
		Effort:  resolved.Params["effort"],
		Version: resolved.Params["version"],
	}
}

// ResolveModelChoice returns the ModelChoice the model-spec text spec names in registry.
func ResolveModelChoice(spec string, registry modelspec.Registry) (ModelChoice, error) {
	parsed, err := modelspec.Parse(spec)
	if err != nil {
		return ModelChoice{}, err
	}
	resolved, err := registry.Resolve(parsed)
	if err != nil {
		return ModelChoice{}, err
	}
	return NewModelChoice(resolved), nil
}

// LoadModelChoice returns the ModelChoice the model-spec text spec names in the model registry under dirs.
// It reads the registry at each call.
func LoadModelChoice(dirs configengine.Dirs, spec string) (ModelChoice, error) {
	registry, err := modelspec.LoadRegistry(dirs)
	if err != nil {
		return ModelChoice{}, err
	}
	return ResolveModelChoice(spec, registry)
}
