// config.go defines creel.yaml: the Config type, the template and spec accessors, and LoadConfig.

package creelconfig

import (
	_ "embed"
	"fmt"

	"github.com/Knatte18/loomyard/internal/configengine"
	"gopkg.in/yaml.v3"
)

//go:embed template.yaml
var configTemplate string

// ConfigTemplate returns the default YAML template for the creel config module.
func ConfigTemplate() string {
	return configTemplate
}

// Module is the config module name creel.yaml is loaded under.
const Module = "creel"

// TrustedHubsKey is the creel.yaml key listing the hubs whose orch this hub obeys.
const TrustedHubsKey = "trusted_hubs"

// SandboxHubsKey is the creel.yaml key listing, by shortname, the hubs of the machine this hub owns as sandboxes.
const SandboxHubsKey = "sandbox_hubs"

// KeyName renders key, a key of creel.yaml, in full, as a message names it.
func KeyName(key string) string {
	return configengine.KeyName(Module, key)
}

// Config represents the resolved creel.yaml configuration.
type Config struct {
	// TrustedHubs lists the repository names, owner/repo, of the hubs whose orch this hub obeys.
	// No entry is validated: a malformed one matches no sender.
	TrustedHubs []string `yaml:"trusted_hubs"`
	// SandboxHubs lists the shortnames of the hubs of the machine this hub owns as sandboxes.
	// This hub's run sessions may write their hub-wide config, bar their creel.yaml, and create tasks on their boards.
	// A dev build made in this hub may bring them up.
	SandboxHubs []string `yaml:"sandbox_hubs"`
}

// ConfigSpec returns the creel module's layered-load spec.
// The module is hub-wide, and its keys set what authority this hub's agents obey or hold, so the local layer refuses it.
func ConfigSpec() configengine.Spec {
	return configengine.Spec{
		Name:     Module,
		Template: []byte(ConfigTemplate()),
		HubWide:  true,
		Categories: map[string]configengine.Category{
			TrustedHubsKey: configengine.CategoryGuard,
			SandboxHubsKey: configengine.CategoryGuard,
		},
		RetiredKeys: map[string]configengine.Category{
			"tented_slack_daily_bytes": configengine.CategoryGuard,
		},
	}
}

// LoadConfig loads the creel module's hub-wide configuration under dirs.
// A hub whose base file is absent resolves the template, which trusts no hub.
func LoadConfig(dirs configengine.Dirs) (Config, error) {
	resolved, err := configengine.LoadOrTemplate(dirs, ConfigSpec())
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := yaml.Unmarshal(resolved, &cfg); err != nil {
		return Config{}, configengine.MarkInvalid(fmt.Errorf("unmarshal creel config: %w", err))
	}
	return cfg, nil
}
