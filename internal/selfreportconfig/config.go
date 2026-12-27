// config.go defines selfreport.yaml: the Config type, the modes, the template and spec accessors, and LoadConfig.

package selfreportconfig

import (
	_ "embed"
	"fmt"

	"github.com/Knatte18/loomyard/internal/configengine"
	"gopkg.in/yaml.v3"
)

//go:embed template.yaml
var configTemplate string

// ConfigTemplate returns the default YAML template for the selfreport config module.
func ConfigTemplate() string {
	return configTemplate
}

// ModuleName is the config module name selfreport.yaml is loaded under.
const ModuleName = "selfreport"

// AgentIssuesKey is the selfreport.yaml key holding the Mode of the hub's agents.
const AgentIssuesKey = "agent_issues"

// Mode says what happens to a report an agent wants filed as a public issue.
// The zero value files nothing, as ModeOff does.
type Mode string

const (
	// ModeOff files no report.
	ModeOff Mode = "off"
	// ModeAsk puts each report to the operator as a note on the hub's board.
	ModeAsk Mode = "ask"
	// ModeSend lets the agent file the issue itself.
	ModeSend Mode = "send"
)

// Commands a report is handed over with.
const (
	// CreateCommand files a report as a public issue.
	CreateCommand = "lym selfreport create"
	// ProposeCommand puts a report on the hub's board for the operator to file.
	ProposeCommand = "lym selfreport propose"
)

// AgentCommand returns the command an agent hands a report over with under the mode, empty when it may not at all.
func (m Mode) AgentCommand() string {
	switch m {
	case ModeSend:
		return CreateCommand
	case ModeAsk:
		return ProposeCommand
	default:
		return ""
	}
}

// Config represents the resolved selfreport.yaml configuration.
type Config struct {
	// AgentIssues is what happens to the reports of the hub's agents.
	AgentIssues Mode `yaml:"agent_issues"`
}

// KeyName returns the full name of the key that holds the hub's Mode.
func KeyName() string {
	return configengine.KeyName(ModuleName, AgentIssuesKey)
}

// ConfigSpec returns the selfreport module's layered-load spec.
// The module is hub-wide, and its key is a guard, so the local layer refuses it.
func ConfigSpec() configengine.Spec {
	return configengine.Spec{
		Name:       ModuleName,
		Template:   []byte(ConfigTemplate()),
		HubWide:    true,
		Categories: map[string]configengine.Category{AgentIssuesKey: configengine.CategoryGuard},
	}
}

// LoadConfig loads the selfreport module's configuration through the hub-wide layer stack under dirs.
// A hub whose base file is absent gets the template's value.
func LoadConfig(dirs configengine.Dirs) (Config, error) {
	resolved, err := configengine.LoadOrTemplate(dirs, ConfigSpec())
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := yaml.Unmarshal(resolved, &cfg); err != nil {
		return Config{}, configengine.MarkInvalid(fmt.Errorf("unmarshal selfreport config: %w", err))
	}
	switch cfg.AgentIssues {
	case ModeOff, ModeAsk, ModeSend:
		return cfg, nil
	}
	return Config{}, configengine.MarkInvalid(fmt.Errorf(
		"config key %q holds %q; want %s, %s or %s; way forward: run `lym config %s --set %s=<value>` from the hub's prime worktree",
		KeyName(), cfg.AgentIssues, ModeOff, ModeAsk, ModeSend, ModuleName, AgentIssuesKey))
}
