// config.go — configuration for the batcher module.
//
// Loads batcher.yaml through the layer stack and builds the batchifier a named profile describes.

package batcher

import (
	"fmt"
	"maps"
	"slices"

	"github.com/Knatte18/loomyard/internal/configengine"
)

// moduleName is batcher's own config module name.
const moduleName = "batcher"

// config represents the resolved batcher.yaml configuration: the named profiles.
type config struct {
	Profiles map[string]profile `yaml:"profiles"`
}

// profile is one named entry under the batcher.profiles key.
// A nil cost parameter is a missing key, which differs from a zero.
type profile struct {
	Batchifier string             `yaml:"batchifier"`
	Budget     *float64           `yaml:"budget"`
	MaxCards   *int               `yaml:"max_cards"`
	Weights    map[string]float64 `yaml:"weights"`
}

// ConfigPerNameMaps returns the batcher.yaml keys whose entries are named by the operator:
// a layer's profiles add to or override the template's by name, each profile merging key by key,
// and a name the template lacks is kept through reconcile and --set.
func ConfigPerNameMaps() []string {
	return []string{"profiles"}
}

// ConfigSpec returns batcher's layered-load spec.
// The profiles per-name map only shapes batching and meets no category, so the local layer may hold it.
func ConfigSpec() configengine.Spec {
	return configengine.Spec{
		Name:        moduleName,
		Template:    []byte(ConfigTemplate()),
		PerNameMaps: ConfigPerNameMaps(),
		Categories: map[string]configengine.Category{
			profilesKey: configengine.CategoryNone,
		},
		HubView: configengine.HubViewKeys{Writable: []string{profilesKey}},
	}
}

// Named loads batcher.yaml through the layer stack under dirs and builds the batchifier the profile named name describes.
// chooser is the full name of the config key that chose name, which a refusal of the name cites.
// An empty name and identity both resolve to the identity batchifier, even with no profile of that name;
// a configured profile named identity wins over that default.
// An absent base layer resolves the embedded template.
// A refusal of the name or of the config is marked configengine.ErrInvalid.
// The caller must resolve dirs first; Named never resolves the working directory itself.
func Named(dirs configengine.Dirs, name, chooser string) (Batcher, error) {
	cfg, err := loadConfig(dirs)
	if err != nil {
		return nil, err
	}

	if name == "" {
		name = DefaultName
	}
	prof, ok := cfg.Profiles[name]
	if !ok {
		if name == DefaultName {
			return Identity(), nil
		}
		return nil, configengine.MarkInvalid(fmt.Errorf("batcher.yaml: %s %q names no profile under %s", chooser, name, keyName(profilesKey)))
	}
	return buildProfile(name, prof)
}

// LoadProfiles loads batcher.yaml through the layer stack under dirs and builds every profile it holds, keyed by name.
func LoadProfiles(dirs configengine.Dirs) (map[string]Batcher, error) {
	cfg, err := loadConfig(dirs)
	if err != nil {
		return nil, err
	}
	built := make(map[string]Batcher, len(cfg.Profiles))
	for _, name := range slices.Sorted(maps.Keys(cfg.Profiles)) {
		batchifier, err := buildProfile(name, cfg.Profiles[name])
		if err != nil {
			return nil, err
		}
		built[name] = batchifier
	}
	return built, nil
}

// buildProfile builds the batchifier of the profile named name.
func buildProfile(name string, prof profile) (Batcher, error) {
	construct, ok := constructors[prof.Batchifier]
	if !ok {
		return nil, configengine.MarkInvalid(fmt.Errorf("batcher.yaml: %s names an unknown batchifier %q", profileKeyName(name, batchifierLeaf), prof.Batchifier))
	}
	return construct(name, prof)
}

// loadConfig loads and unmarshals batcher.yaml through the layer stack under dirs.
// It degrades to the embedded template on proven absence.
func loadConfig(dirs configengine.Dirs) (config, error) {
	resolved, err := configengine.LoadOrTemplate(dirs, ConfigSpec())
	if err != nil {
		return config{}, err
	}
	return configengine.Decode[config](moduleName, resolved)
}
