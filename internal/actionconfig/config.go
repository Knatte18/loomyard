// config.go defines action.yaml: the config and script types, the default template, the load spec and the loading.

package actionconfig

import (
	_ "embed"
	"fmt"
	"maps"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

//go:embed template.yaml
var configTemplate string

// ConfigTemplate returns the default YAML template for the action config module.
func ConfigTemplate() string {
	return configTemplate
}

// ModuleName is the config module name action.yaml is loaded under.
const ModuleName = "action"

// ScriptsKey is the key that maps a script's name to its settings.
const ScriptsKey = "scripts"

// The keys of one script's entry.
const (
	commandKey         = "command"
	timeoutMinKey      = "timeout_min"
	operatorReleaseKey = "operator_release"
	replacesLymKey     = "replaces_lym"
	holdsLandingsKey   = "holds_landings"
)

// defaultTimeoutMin is the minutes a script may run when its entry sets no timeout.
const defaultTimeoutMin = 60

// Script is one command an action may run.
type Script struct {
	// Command is the shell command the script runs; it is never blank.
	Command string
	// TimeoutMin is the number of minutes the command may run, at least 1.
	TimeoutMin int
	// OperatorRelease leaves the release of every action that names the script to the operator.
	OperatorRelease bool
	// ReplacesLym marks a script that installs a new lym binary.
	// Its success counts only once the process that settles the action runs that binary.
	ReplacesLym bool
	// HoldsLandings lets an action that names the script hold back the landing of named tasks until it is done.
	HoldsLandings bool
}

// Config is the resolved action.yaml.
type Config struct {
	// Scripts maps a script's name to the script; it is never nil in a loaded config.
	Scripts map[string]Script
}

// Names returns the names of the configured scripts in sorted order.
func (c Config) Names() []string {
	return slices.Sorted(maps.Keys(c.Scripts))
}

// DeployScript returns the name of the script that deploys lym:
// the one that installs a new lym binary and leaves its release to the operator.
// Exactly one script must do both.
func (c Config) DeployScript() (string, error) {
	var deploys []string
	for _, name := range c.Names() {
		if script := c.Scripts[name]; script.OperatorRelease && script.ReplacesLym {
			deploys = append(deploys, name)
		}
	}
	switch len(deploys) {
	case 0:
		return "", fmt.Errorf("this hub has no deploy script: no script under %s sets both %s and %s",
			configengine.KeyName(ModuleName, ScriptsKey), operatorReleaseKey, replacesLymKey)
	case 1:
		return deploys[0], nil
	}
	return "", fmt.Errorf("the scripts %s under %s each set both %s and %s, so none is the one deploy script",
		strings.Join(deploys, ", "), configengine.KeyName(ModuleName, ScriptsKey), operatorReleaseKey, replacesLymKey)
}

// ConfigPerNameMaps returns the action.yaml keys whose entries the operator names.
func ConfigPerNameMaps() []string {
	return []string{ScriptsKey}
}

// ConfigSpec returns the action module's layered-load spec.
// The module is hub-wide and its scripts are commands lym runs, so only the hub's own file may hold them.
func ConfigSpec() configengine.Spec {
	return configengine.Spec{
		Name:        ModuleName,
		Template:    []byte(ConfigTemplate()),
		PerNameMaps: ConfigPerNameMaps(),
		// The template names no script, so the keys a set reaches inside one are declared here.
		OpenMapShapes: map[string]*yamlengine.Shape{
			ScriptsKey: {Entries: &yamlengine.Shape{Fields: map[string]*yamlengine.Shape{
				commandKey:         {Text: true},
				timeoutMinKey:      {},
				operatorReleaseKey: {},
				replacesLymKey:     {},
				holdsLandingsKey:   {},
			}}},
		},
		HubWide: true,
		Categories: map[string]configengine.Category{
			ScriptsKey: configengine.CategoryExecutable,
		},
	}
}

// scriptEntry is one entry of the scripts map as the file holds it.
type scriptEntry struct {
	Command         string `yaml:"command"`
	TimeoutMin      *int   `yaml:"timeout_min"`
	OperatorRelease bool   `yaml:"operator_release"`
	ReplacesLym     bool   `yaml:"replaces_lym"`
	HoldsLandings   bool   `yaml:"holds_landings"`
	// Unknown holds every key no other field takes, such as a misspelt one.
	Unknown map[string]any `yaml:",inline"`
}

// LoadConfig loads the action module's hub-wide configuration under dirs.
// A hub whose base file is absent resolves the template, which names no script.
// An invalid entry gives an error marked configengine.ErrInvalid that names the full key.
func LoadConfig(dirs configengine.Dirs) (Config, error) {
	resolved, err := configengine.LoadOrTemplate(dirs, ConfigSpec())
	if err != nil {
		return Config{}, err
	}
	var file struct {
		Scripts map[string]scriptEntry `yaml:"scripts"`
	}
	if err := yaml.Unmarshal(resolved, &file); err != nil {
		return Config{}, configengine.MarkInvalid(fmt.Errorf("unmarshal action config: %w", err))
	}
	cfg := Config{Scripts: make(map[string]Script, len(file.Scripts))}
	for _, name := range slices.Sorted(maps.Keys(file.Scripts)) {
		script, err := file.Scripts[name].script(name)
		if err != nil {
			return Config{}, configengine.MarkInvalid(err)
		}
		cfg.Scripts[name] = script
	}
	return cfg, nil
}

// script returns the entry as the script called name, with the default timeout filled in.
func (e scriptEntry) script(name string) (Script, error) {
	entryKey := configengine.KeyName(ModuleName, ScriptsKey+"."+name)
	if len(e.Unknown) > 0 {
		unknown := slices.Sorted(maps.Keys(e.Unknown))
		return Script{}, fmt.Errorf("config key %q is no key of a script; way forward: the operator removes it, or uses %q, %q, %q, %q or %q, with `lym config action` from the prime",
			entryKey+"."+unknown[0],
			configengine.KeyName(ModuleName, ScriptsKey+"."+name+"."+commandKey),
			configengine.KeyName(ModuleName, ScriptsKey+"."+name+"."+timeoutMinKey),
			configengine.KeyName(ModuleName, ScriptsKey+"."+name+"."+operatorReleaseKey),
			configengine.KeyName(ModuleName, ScriptsKey+"."+name+"."+replacesLymKey),
			configengine.KeyName(ModuleName, ScriptsKey+"."+name+"."+holdsLandingsKey))
	}
	if strings.TrimSpace(e.Command) == "" {
		return Script{}, fmt.Errorf("config key %q is empty, and a script needs a command; way forward: the operator sets it, or removes the script, with `lym config action` from the prime", entryKey+"."+commandKey)
	}
	timeout := defaultTimeoutMin
	if e.TimeoutMin != nil {
		timeout = *e.TimeoutMin
	}
	if timeout < 1 {
		return Script{}, fmt.Errorf("config key %q is %d, and a timeout is at least 1 minute; way forward: the operator sets a positive number, or removes the key to get %d minutes, with `lym config action` from the prime", entryKey+"."+timeoutMinKey, timeout, defaultTimeoutMin)
	}
	return Script{Command: e.Command, TimeoutMin: timeout, OperatorRelease: e.OperatorRelease, ReplacesLym: e.ReplacesLym, HoldsLandings: e.HoldsLandings}, nil
}
