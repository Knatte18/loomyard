// config.go defines report.yaml: the Config type, the template and spec accessors, and LoadConfig.

package reportconfig

import (
	_ "embed"
	"fmt"

	"github.com/Knatte18/loomyard/internal/configengine"
	"gopkg.in/yaml.v3"
)

//go:embed template.yaml
var configTemplate string

// ConfigTemplate returns the default YAML template for the report config module.
func ConfigTemplate() string {
	return configTemplate
}

// configModule is the config module name report.yaml is loaded under.
const configModule = "report"

// costMinRunsKey is the report.yaml key holding the run count a cost cell needs before it shows figures.
const costMinRunsKey = "cost_min_runs"

// eventRetentionDaysKey is the report.yaml key holding the days the hub's event record keeps a line.
const eventRetentionDaysKey = "event_retention_days"

// Config represents the resolved report.yaml configuration.
type Config struct {
	// CostMinRuns is the number of runs a cell of the cost report needs before it shows its figures;
	// below that the cell shows "too few runs" instead.
	CostMinRuns int `yaml:"cost_min_runs"`
	// EventRetentionDays is the number of days the hub's event record keeps a line;
	// an append drops the lines past it once one stands a day beyond it.
	EventRetentionDays int `yaml:"event_retention_days"`
}

// ConfigSpec returns the report module's layered-load spec.
// The module is hub-wide, and the local layer refuses both keys:
// the cost key decides which cost figures the raddle agent prices a proposal from,
// and the retention key bounds the one record every machine of the hub shares.
func ConfigSpec() configengine.Spec {
	return configengine.Spec{
		Name:     configModule,
		Template: []byte(ConfigTemplate()),
		HubWide:  true,
		Categories: map[string]configengine.Category{
			costMinRunsKey:        configengine.CategoryCrossPair,
			eventRetentionDaysKey: configengine.CategoryCrossPair,
		},
	}
}

// LoadConfig loads and unmarshals the report module's configuration through the hub-wide layer stack under dirs.
// A hub whose base file is absent resolves the template, so a report never fails on a hub not yet reconciled.
// It refuses a report.cost_min_runs or a report.event_retention_days under 1, naming the key and the way forward.
func LoadConfig(dirs configengine.Dirs) (Config, error) {
	resolved, err := configengine.LoadOrTemplate(dirs, ConfigSpec())
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := yaml.Unmarshal(resolved, &cfg); err != nil {
		return Config{}, configengine.MarkInvalid(fmt.Errorf("unmarshal report config: %w", err))
	}
	for _, check := range []struct {
		key, unit string
		value     int
	}{
		{costMinRunsKey, "runs", cfg.CostMinRuns},
		{eventRetentionDaysKey, "days", cfg.EventRetentionDays},
	} {
		if check.value < 1 {
			return Config{}, configengine.MarkInvalid(fmt.Errorf("config key %q holds %d; want an integer of at least 1; way forward: run `lym config report --set %s=<%s>`", configengine.KeyName(configModule, check.key), check.value, check.key, check.unit))
		}
	}
	return cfg, nil
}
