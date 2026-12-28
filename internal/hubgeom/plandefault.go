// plandefault.go reads which language a plan that names none is of, from a hub's gate config.

package hubgeom

import (
	"errors"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// PlanDefault returns the default for a plan in l's worktree that names no language.
// A hub whose gate config is not yet written has the default of a hub that lists none.
func PlanDefault(l *lymcwd.Location) (langtable.PlanDefault, error) {
	cfg, err := gateslot.LoadConfig(fabricengine.ConfigDirs(l))
	if err != nil && !errors.Is(err, gateslot.ErrConfigAbsent) {
		return langtable.HubWithLanguages, err
	}
	return cfg.PlanDefault(), nil
}

// planDefaultOrWarn returns the default for a plan in l's worktree that names no language.
// A gate config that fails to load is warned about and gives the default of a hub that lists languages.
func planDefaultOrWarn(l *lymcwd.Location) langtable.PlanDefault {
	planDefault, err := PlanDefault(l)
	if err != nil {
		logger.Warn("hubgeom: could not read the hub's gate config; a plan that names no language is read as a go plan", "error", err)
	}
	return planDefault
}
