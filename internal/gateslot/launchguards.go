// launchguards.go reads the gate config facts for a session launch's shell guard:
// the refused raw commands and the hub's language rows.

package gateslot

import (
	"errors"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
)

// LaunchGuards are the gate config facts for a session launch's shell guard.
type LaunchGuards struct {
	// RefuseRaw lists the command prefixes the shell guard refuses to run raw.
	RefuseRaw []string
	// Languages are the rows of the hub's languages, the one of gate.scoper first.
	// It is empty for an absent hub file, and holds the zero row for a scoper that names no row.
	Languages []langtable.Row
}

// LoadLaunchGuards returns the gate.refuse_raw list and the hub's language rows of the gate config under dirs.
// A key it does not read never refuses it:
// when the config fails to load past the layer merge, the list and the rows are still returned,
// and the failure is logged as a warning naming its way forward.
// An absent hub file yields an empty list and no row.
func LoadLaunchGuards(dirs configengine.Dirs) (LaunchGuards, error) {
	cfg, loadErr := LoadConfig(dirs)
	if loadErr == nil {
		return LaunchGuards{RefuseRaw: cfg.RefuseRaw, Languages: cfg.HubLanguageRows()}, nil
	}
	if errors.Is(loadErr, ErrConfigAbsent) {
		return LaunchGuards{}, nil
	}
	resolved, err := configengine.Load(dirs, ConfigSpec())
	if err != nil {
		return LaunchGuards{}, loadErr
	}
	var file struct {
		RefuseRaw []string  `yaml:"refuse_raw"`
		Scoper    string    `yaml:"scoper"`
		Tiers     yaml.Node `yaml:"tiers"`
	}
	if err := yaml.Unmarshal(resolved, &file); err != nil {
		return LaunchGuards{}, loadErr
	}
	if err := decodeRefuseRaw(file.RefuseRaw); err != nil {
		return LaunchGuards{}, withConfigWayForward(err, ConfigFiles(dirs), "")
	}
	logger.Warn("gate config: the config does not load, so the launch reads its "+keyName("refuse_raw")+" list, "+keyName(ScoperKey)+
		" and each tier's scoper alone; every gate call refuses until it is fixed", "error", loadErr)
	languages := Config{Languages: langtable.Shipped(), Scoper: file.Scoper, Tiers: tierScopers(file.Tiers)}
	return LaunchGuards{RefuseRaw: file.RefuseRaw, Languages: languages.HubLanguageRows()}, nil
}

// tierScopers returns the tiers of a gate config's tiers mapping with nothing but the scoper each names.
// A tier that does not decode names none.
func tierScopers(tiers yaml.Node) map[string]Tier {
	var files map[string]struct {
		Scoper string `yaml:"scoper"`
	}
	// The decoder keeps the tiers it could read beside its error, and the caller has reported the broken config.
	_ = tiers.Decode(&files)
	scopers := make(map[string]Tier, len(files))
	for key, file := range files {
		scopers[key] = Tier{Scoper: file.Scoper}
	}
	return scopers
}
