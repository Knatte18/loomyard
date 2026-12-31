// config.go defines tent.yaml: the Config type, the template and spec accessors, and LoadConfig with its checks.

package tentconfig

import (
	_ "embed"
	"fmt"
	"regexp"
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
	// OutsideTiersKey is the list of the tiers that run outside a tent.
	OutsideTiersKey = "outside_tiers"
)

// KindBurlerFixer is the kind of agent that fixes what a review found.
// It runs under the skills of agentconfig.RoleBurler and writes code, which the reviewers of that role never do,
// so the switch names it by itself.
const KindBurlerFixer agentconfig.Role = "burler-fixer"

// tierNames is the grammar of a tier's name.
var tierNames = regexp.MustCompile(`^tier(0|[1-9][0-9]*)$`)

// Config is the resolved tent.yaml; its zero value starts nothing in a tent.
type Config struct {
	// Gates reports whether what a gate runs starts in a tent.
	Gates bool `yaml:"gates"`
	// Agents are the kinds of agent that start in a tent, each a role lym starts or KindBurlerFixer.
	Agents []agentconfig.Role `yaml:"agents"`
	// OutsideTiers names the tiers that run outside a tent whatever Gates says, such as "tier7".
	OutsideTiers []string `yaml:"outside_tiers"`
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
			GatesKey:        configengine.CategoryGuard,
			AgentsKey:       configengine.CategoryGuard,
			OutsideTiersKey: configengine.CategoryGuard,
		},
	}
}

// LoadConfig loads the tent module's hub-wide configuration under dirs.
// A hub whose base file is absent resolves the template, which starts nothing in a tent.
// A word that is no kind of agent gives an error marked configengine.ErrInvalid.
// So does a word that is no tier's name, and a switch on Windows.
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

// check refuses a word that is no kind of agent and an outside tier that is no tier's name.
// It also refuses any switch that is on where goos is Windows.
func (c Config) check(goos string) error {
	kinds := append(slices.Clone(agentconfig.Roles()), KindBurlerFixer)
	for _, kind := range c.Agents {
		if !slices.Contains(kinds, kind) {
			names := make([]string, len(kinds))
			for i, known := range kinds {
				names[i] = string(known)
			}
			return fmt.Errorf("config key %q names %q, which is no kind of agent lym starts; way forward: the operator uses one of %s, with `lym config %s` from the prime",
				configengine.KeyName(ModuleName, AgentsKey), kind, strings.Join(names, ", "), ModuleName)
		}
	}
	for _, tier := range c.OutsideTiers {
		if !tierNames.MatchString(tier) {
			return fmt.Errorf("config key %q names %q, which is no tier's name; way forward: the operator writes each tier as gate.tiers names it, such as tier7, with `lym config %s` from the prime",
				configengine.KeyName(ModuleName, OutsideTiersKey), tier, ModuleName)
		}
	}
	if goos == "windows" && c.On() {
		return fmt.Errorf("config keys %q and %q ask for tents, and Windows has none; way forward: the operator leaves %s false and %s empty, with `lym config %s` from the prime",
			configengine.KeyName(ModuleName, GatesKey), configengine.KeyName(ModuleName, AgentsKey), GatesKey, AgentsKey, ModuleName)
	}
	return nil
}
