// config.go owns the hub-wide area config module, whose one key area.enabled turns a hub's area on.
// It also tells whether a hub's area is on, from that switch and the area file.

package areaengine

import (
	_ "embed"
	"errors"
	"fmt"
	"os"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

//go:embed template.yaml
var configTemplate string

// ConfigModule is the name of the hub-wide config module that holds the area's switch.
const ConfigModule = "area"

// EnabledKey is the key of the switch that turns a hub's area on.
const EnabledKey = "enabled"

// SwitchNotice is what a write of the area config module tells the operator.
var SwitchNotice = configengine.KeyName(ConfigModule, EnabledKey) +
	" takes effect at the hub's next start; way forward: stop the hub and start it again to apply it, with `lym area stop` from a host shell for a hub whose area runs"

// Config is the resolved area config of a hub.
type Config struct {
	// Enabled reports whether the hub runs in its closed area.
	Enabled bool `yaml:"enabled"`
}

// ConfigTemplate returns the default YAML template of the area config module.
func ConfigTemplate() string {
	return configTemplate
}

// ConfigSpec returns the area module's layered-load spec.
// The module is hub-wide, and its switch turns the area's guard on or off, so the local layer refuses it.
func ConfigSpec() configengine.Spec {
	return configengine.Spec{
		Name:     ConfigModule,
		Template: []byte(ConfigTemplate()),
		HubWide:  true,
		Categories: map[string]configengine.Category{
			EnabledKey: configengine.CategoryGuard,
		},
	}
}

// LoadConfig loads the area module's configuration through the hub-wide layer stack under dirs.
// A hub whose base file is absent resolves the template, whose switch is off.
func LoadConfig(dirs configengine.Dirs) (Config, error) {
	resolved, err := configengine.LoadOrTemplate(dirs, ConfigSpec())
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := yaml.Unmarshal(resolved, &cfg); err != nil {
		return Config{}, configengine.MarkInvalid(fmt.Errorf("unmarshal area config: %w", err))
	}
	return cfg, nil
}

// Enabled reports whether area.enabled is on in the hub at hubPath, a canonical path.
// It reads the hub's board config with no symbolic link followed under hubPath, since agents write that file.
// It fails everywhere but Linux once the hub holds a board config directory.
func Enabled(hubPath string) (bool, error) {
	open := func(path string) (*os.File, error) { return OpenRegularBeneath(hubPath, path) }
	cfg, err := LoadConfig(configengine.Dirs{Board: fabriclayout.BoltDir(hubPath), OpenLayer: &open})
	if err != nil {
		return false, fmt.Errorf("area: read %s of the hub %s: %w; way forward: fix or remove %s from a host shell",
			configengine.KeyName(ConfigModule, EnabledKey), hubPath, err, configengine.ConfigFile(fabriclayout.BoltDir(hubPath), ConfigModule))
	}
	return cfg.Enabled, nil
}

// AreaOn reports whether the area of the hub at hubPath, a canonical path, is on:
// its area file exists in lymConfigDir and its area.enabled is on.
// It reads the switch only when the area file exists.
func AreaOn(lymConfigDir, hubPath string) (bool, error) {
	_, err := os.Stat(AreaFilePath(lymConfigDir, HubKey(hubPath)))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("area: look for the area file of the hub %s: %w", hubPath, err)
	}
	return Enabled(hubPath)
}
