// config.go defines tent.yaml: the Config type, the template and spec accessors, and LoadConfig with its checks.

package tentconfig

import (
	_ "embed"
	"fmt"
	"runtime"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
)

//go:embed template.yaml
var configTemplate string

// ConfigTemplate returns the default YAML template for the tent config module.
func ConfigTemplate() string {
	return configTemplate
}

// ModuleName is the config module name tent.yaml is loaded under.
const ModuleName = "tent"

// The keys of tent.yaml.
const (
	// GatesKey is the switch for what a gate runs.
	GatesKey = "gates"
	// AgentsKey is the list of the kinds of agent.
	AgentsKey = "agents"
)

// Config is the resolved tent.yaml; its zero value starts nothing in a tent.
type Config struct {
	// Gates reports whether what a gate runs starts in a tent.
	Gates bool `yaml:"gates"`
	// Agents are the kinds of agent that start in a tent.
	Agents []agentconfig.Role `yaml:"agents"`
}

// On reports whether anything is to start in a tent.
func (c Config) On() bool {
	return c.Gates || len(c.Agents) > 0
}

// ConfigSpec returns the tent module's layered-load spec.
// The module is hub-wide, and its keys decide what confines a program, so only the hub's own file may hold them.
func ConfigSpec() configengine.Spec {
	return configengine.Spec{
		Name:     ModuleName,
		Template: []byte(ConfigTemplate()),
		HubWide:  true,
		Categories: map[string]configengine.Category{
			GatesKey:  configengine.CategoryGuard,
			AgentsKey: configengine.CategoryGuard,
		},
	}
}

// LoadConfig loads the tent module's hub-wide configuration under dirs.
// A hub whose base file is absent resolves the template, which starts nothing in a tent.
// A kind of agent that is no role lym starts gives an error marked configengine.ErrInvalid, as does a switch on Windows.
func LoadConfig(dirs configengine.Dirs) (Config, error) {
	resolved, err := configengine.LoadOrTemplate(dirs, ConfigSpec())
	if err != nil {
		return Config{}, err
	}
	cfg, err := configengine.Decode[Config](ModuleName, resolved)
	if err != nil {
		return Config{}, err
	}
	if err := cfg.check(runtime.GOOS); err != nil {
		return Config{}, configengine.MarkInvalid(err)
	}
	return cfg, nil
}

// check refuses a kind of agent that is no role lym starts, and any switch that is on where goos is Windows.
func (c Config) check(goos string) error {
	roles := agentconfig.Roles()
	for _, kind := range c.Agents {
		if !slices.Contains(roles, kind) {
			names := make([]string, len(roles))
			for i, role := range roles {
				names[i] = string(role)
			}
			return fmt.Errorf("config key %q names %q, which is no kind of agent lym starts; way forward: the operator uses one of %s, with `lym config %s` from the prime",
				configengine.KeyName(ModuleName, AgentsKey), kind, strings.Join(names, ", "), ModuleName)
		}
	}
	if goos == "windows" && c.On() {
		return fmt.Errorf("config keys %q and %q ask for tents, and Windows has none; way forward: the operator leaves %s false and %s empty, with `lym config %s` from the prime",
			configengine.KeyName(ModuleName, GatesKey), configengine.KeyName(ModuleName, AgentsKey), GatesKey, AgentsKey, ModuleName)
	}
	return nil
}
