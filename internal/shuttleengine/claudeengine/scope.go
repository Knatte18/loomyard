// scope.go decides a Claude session's scope:
// the plugins, skills, agent types, memory and git status block the session gets.
// It reads the claude.session_scope block, the skills the session preloads and the plugins Claude Code has installed.
// It also declares the settings fields that carry the scope.

package claudeengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/logger"
)

// sessionScopeKey is the key of the claude.session_scope block.
const sessionScopeKey = "session_scope"

// ScopeConfig is the claude.session_scope block:
// whether lym scopes what each session loads, and the skills it turns off in every session.
type ScopeConfig struct {
	// Enabled writes the scope into every session's settings;
	// when off, a session's plugins, skills and memory follow its other settings layers.
	Enabled bool `yaml:"enabled"`
	// SkillsOff names the skills turned off in every session that does not preload them, as Claude Code lists them.
	// A plugin's skill named here stays listed, because Claude Code ignores skillOverrides for an installed plugin's skills.
	SkillsOff []string `yaml:"skills_off"`
	// AgentsOff names the agent types denied to every session but the orch's, as the Agent tool lists them.
	// Claude Code leaves a denied type out of the Agent tool's listing, so no such session carries its description.
	AgentsOff []string `yaml:"agents_off"`
}

// skillOff is the skillOverrides value that turns a skill off.
const skillOff = "off"

// agentTypeDenyFormat renders the permission rule that denies one agent type of the Agent tool.
const agentTypeDenyFormat = "Agent(%s)"

// claudeConfigDirEnv names the variable that moves Claude Code's config directory away from the default.
// The default is claudeConfigDirName under the home directory.
const claudeConfigDirEnv = "CLAUDE_CONFIG_DIR"

// claudeConfigDirName is Claude Code's config directory under the home directory.
const claudeConfigDirName = ".claude"

// installedPluginsPath is the file, relative to Claude Code's config directory, that names each installed plugin.
var installedPluginsPath = filepath.Join("plugins", "installed_plugins.json")

// sessionScope is the part of a settings document that scopes what a session loads.
// Every field is omitted when zero,
// so a document built without a scope carries none of it and leaves each to the session's other settings layers.
type sessionScope struct {
	// EnabledPlugins switches each installed plugin on or off by its id.
	EnabledPlugins map[string]bool `json:"enabledPlugins,omitempty"`
	// SkillOverrides maps a skill's listed name to skillOff.
	SkillOverrides map[string]string `json:"skillOverrides,omitempty"`
	// AutoMemoryEnabled, when set, switches the session's auto-memory; nil leaves it to the other layers.
	AutoMemoryEnabled *bool `json:"autoMemoryEnabled,omitempty"`
	// Env holds the environment variables the session sets, such as the effort its subagents fall back to.
	Env map[string]string `json:"env,omitempty"`
	// IncludeGitInstructions, when set, switches the git status block of the session's system prompt;
	// nil leaves it to the other layers.
	IncludeGitInstructions *bool `json:"includeGitInstructions,omitempty"`
	// Permissions holds the permission rules the scope adds; Claude Code joins them with every other layer's.
	Permissions *scopePermissions `json:"permissions,omitempty"`
}

// scopePermissions is the permissions object of a session scope.
type scopePermissions struct {
	// Deny lists the permission rules that refuse a call, such as the rule denying one agent type.
	Deny []string `json:"deny"`
}

