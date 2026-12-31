// config.go defines the Config type, which mirrors orch.yaml's keys, and LoadConfig, which loads it.
// LoadConfig falls back to the embedded template when the file is absent in every layer.

package orchengine

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/logger"
)

// Template defaults.
// A non-positive configured value is floored to its default,
// except the poll interval, whose floor is one second.
const (
	defaultThresholdTokens     = 200000
	defaultSoftThresholdTokens = 150000
	defaultSoftIdleS           = 300
	defaultIdleGraceS          = 30
	defaultHandoffTimeoutS     = 600
	defaultHandoffMaxBytes     = 20000
	defaultPollIntervalMS      = 2000
)

// pollFloor is the shortest watcher tick interval;
// a configured value below it is floored to it.
const pollFloor = time.Second

// A compile-time check: the build fails when the template's poll interval is below pollFloor.
// The template would otherwise load with a warning.
const _ = uint(defaultPollIntervalMS*time.Millisecond - pollFloor)

// The accepted orch.cycle_mode values.
const (
	// CycleClear runs the handoff, /clear and resume cycle.
	CycleClear = "clear"
	// CycleCompact compacts the session in place, keeping its session id and Remote Control link.
	CycleCompact = "compact"
)

// permissionBypass is the only accepted orch.permission_mode.
const permissionBypass = "bypass"

// Config represents the resolved orch.yaml configuration.
// Read the numeric knobs through their accessors, which floor a non-positive value.
type Config struct {
	// Model alias;
	// empty is the provider default.
	Model string `yaml:"model"`
	// Effort level in the engine's vocabulary;
	// empty is the provider default.
	Effort string `yaml:"effort"`

	// Only bypass is accepted;
	// an empty value resolves to bypass.
	PermissionMode string `yaml:"permission_mode"`
	// CycleClear or CycleCompact; read it through Mode, which resolves empty to CycleCompact.
	CycleMode string `yaml:"cycle_mode"`

	// Hard cap: context tokens at which the watcher cycles the session.
	ThresholdTokens int `yaml:"threshold_tokens"`
	// Context tokens at which the watcher may cycle at a natural break.
	SoftThresholdTokens int `yaml:"soft_threshold_tokens"`
	// Seconds the newest turn end must be quiet before a soft cycle, and a DEFER's hold.
	SoftIdleS int `yaml:"soft_idle_s"`
	// Seconds idle after the newest event before acting.
	IdleGraceS int `yaml:"idle_grace_s"`
	// Seconds the session gets to write its handoff.
	HandoffTimeoutS int `yaml:"handoff_timeout_s"`
	// Most bytes a handoff may hold; read it through HandoffLimit.
	HandoffMaxBytes int64 `yaml:"handoff_max_bytes"`
	// Watcher tick interval in milliseconds.
	PollIntervalMS int `yaml:"poll_interval_ms"`

	// RemoteControl reports whether every orch session lym launches or resumes starts with the provider's remote control on.
	RemoteControl bool `yaml:"remote_control"`
	// RemoteControlName is the template of the remote session's name;
	// read it through RemoteControlSessionName.
	RemoteControlName string `yaml:"remote_control_name"`
}

// The placeholders orch.remote_control_name fills.
const (
	remoteControlMachinePlaceholder = "{machine}"
	remoteControlHubPlaceholder     = "{hub}"
	remoteControlRolePlaceholder    = "{role}"
	remoteControlNamePlaceholder    = "{name}"
)

// ConfigSpec returns orch's layered-load spec.
// It carries the template and the per-key classification that decides which keys a local override may hold.
func ConfigSpec() configengine.Spec {
	return configengine.Spec{
		Name:     "orch",
		Template: []byte(ConfigTemplate()),
		Categories: map[string]configengine.Category{
			"model":                 configengine.CategoryNone,
			"effort":                configengine.CategoryNone,
			"cycle_mode":            configengine.CategoryNone,
			"permission_mode":       configengine.CategoryNone,
			"soft_threshold_tokens": configengine.CategoryNone,
			"soft_idle_s":           configengine.CategoryNone,
			"threshold_tokens":      configengine.CategoryNone,
			"idle_grace_s":          configengine.CategoryNone,
			"handoff_timeout_s":     configengine.CategoryNone,
			"handoff_max_bytes":     configengine.CategoryNone,
			"poll_interval_ms":      configengine.CategoryNone,
			"remote_control":        configengine.CategoryNone,
			"remote_control_name":   configengine.CategoryNone,
		},
		HubView: configengine.HubViewKeys{
			Common: []string{"model", "effort"},
			Writable: []string{
				"model", "effort", "cycle_mode", "soft_threshold_tokens", "soft_idle_s", "threshold_tokens", "idle_grace_s",
				"handoff_timeout_s", "handoff_max_bytes", "poll_interval_ms", "remote_control_name",
			},
			// One decides what the orch does without asking, the other who reaches its session from outside the machine.
			Shown: []string{"permission_mode", "remote_control"},
		},
	}
}

