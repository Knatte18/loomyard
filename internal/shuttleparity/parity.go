// parity.go prepares one launch per engine, reads back each launch manifest and compares them.

package shuttleparity

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/editdirective"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

const (
	// ReferenceEngine is the engine whose launch manifest the compared engine is held to.
	ReferenceEngine = "claude"
	// ComparedEngine is the engine whose launch manifest must hold every compared item of the reference engine's.
	ComparedEngine = "codex"
)

// MissingItemWayForward says how a compared item the compared engine's manifest lacks is mended.
const MissingItemWayForward = "give the Codex engine a delivery for each missing item in internal/shuttleengine/codexengine"

// UnrunHooks is a plugin hook runner that runs nothing, so a launch lists each hook as left out and not run.
// It returns shuttleengine.ErrHookUnrun unwrapped, since the error's text becomes the left-out item's reason.
func UnrunHooks(shuttleengine.HookRun) ([]byte, error) {
	return nil, shuttleengine.ErrHookUnrun
}

// ConfiguredSandbox is a sandbox probe that runs nothing and reports a sandbox that starts,
// so a launch takes the sandbox mode its config names.
func ConfiguredSandbox(_, _, _ string) error {
	return nil
}

// PromptItems returns the manifest items a prompt rendered for engine carries that the engine itself cannot see.
// That is the edit directive, listed when prompt holds engine's copy read from stencilsDir.
func PromptItems(stencilsDir, engine, prompt string) ([]shuttleengine.ManifestItem, error) {
	directive, err := editdirective.Directive(stencilsDir, engine)
	if err != nil {
		return nil, fmt.Errorf("shuttleparity: %w", err)
	}
	if !strings.Contains(prompt, directive) {
		return nil, nil
	}
	return []shuttleengine.ManifestItem{{
		Channel:  shuttleengine.ChannelEditDirective,
		Key:      editdirective.EngineBlock,
		Delivery: shuttleengine.DeliveryDelivered,
	}}, nil
}

// Unmet returns the requirements of spec that engine does not meet, fork support included for a spec that forks.
// A start on engine refuses a spec with any.
func Unmet(engine shuttleengine.Engine, spec shuttleengine.Spec) []shuttleengine.Requirement {
	required := slices.Clone(spec.Requires)
	if spec.ForkSubagents && !slices.Contains(required, shuttleengine.RequirementForks) {
		required = append(required, shuttleengine.RequirementForks)
	}
	return slices.DeleteFunc(required, func(requirement shuttleengine.Requirement) bool { return meets(engine, requirement) })
}

// meets reports whether engine answers that it meets requirement.
func meets(engine shuttleengine.Engine, requirement shuttleengine.Requirement) bool {
	supporter, ok := engine.(shuttleengine.RequirementSupporter)
	return ok && supporter.Supports(requirement)
}

// PrepareEach prepares one launch per engine of engines and returns each launch manifest by engine name.
// It starts no session.
// specs holds each engine's spec by engine name.
// A spec naming a config role takes the role's skills from cfg ahead of its own, as a start does.
// An engine's run directory is the one named after it under dir.
// Each manifest also holds the items read off the engine's prompt with the stencils in stencilsDir.
func PrepareEach(engines shuttleengine.EngineSet, specs map[string]shuttleengine.Spec, cfg shuttleengine.Config, stencilsDir, dir string) (map[string]shuttleengine.Manifest, error) {
	manifests := make(map[string]shuttleengine.Manifest, len(specs))
	for _, name := range engines.Names() {
		engine, err := engines.Lookup(name)
		if err != nil {
			return nil, fmt.Errorf("shuttleparity: %w", err)
		}
		spec := specs[name]
		if spec.ConfigRole != "" {
			skills, err := cfg.Agents.Skills(spec.ConfigRole, spec.Skills)
			if err != nil {
				return nil, fmt.Errorf("shuttleparity: expand the skills of role %q: %w", spec.ConfigRole, err)
			}
			spec.Skills = skills
		}
		manifest, err := prepareOne(engine, spec, cfg, filepath.Join(dir, name))
		if err != nil {
			return nil, fmt.Errorf("shuttleparity: engine %q: %w", name, err)
		}
		items, err := PromptItems(stencilsDir, name, spec.Prompt)
		if err != nil {
			return nil, err
		}
		manifest.Items = append(manifest.Items, items...)
		manifests[name] = manifest
	}
	return manifests, nil
}

// prepareOne runs engine's Prepare of spec into runDir and reads back the launch manifest it wrote.
func prepareOne(engine shuttleengine.Engine, spec shuttleengine.Spec, cfg shuttleengine.Config, runDir string) (shuttleengine.Manifest, error) {
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return shuttleengine.Manifest{}, fmt.Errorf("create the run directory: %w", err)
	}
	if _, err := engine.Prepare(runDir, spec, cfg); err != nil {
		return shuttleengine.Manifest{}, fmt.Errorf("prepare the launch: %w", err)
	}
	manifest, found, err := shuttleengine.ReadManifest(runDir)
	if err != nil {
		return shuttleengine.Manifest{}, fmt.Errorf("read the launch manifest: %w", err)
	}
	if !found {
		return shuttleengine.Manifest{}, fmt.Errorf("its Prepare wrote no launch manifest; way forward: have that engine's Prepare write its manifest through shuttleengine.WriteManifest")
	}
	return manifest, nil
}

// Compare returns each compared item of the reference engine's manifest that the compared engine's lacks.
// manifests holds both by engine name.
// The webster fork deny is left out when the compared engine of engines does not meet the fork requirement.
func Compare(engines shuttleengine.EngineSet, manifests map[string]shuttleengine.Manifest) []shuttleengine.ManifestItem {
	missing := shuttleengine.MissingItems(manifests[ReferenceEngine], manifests[ComparedEngine])
	// A set without the compared engine yields a nil engine, which meets no requirement.
	compared, _ := engines.Lookup(ComparedEngine)
	if meets(compared, shuttleengine.RequirementForks) {
		return missing
	}
	return slices.DeleteFunc(missing, func(item shuttleengine.ManifestItem) bool {
		return item.Channel == shuttleengine.ChannelGuard && item.Key == shuttleengine.WebsterForkDenyKey
	})
}
