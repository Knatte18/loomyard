// layoutseams.go sets the board config's data dir and the seams that answer from the resolved worktree layout.

package hubboard

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gatecli"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// Config loads the hub's board config for layout, sets the layout and foreign-hub seams and applies the skip environment.
// It sets no strand name: a caller that writes for a session sets it, and an empty one is the operator.
func Config(layout *lymcwd.Location) (boardengine.Config, error) {
	cfg, err := boardengine.LoadConfig(fabricengine.ConfigDirs(layout), "board")
	if err != nil {
		return boardengine.Config{}, err
	}
	setLayoutSeams(&cfg, layout)
	SetForeignHubSeams(&cfg)
	return boardengine.ApplySkipEnv(cfg), nil
}

// setLayoutSeams gives cfg the board dir of layout's hub and the seams that answer from layout.
// They name the hub and answer for a slug's parent, pair and unfinished run.
// They also judge a task's gate calls and a slug's validity.
func setLayoutSeams(cfg *boardengine.Config, layout *lymcwd.Location) {
	cfg.Path = fabriclayout.BoardDir(layout.HubPath)
	cfg.HubShortname, _ = fabricengine.ReadShortname(fabriclayout.BoltDir(layout.HubPath))
	cfg.ParentOf = func(slug string) (string, error) { return hubgeom.ParentOf(layout, slug) }
	cfg.PairExists = func(slug string) bool { return fabricengine.PairWorktreeStands(layout, slug) }
	cfg.RunUnfinished = func(slug string) bool { return runUnfinished(layout, slug) }
	cfg.GateCallRefused = gatecli.RunAgentCallJudge(layout)
	cfg.ValidateSlug = func(slug string) error {
		fabricConfig, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(layout))
		if err != nil {
			return fmt.Errorf("load the fabric config to judge slug %q: %w", slug, err)
		}
		return fabricengine.ValidatePairSlug(slug, fabricConfig.Dirs())
	}
}