// resolveSessionScope returns the scope of a session from its preloaded skills and the installed plugin ids.
// A disabled cfg returns the zero scope.
// Otherwise an installed plugin is on exactly when the session preloads a skill listed under the plugin's name;
// it is off.
// Every skill of cfg.SkillsOff the session does not preload is off.
// The board policy's project skill is off in a session that does not preload it.
// It is rendered into every worktree, so nothing else hides it.
// A plugin that is on lists all of its skills: no setting hides one skill of it.
// The orch session alone keeps its auto-memory, its git status block and every agent type;
// every other session has the first two off and is denied each agent type of cfg.AgentsOff.
// The Agent tool itself stays, so every session keeps the same tool set.
func resolveSessionScope(cfg ScopeConfig, installed []string, preloaded []string, orch bool) sessionScope {
	if !cfg.Enabled {
		return sessionScope{}
	}
	loaded := map[string]bool{}
	namespaces := map[string]bool{}
	for _, skill := range preloaded {
		loaded[skill] = true
		if namespace, _, qualified := strings.Cut(skill, ":"); qualified {
			namespaces[namespace] = true
		}
	}

	plugins := map[string]bool{}
	for _, id := range installed {
		name, _, _ := strings.Cut(id, "@")
		plugins[id] = namespaces[name]
	}
	overrides := map[string]string{}
	for _, skill := range cfg.SkillsOff {
		if !loaded[skill] {
			overrides[skill] = skillOff
		}
	}
	if !loaded[agentconfig.BoardPolicySkill] {
		overrides[agentconfig.BoardPolicySkill] = skillOff
	}

	var scope sessionScope
	if len(plugins) > 0 {
		scope.EnabledPlugins = plugins
	}
	if len(overrides) > 0 {
		scope.SkillOverrides = overrides
	}
	if !orch {
		memory, gitInstructions := false, false
		scope.AutoMemoryEnabled = &memory
		scope.IncludeGitInstructions = &gitInstructions
		if len(cfg.AgentsOff) > 0 {
			deny := make([]string, 0, len(cfg.AgentsOff))
			for _, agentType := range cfg.AgentsOff {
				deny = append(deny, fmt.Sprintf(agentTypeDenyFormat, agentType))
			}
			scope.Permissions = &scopePermissions{Deny: deny}
		}
	}
	return scope
}

// sessionScopeFor returns the scope of a session that preloads skills and has the given strand role.
// It reads the installed plugins from configDir, the Claude Code config directory the session launches with.
// A directory or plugins file it cannot read is logged and names no plugin,
// so the scope still turns off cfg's skills.
// A session that is not the orch still loses its memory, its git status block and the agent types of cfg.AgentsOff.
func (c *Claude) sessionScopeFor(cfg ScopeConfig, skills []string, role, configDir string) sessionScope {
	if !cfg.Enabled {
		return sessionScope{}
	}
	installed, err := c.installedPlugins(configDir)
	if err != nil {
		logger.Warn("claudeengine: the session's scope names no installed plugin", "err", err)
	}
	return resolveSessionScope(cfg, installed, skills, agentname.MatchesRole(role, agentname.RoleOrch))
}

// installedPlugins reads the ids of the plugins installed under configDir, the launch's config directory.
func (c *Claude) installedPlugins(configDir string) ([]string, error) {
	return readInstalledPlugins(c.effectiveConfigDir(configDir))
}

// effectiveConfigDir returns the config directory a launch reads its plugins, user instructions and skills from.
// An engine holding a config directory of its own uses that one, and otherwise the launch's, launchedDir.
func (c *Claude) effectiveConfigDir(launchedDir string) string {
	if c.claudeDir != "" {
		return c.claudeDir
	}
	return launchedDir
}

// claudeConfigDir returns Claude Code's config directory:
// the directory claudeConfigDirEnv names, else claudeConfigDirName under the home directory.
func claudeConfigDir() (string, error) {
	if dir := os.Getenv(claudeConfigDirEnv); dir != "" {
		return dir, nil
	}
	home, err := claudeHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve the home directory: %w", err)
	}
	return filepath.Join(home, claudeConfigDirName), nil
}

// readInstalledPlugins returns the sorted `<name>@<marketplace>` ids of the plugins configDir names as installed.
// These are the keys Claude Code's enabledPlugins setting takes.
// An absent plugins file names none.
func readInstalledPlugins(configDir string) ([]string, error) {
	path := filepath.Join(configDir, installedPluginsPath)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read installed plugins: %w", err)
	}
	var file struct {
		Plugins map[string]json.RawMessage `json:"plugins"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("parse installed plugins %s: %w", path, err)
	}

	ids := make([]string, 0, len(file.Plugins))
	for id := range file.Plugins {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids, nil
}
