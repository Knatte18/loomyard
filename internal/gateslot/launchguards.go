// launchguards.go reads the gate config facts a session launch builds its shell guard over:
// the refused raw commands and the hub's language row.

package gateslot

import (
	"errors"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
)

// LaunchGuards are the gate config facts a session launch builds its shell guard over.
type LaunchGuards struct {
	// RefuseRaw lists the command prefixes the shell guard refuses to run raw.
	RefuseRaw []string
	// Language is the row of the language table the hub's gate.scoper names.
	// It is the zero row for an absent hub file, and for a scoper naming no row when the full load fails.
	Language langtable.Row
}

// LoadLaunchGuards returns the gate.refuse_raw list and the language row of the gate config under dirs.
// A session launch builds its shell guard over them.
// A launch runs no gate, so a key it does not read never refuses it:
// when the full load fails past the layer merge, the list and gate.scoper are read from the merged stack alone,
// and the failure is logged as a warning naming its way forward.
// An absent hub file yields an empty list and the zero row.
// A stack that does not merge returns the full load's error.
// A gate.refuse_raw list that is itself invalid returns that list's error with the gate config's way forward.
func LoadLaunchGuards(dirs configengine.Dirs) (LaunchGuards, error) {
	cfg, loadErr := LoadConfig(dirs)
	if loadErr == nil {
		return LaunchGuards{RefuseRaw: cfg.RefuseRaw, Language: cfg.Language()}, nil
	}
	if errors.Is(loadErr, ErrConfigAbsent) {
		return LaunchGuards{}, nil
	}
	resolved, err := configengine.Load(dirs, ConfigSpec())
	if err != nil {
		return LaunchGuards{}, loadErr
	}
	var file struct {
		RefuseRaw []string `yaml:"refuse_raw"`
		Scoper    string   `yaml:"scoper"`
	}
	if err := yaml.Unmarshal(resolved, &file); err != nil {
		return LaunchGuards{}, loadErr
	}
	if err := decodeRefuseRaw(file.RefuseRaw); err != nil {
		return LaunchGuards{}, withConfigWayForward(err, ConfigFiles(dirs), "")
	}
	logger.Warn("gate config: the config does not load, so the launch reads its "+keyName("refuse_raw")+" list and "+keyName(ScoperKey)+
		" alone; every gate call refuses until it is fixed", "error", loadErr)
	language, _ := langtable.Shipped().Lookup(file.Scoper)
	return LaunchGuards{RefuseRaw: file.RefuseRaw, Language: language}, nil
}
