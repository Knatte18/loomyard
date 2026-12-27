// config.go defines Config, which mirrors the keys of reed.yaml, and LoadConfig, which reads it.

package reedengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/configengine"
	"gopkg.in/yaml.v3"
)

// PaneMemoryMaxKey is the reed.yaml key of the memory cap, in MiB, of the scope each strand pane runs in.
const PaneMemoryMaxKey = "pane_memory_max_mib"

// Config represents the resolved reed.yaml configuration.
type Config struct {
	Tmux   string `yaml:"tmux"`
	Shell  string `yaml:"shell"`
	Width  int    `yaml:"width"`
	Height int    `yaml:"height"`

	DebugLog string `yaml:"debug_log"`

	Mouse string `yaml:"mouse"`

	Watchdog string `yaml:"watchdog"`

	// OperatorQuietS is the quiet period in seconds after an attached client's last activity on a strand's pane.
	// lym types nothing into that pane while the period lasts.
	OperatorQuietS int `yaml:"operator_quiet_s"`

	// WindowShareMax is the largest declared group size whose strands share one window;
	// a larger group gives each strand a window of its own.
	WindowShareMax int `yaml:"window_share_max"`

	// WindowSplit is the direction a shared window splits in: "width" or "height".
	WindowSplit string `yaml:"window_split"`

	// PaneMemoryMaxMiB is the memory cap, in MiB, of the scope each strand pane runs in.
	PaneMemoryMaxMiB int `yaml:"pane_memory_max_mib"`

	TmuxConf string `yaml:"tmux_conf"`

	// SegmentColors maps a loom segment key to a palette color name.
	SegmentColors map[string]string `yaml:"segment_colors"`

	// Buttons maps each of the groups task, beam and prime to the operator's own list of status-bar button entries.
	// The node is not decoded or validated when the config loads.
	Buttons yaml.Node `yaml:"buttons"`
}

// ConfigOpenMaps returns the reed.yaml groups a layer replaces whole, each the operator's own button list.
func ConfigOpenMaps() []string {
	return []string{"buttons.task", "buttons.beam", "buttons.prime"}
}

// ConfigSpec returns reed's layered-load spec.
// It carries the GOOS template and the per-key classification that decides which keys a local override may hold.
func ConfigSpec() configengine.Spec {
	return configengine.Spec{
		Name:     "reed",
		Template: []byte(ConfigTemplate()),
		Categories: map[string]configengine.Category{
			"tmux":             configengine.CategoryExecutable,
			"shell":            configengine.CategoryExecutable,
			"width":            configengine.CategoryNone,
			"height":           configengine.CategoryNone,
			"debug_log":        configengine.CategoryCrossPair,
			"mouse":            configengine.CategoryCrossPair,
			"watchdog":         configengine.CategoryNone,
			"operator_quiet_s": configengine.CategoryNone,
			"window_share_max": configengine.CategoryNone,
			"window_split":     configengine.CategoryNone,
			PaneMemoryMaxKey:   configengine.CategoryNone,
			"tmux_conf":        configengine.CategorySourcedFile,
			"segment_colors":   configengine.CategoryNone,
			"buttons":          configengine.CategoryExecutable,
		},
		OpenMaps:  ConfigOpenMaps(),
		MovedKeys: map[string]string{"segment_colors.webster": "segment_colors.weaver"},
		RetiredKeys: map[string]configengine.Category{
			"collapsed_rows": configengine.CategoryNone,
			"min_full_rows":  configengine.CategoryNone,
			"selvage":        configengine.CategoryNone,
		},
		HubView: configengine.HubViewKeys{Writable: append(
			configengine.KeysUnder("segment_colors",
				"coordinator", "discussion", "plan", "weaver", "review", "describe", "landing", "darn", "merge"),
			"width", "height", "debug_log", "mouse", "watchdog", "operator_quiet_s", "window_share_max", "window_split",
			PaneMemoryMaxKey,
		)},
	}
}

// windowSplitLayout maps a reed.window_split value to the tmux split flag and layout a shared window uses.
// The empty string reads as "width", the template default.
func windowSplitLayout(raw string) (splitFlag, layout string, err error) {
	switch raw {
	case "", "width":
		return "-h", "even-horizontal", nil
	case "height":
		return "-v", "even-vertical", nil
	}
	return "", "", fmt.Errorf("invalid %s value %q: want \"width\" or \"height\"", keyName("window_split"), raw)
}

// validateWindowConfig refuses a reed.window_split other than "width" or "height" and a negative reed.window_share_max.
// Each message names its key.
func validateWindowConfig(cfg Config) error {
	if _, _, err := windowSplitLayout(cfg.WindowSplit); err != nil {
		return err
	}
	if cfg.WindowShareMax < 0 {
		return fmt.Errorf("invalid %s value %d: want an integer of at least 0", keyName("window_share_max"), cfg.WindowShareMax)
	}
	return nil
}

// LoadConfig loads configuration for the reed module through the layer stack under dirs.
// An absent config file in every layer resolves the embedded template.
// module names the config file to read, so a caller may load a sibling file with reed's shape.
func LoadConfig(dirs configengine.Dirs, module string) (Config, error) {
	spec := ConfigSpec()
	spec.Name = module
	resolved, err := configengine.LoadOrTemplate(dirs, spec)
	if err != nil {
		return Config{}, err
	}

	var cfg Config
	if err := yaml.Unmarshal(resolved, &cfg); err != nil {
		return Config{}, fmt.Errorf("unmarshal reed config: %w", err)
	}

	return cfg, nil
}
