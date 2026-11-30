// conformance_test.go holds the checks every registry entry must pass, ranged over Names() so a new entry cannot skip them silently.

package shedrecipe

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// minimalEntry builds the Env and Config an entry needs to construct successfully.
type minimalEntry struct {
	env func(t *testing.T) Env
	cfg func(t *testing.T, env Env) Config
}

// emptyConfig is the Config of an entry that requires no keys.
func emptyConfig(*testing.T, Env) Config { return Config{} }

// minimalEntries maps every registry name to a valid construction input.
func minimalEntries() map[string]minimalEntry {
	withLanding := func(t *testing.T) Env {
		env := newTestEnv(t)
		env.Landing = validLandingDeps(t)
		return env
	}
	return map[string]minimalEntry{
		"Preflight":       {newTestEnv, emptyConfig},
		"ParentAlign":     {withLanding, emptyConfig},
		"DarnWrite":       {darnTestEnv, emptyConfig},
		"SamplerSession":  {newTestEnv, emptyConfig},
		"RecordWrite":     {newTestEnv, emptyConfig},
		"RecordSeed":      {newTestEnv, emptyConfig},
		"AheadCheck":      {aheadCheckTestEnv, func(*testing.T, Env) Config { return aheadCheckTestConfig() }},
		"DependencyAwait": {withLanding, func(*testing.T, Env) Config { return Config{"phase": "after-plan"} }},
		"RaddleWrite":     {newTestEnv, func(*testing.T, Env) Config { return gatesCfg("raddle", 3) }},
		"RaddleFile":      {newTestEnv, emptyConfig},
		"Finalize":        {withLanding, emptyConfig},
		"FrictionReflect": {newTestEnv, emptyConfig},
		"Implementer":     {newImplementerTestEnv, implementerTestConfig},
		"DiscussionWrite": {newTestEnv, emptyConfig},
		"Describe": {
			env: newDescribeTestEnv,
			cfg: func(*testing.T, Env) Config { return gatesCfg("description", 3) },
		},
		"BeamUp":    {newTestEnv, emptyConfig},
		"BeamAwait": {newTestEnv, emptyConfig},
		"BeamDown":  {newTestEnv, emptyConfig},
		"Block":     {newTestEnv, emptyConfig},
		"PlanWrite": {newTestEnv, emptyConfig},
		"PartsWrite": {
			env: partsWriteTestEnv,
			cfg: emptyConfig,
		},
		"PartsPlanWrite": {
			env: func(t *testing.T) Env {
				env, _ := partsPlanWriteTestEnv(t)
				return env
			},
			cfg: emptyConfig,
		},
		"Stub": {newTestEnv, emptyConfig},
		"Bouncer": {
			env: newTestEnv,
			cfg: minimalBouncerConfig,
		},
		"BurlerReview": {
			env: newTestEnv,
			cfg: func(*testing.T, Env) Config { return minimalReviewConfig() },
		},
		"BurlerFix": {
			env: newTestEnv,
			cfg: func(*testing.T, Env) Config { return minimalFixConfig() },
		},
		"HardenFix": {
			env: hardenTestEnv,
			cfg: func(*testing.T, Env) Config { return minimalFixConfig() },
		},
		"MultiLLM": {
			env: func(t *testing.T) Env {
				env := newTestEnv(t)
				writeMultiLLMStencils(t, env)
				return env
			},
			cfg: func(*testing.T, Env) Config { return validMultiLLMConfig() },
		},
		"WorktreeCreate":   {newTestEnv, emptyConfig},
		"InnerRun":         {newTestEnv, emptyConfig},
		"Land":             {newTestEnv, emptyConfig},
		"SeedChild":        {newTestEnvWithSeedChild, emptyConfig},
		"WorktreeTeardown": {newTestEnv, emptyConfig},
		"Command":          {newCommandTestEnv, commandTestConfig},
		"PRReview":         {newPRReviewTestEnv, prReviewTestConfig},
		"DriftBaseline": {
			env: driftTestEnv,
			cfg: func(*testing.T, Env) Config { return Config{"subject": "decision-record"} },
		},
		"DriftExpect": {
			env: driftTestEnv,
			cfg: func(*testing.T, Env) Config {
				return Config{"subject": "decision-record", "gates": []any{map[string]any{"name": "expectation", "attempts": 3}}}
			},
		},
		"DriftAwait": {driftTestEnv, emptyConfig},
		"DriftVerify": {
			env: driftTestEnv,
			cfg: func(*testing.T, Env) Config {
				return Config{"subject": "decision-record", "gates": []any{map[string]any{"name": "judgement", "attempts": 3}}}
			},
		},
	}
}

func TestEveryEntry_RejectsUnknownConfigKey(t *testing.T) {
	tiergate.Require(t, 0)
	minimal := minimalEntries()
	for _, name := range Names() {
		t.Run(name, func(t *testing.T) {
			row, ok := minimal[name]
			if !ok {
				t.Fatalf("registry entry %q has no row in minimalEntries; add one so its unknown-config-key rejection is checked", name)
			}
			constructor, err := Lookup(name)
			if err != nil {
				t.Fatalf("Lookup(%q) error = %v; want nil", name, err)
			}

			env := row.env(t)
			if producer, err := constructor(reviewRow("row-name"), row.cfg(t, env), env); err != nil || producer == nil {
				t.Fatalf("%s() with its minimal config = %v, %v; want a producer", name, producer, err)
			}

			cfg := row.cfg(t, env)
			cfg["bogus_key"] = "x"
			_, err = constructor(reviewRow("row-name"), cfg, env)
			assertErrContains(t, err, "bogus_key")
		})
	}
}
