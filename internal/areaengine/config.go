// config.go owns the hub-wide area config module: the switch area.enabled that turns a hub's area on,
// and the list area.grants of what the area reaches outside the hub.
// It also tells whether a hub's area is on, from that switch and the area file.

package areaengine

import (
	_ "embed"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"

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

// GrantsKey is the key of the list of what the area reaches outside the hub.
const GrantsKey = "grants"

// SwitchNotice is what a write of the area config module tells the operator.
var SwitchNotice = configengine.KeyName(ConfigModule, EnabledKey) +
	" takes effect at the hub's next start; way forward: stop the hub and start it again to apply it, with `lym area stop` from a host shell for a hub whose area runs"

// Config is the resolved area config of a hub.
type Config struct {
	// Enabled reports whether the hub runs in its closed area.
	Enabled bool `yaml:"enabled"`
	// Grants maps each grant's name to the grant: lym's defaults, with the hub's own grants added by name.
	Grants map[string]Grant `yaml:"grants"`
}

// ConfigTemplate returns the default YAML template of the area config module.
func ConfigTemplate() string {
	return configTemplate
}

// ConfigPerNameMaps returns the area.yaml keys whose entries merge name by name,
// so a hub's file adds a grant to the template's list without restating it.
func ConfigPerNameMaps() []string {
	return []string{GrantsKey}
}

// ConfigSpec returns the area module's layered-load spec.
// The module is hub-wide.
// Its switch turns the area's guard on or off, and its grants widen what the area reaches,
// so the local layer refuses both.
func ConfigSpec() configengine.Spec {
	return configengine.Spec{
		Name:        ConfigModule,
		Template:    []byte(ConfigTemplate()),
		PerNameMaps: ConfigPerNameMaps(),
		HubWide:     true,
		Categories: map[string]configengine.Category{
			EnabledKey: configengine.CategoryGuard,
			GrantsKey:  configengine.CategoryGuard,
		},
	}
}

// LoadConfig loads the area module's configuration through the hub-wide layer stack under dirs.
// A hub whose base file is absent resolves the template, whose switch is off.
// A grant the grant check refuses is an error naming the grant, marked configengine.ErrInvalid.
func LoadConfig(dirs configengine.Dirs) (Config, error) {
	resolved, err := configengine.LoadOrTemplate(dirs, ConfigSpec())
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := yaml.Unmarshal(resolved, &cfg); err != nil {
		return Config{}, configengine.MarkInvalid(fmt.Errorf("unmarshal area config: %w", err))
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Grants)) {
		if err := checkGrant(cfg.Grants[name]); err != nil {
			return Config{}, configengine.MarkInvalid(fmt.Errorf("the grant %s %w",
				configengine.KeyName(ConfigModule, GrantsKey+"."+name), err))
		}
	}
	return cfg, nil
}

// HubConfig loads the area config of the hub at hubPath, a canonical path.
// It reads the hub's board config with no symbolic link followed under hubPath, since agents write that file.
// It fails everywhere but Linux once the hub holds a board config directory.
func HubConfig(hubPath string) (Config, error) {
	open := func(path string) (*os.File, error) { return OpenRegularBeneath(hubPath, path) }
	cfg, err := LoadConfig(configengine.Dirs{Board: fabriclayout.BoltDir(hubPath), OpenLayer: &open})
	if err != nil {
		return Config{}, fmt.Errorf("area: read the area config of the hub %s: %w; way forward: fix or remove %s from a host shell",
			hubPath, err, configengine.ConfigFile(fabriclayout.BoltDir(hubPath), ConfigModule))
	}
	return cfg, nil
}

// Enabled reports whether area.enabled is on in the hub at hubPath, a canonical path.
// It reads the hub's area config as HubConfig does.
func Enabled(hubPath string) (bool, error) {
	cfg, err := HubConfig(hubPath)
	return cfg.Enabled, err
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