// LoadConfig returns orch module configuration as resolved through the layer stack under dirs.
// An absent config file in every layer resolves the embedded template.
// module names the config file to read, so a caller may load a sibling file with orch's shape.
func LoadConfig(dirs configengine.Dirs, module string) (Config, error) {
	spec := ConfigSpec()
	spec.Name = module
	resolved, err := configengine.LoadOrTemplate(dirs, spec)
	if err != nil {
		return Config{}, err
	}

	cfg, err := configengine.Decode[Config](configModule, resolved)
	if err != nil {
		return Config{}, err
	}

	switch cfg.CycleMode {
	case "", CycleClear, CycleCompact:
	default:
		return Config{}, fmt.Errorf("orch config: %s %q is not accepted; set %s to %q or %q", keyName("cycle_mode"), cfg.CycleMode, keyName("cycle_mode"), CycleClear, CycleCompact)
	}
	switch cfg.PermissionMode {
	case "":
		cfg.PermissionMode = permissionBypass
	case permissionBypass:
	default:
		return Config{}, fmt.Errorf("orch config: %s %q is not accepted; set %s to bypass or remove the key", keyName("permission_mode"), cfg.PermissionMode, keyName("permission_mode"))
	}
	if strings.IndexFunc(cfg.RemoteControlName, unicode.IsControl) >= 0 {
		return Config{}, fmt.Errorf("orch config: %s %q holds a control character; set it to one line", keyName(remoteControlNameKey), cfg.RemoteControlName)
	}
	if cfg.RemoteControl && strings.TrimSpace(cfg.RemoteControlName) == "" {
		return Config{}, fmt.Errorf("orch config: %s is on but %s is empty; set %s, such as %q, or set %s to false", keyName(remoteControlKey), keyName(remoteControlNameKey), keyName(remoteControlNameKey), remoteControlMachinePlaceholder+agentname.MachineAddressSeparator+remoteControlNamePlaceholder, keyName(remoteControlKey))
	}

	if time.Duration(cfg.PollIntervalMS)*time.Millisecond < pollFloor {
		logger.Warn("orch config: "+keyName(pollIntervalKey)+" is below the floor and is raised to it", "key", pollIntervalKey, "value", cfg.PollIntervalMS, "floor_ms", pollFloor.Milliseconds())
	}

	return cfg, nil
}

// RemoteControlSessionName returns the remote session's name of the orch strand named name on machine.
// The result is orch.remote_control_name with its placeholders filled:
// {machine} takes machine and {hub} the hub's shortname,
// {role} takes the strand's role and {name} its full name.
// A filled-in value is not filled again, and other brace text stays literal.
func (c Config) RemoteControlSessionName(machine string, name agentname.Name) string {
	return strings.NewReplacer(
		remoteControlMachinePlaceholder, machine,
		remoteControlHubPlaceholder, name.Shortname,
		remoteControlRolePlaceholder, name.Role,
		remoteControlNamePlaceholder, name.String(),
	).Replace(c.RemoteControlName)
}

// Mode returns the cycle mode, resolving an empty value to CycleCompact.
func (c Config) Mode() string {
	if c.CycleMode == "" {
		return CycleCompact
	}
	return c.CycleMode
}

// Threshold returns the context-token count that triggers a cycle.
// A non-positive value is floored to the template default, so a zero can never cycle on every turn.
func (c Config) Threshold() int {
	if c.ThresholdTokens <= 0 {
		return defaultThresholdTokens
	}
	return c.ThresholdTokens
}

// SoftThreshold returns the context-token count at which the watcher may cycle at a natural break.
// A non-positive value is floored to the template default.
// A value at or above the hard cap (orch.threshold_tokens) never fires.
func (c Config) SoftThreshold() int {
	if c.SoftThresholdTokens <= 0 {
		return defaultSoftThresholdTokens
	}
	return c.SoftThresholdTokens
}

// SoftIdle returns how long the newest turn end must be quiet before a soft cycle.
// The same duration is how long a DEFER reply holds the next soft attempt.
// A non-positive value is floored to the template default.
func (c Config) SoftIdle() time.Duration {
	if c.SoftIdleS <= 0 {
		return defaultSoftIdleS * time.Second
	}
	return time.Duration(c.SoftIdleS) * time.Second
}

// IdleGrace returns how long the session must stay idle after its newest event.
// A non-positive value is floored to the template default.
func (c Config) IdleGrace() time.Duration {
	if c.IdleGraceS <= 0 {
		return defaultIdleGraceS * time.Second
	}
	return time.Duration(c.IdleGraceS) * time.Second
}

// HandoffTimeout returns how long the session gets to write its handoff.
// A non-positive value is floored to the template default.
func (c Config) HandoffTimeout() time.Duration {
	if c.HandoffTimeoutS <= 0 {
		return defaultHandoffTimeoutS * time.Second
	}
	return time.Duration(c.HandoffTimeoutS) * time.Second
}

// HandoffLimit returns the most bytes a handoff may hold.
// A non-positive value is floored to the template default.
func (c Config) HandoffLimit() int64 {
	if c.HandoffMaxBytes <= 0 {
		return defaultHandoffMaxBytes
	}
	return c.HandoffMaxBytes
}

// PollInterval returns the watcher's tick interval.
// A value below one second, non-positive included, is floored to one second so a zero can never busy-spin.
// It floors silently.
func (c Config) PollInterval() time.Duration {
	interval := time.Duration(c.PollIntervalMS) * time.Millisecond
	if interval < pollFloor {
		return pollFloor
	}
	return interval
}
