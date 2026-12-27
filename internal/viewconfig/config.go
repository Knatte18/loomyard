// config.go defines the view.yaml configuration: its types, default template, layered-load spec and loader.

package viewconfig

import (
	_ "embed"
	"fmt"

	"github.com/Knatte18/loomyard/internal/configengine"
	"gopkg.in/yaml.v3"
)

//go:embed template.yaml
var configTemplate string

// ConfigTemplate returns the default YAML template for the view config module.
func ConfigTemplate() string {
	return configTemplate
}

// ModuleName is the config module name view.yaml is loaded under.
const ModuleName = "view"

// LayoutsKey is the key that holds the hub view's layouts.
const LayoutsKey = "layouts"

// Config represents the resolved view.yaml configuration.
type Config struct {
	// Layouts are the pages of the hub view, in the order the file lists them.
	Layouts []Layout `yaml:"layouts"`
}

// Layout is one page of the hub view: a named arrangement of tiles.
type Layout struct {
	// Name titles the layout.
	Name string `yaml:"name"`
	// Tiles are the panels placed on the layout's grid.
	Tiles []Tile `yaml:"tiles"`
}

// Tile places one panel on a layout's grid, measured in grid cells.
type Tile struct {
	// Panel names the panel the tile shows.
	Panel string `yaml:"panel"`
	// Col is the grid column of the tile's left edge, counted from 0.
	Col int `yaml:"col"`
	// Row is the grid row of the tile's top edge, counted from 0.
	Row int `yaml:"row"`
	// Width is the number of columns the tile spans.
	Width int `yaml:"width"`
	// Height is the number of rows the tile spans.
	Height int `yaml:"height"`
	// Unknown holds every key of the tile that no other field takes, such as a misspelt one.
	Unknown map[string]any `yaml:",inline"`
}

// ConfigOpenMaps returns the view.yaml keys a layer replaces whole.
// The layouts are the operator's own list: a file holding fewer layouts or tiles than the default loads as written.
func ConfigOpenMaps() []string {
	return []string{LayoutsKey}
}

// ConfigSpec returns the view module's layered-load spec.
// The module is hub-wide, and its layouts belong to a view shared across pairs, so the local layer refuses them.
func ConfigSpec() configengine.Spec {
	return configengine.Spec{
		Name:     ModuleName,
		Template: []byte(ConfigTemplate()),
		HubWide:  true,
		OpenMaps: ConfigOpenMaps(),
		Categories: map[string]configengine.Category{
			LayoutsKey: configengine.CategoryCrossPair,
		},
		HubView: configengine.HubViewKeys{Writable: []string{LayoutsKey}},
	}
}

// LoadConfig loads the view module's hub-wide configuration under dirs.
// A hub whose base file is absent resolves the template, so the view has layouts before the hub is reconciled.
// The layouts are parsed, not validated against any panel.
func LoadConfig(dirs configengine.Dirs) (Config, error) {
	resolved, err := configengine.LoadOrTemplate(dirs, ConfigSpec())
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := yaml.Unmarshal(resolved, &cfg); err != nil {
		return Config{}, configengine.MarkInvalid(fmt.Errorf("unmarshal view config: %w", err))
	}
	return cfg, nil
}
