// config.go declares the claude engine's config module, claude.yaml: its template, layered-load spec and loader.

package claudeengine

import (
	_ "embed"
	"slices"

	"github.com/Knatte18/loomyard/internal/configengine"
)

//go:embed template.yaml
var configTemplate string

// ConfigTemplate returns claude.yaml's default YAML template.
func ConfigTemplate() string {
	return configTemplate
}

// Config is the resolved claude.yaml: the settings for launching and running a session.
type Config struct {
	// Binary is the path to the claude executable;
	// empty falls back to "claude" on PATH.
	Binary string `yaml:"binary"`
	// DenyAskUserQuestion switches the PreToolUse deny for the AskUserQuestion tool.
	DenyAskUserQuestion bool `yaml:"deny_ask_user_question"`
	// PromptCacheTTL is the main conversation's prompt-cache TTL for a role without a map entry;
	// it is validated where a run starts, not when the config loads.
	PromptCacheTTL string `yaml:"prompt_cache_ttl"`
	// PromptCacheTTLRoles maps a strand's role segment to its main conversation's prompt-cache TTL;
	// it is validated where a run starts, not when the config loads.
	PromptCacheTTLRoles map[string]string `yaml:"prompt_cache_ttl_roles"`
	// KeepWarmCap is the longest one keep-warm wait for a role without a map entry, a Go duration;
	// ValidateKeepWarm checks it where a run starts and on a config write, not when the config loads.
	KeepWarmCap string `yaml:"keep_warm_cap"`
	// KeepWarmCapRoles maps a strand's role segment to its keep-warm cap, replacing KeepWarmCap for that role;
	// ValidateKeepWarm checks it, not when the config loads.
	KeepWarmCapRoles map[string]string `yaml:"keep_warm_cap_roles"`
	// BatchingNudge switches and tunes the after-tool-call hook that nudges a session back to batching its calls;
	// ValidateBatchingNudge checks it, not when the config loads.
	BatchingNudge BatchingNudgeConfig `yaml:"batching_nudge"`
	// SessionScope switches the scope lym writes into every session's settings and names the skills it turns off.
	SessionScope ScopeConfig `yaml:"session_scope"`
	// AccountLetters is the hub's list of account letters, empty while the hub names none.
	// Only the hub's default layer sets it.
	AccountLetters []string `yaml:"account_letters"`
	// AccountNumbers maps an account letter to the account number it names on this machine.
	// A letter it leaves out maps to its position in the alphabet;
	// only the machine layer sets it.
	AccountNumbers map[string]int `yaml:"account_numbers"`
	// Pacing is the forecast that orders an auto pick and admits a session to an account;
	// only the machine layer sets it.
	Pacing PacingConfig `yaml:"pacing"`
}

// ConfigOpenMaps returns the claude.yaml keys whose entries are the operator's own.
// Those entries are carried whole through reconcile and --set.
func ConfigOpenMaps() []string {
	return []string{"prompt_cache_ttl_roles", "keep_warm_cap_roles", accountNumbersKey}
}

// retiredAgentDenyKey is a retired key: no run denies the Agent tool as a whole, so the key switches nothing.
const retiredAgentDenyKey = "deny_agent_tool"

// retiredAgentDenyWayForward is the way forward a local override setting retiredAgentDenyKey is refused with.
const retiredAgentDenyWayForward = "delete the key: no run denies the Agent tool as a whole, so it switches nothing"

// The retired claude.yaml keys of the accounts, which a machine file may still hold.
const (
	// retiredRegisteredAccountsKey is the key of the account numbers registered per hub.
	retiredRegisteredAccountsKey = "registered_accounts"
	// retiredAccountsKey is the key of the named account list.
	retiredAccountsKey = "accounts"
	// retiredAccountPinsKey is the key of the account pins.
	retiredAccountPinsKey = "account_pins"
)

// ConfigSpec returns claude.yaml's layered-load spec:
// a per-worktree module whose binary and tool denies a local override may not set.
// The hub's account letters reach across every pair of the hub,
// and the letter map is a machine key.
// The machine layer still admits the retired account keys and the retired pacing target,
// which read as absent.
func ConfigSpec() configengine.Spec {
	return configengine.Spec{
		Name:     configModule,
		Template: []byte(ConfigTemplate()),
		OpenMaps: ConfigOpenMaps(),
		Categories: map[string]configengine.Category{
			"binary":                 configengine.CategoryExecutable,
			"deny_ask_user_question": configengine.CategoryGuard,
			"prompt_cache_ttl":       configengine.CategoryNone,
			"prompt_cache_ttl_roles": configengine.CategoryNone,
			"keep_warm_cap":          configengine.CategoryNone,
			"keep_warm_cap_roles":    configengine.CategoryNone,
			batchingNudgeKey:         configengine.CategoryNone,
			sessionScopeKey:          configengine.CategoryNone,
			accountLettersKey:        configengine.CategoryCrossPair,
			accountNumbersKey:        configengine.CategoryMachine,
			pacingKey:                configengine.CategoryMachine,
		},
		RetiredKeys: map[string]configengine.Category{
			retiredAgentDenyKey:          configengine.CategoryGuard,
			retiredRegisteredAccountsKey: configengine.CategoryMachine,
			retiredAccountsKey:           configengine.CategoryMachine,
			retiredAccountPinsKey:        configengine.CategoryMachine,
			retiredPacingTargetKey:       configengine.CategoryMachine,
		},
		RetiredWayForward: map[string]string{retiredAgentDenyKey: retiredAgentDenyWayForward},
		HubView: configengine.HubViewKeys{
			Writable: slices.Concat(
				[]string{
					"prompt_cache_ttl", "prompt_cache_ttl_roles", "keep_warm_cap", "keep_warm_cap_roles",
					accountLettersKey, accountNumbersKey,
				},
				configengine.KeysUnder(batchingNudgeKey, "enabled", "lookup_chain", "read_slice", "edit_chain",
					"context_tokens", "lookup_run", "edit_run", "slice_lines", "max_nudges"),
				configengine.KeysUnder(pacingKey, "enabled", "five_hour_target", "orch_reserve", "rate_span", "minimum_active_time",
					"fallback_cap", "fallback_from", "horizon", "weights.weekly_spend", "weights.window_room"),
			),
			// The scope turns off plugins, skills and agent types a session could otherwise use.
			Shown: []string{sessionScopeKey},
		},
	}
}

// LoadConfig resolves claude.yaml from the layer stack under dirs.
// An absent file in every layer resolves the template.
// A machine file still holding a retired account key or the retired pacing target loads as if it did not.
// A hub worktree's own file may not set the account letters.
func LoadConfig(dirs configengine.Dirs) (Config, error) {
	resolved, err := configengine.LoadOrTemplate(dirs, ConfigSpec())
	if err != nil {
		return Config{}, err
	}
	cfg, err := configengine.Decode[Config](configModule, resolved)
	if err != nil {
		return Config{}, err
	}
	if err := checkAccountLetterKeys(cfg); err != nil {
		return Config{}, err
	}
	if _, err := resolvePacing(cfg.Pacing); err != nil {
		return Config{}, err
	}
	if err := refuseWorktreeAccountLetters(dirs); err != nil {
		return Config{}, err
	}
	return cfg, nil
}
