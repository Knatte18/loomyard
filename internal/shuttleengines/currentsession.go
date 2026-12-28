// currentsession.go builds the rewrite of a strand's resume line from the worktree's own shuttle config.

package shuttleengines

import (
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// CurrentSessionRevival returns a rewrite of a strand's stored line that names the session a resume of its run continues.
// The result then passes through next.
// dirs are the config layers of the worktree and anchorPath its anchor.
// A line whose run's session cannot be read keeps the session it names.
func CurrentSessionRevival(dirs configengine.Dirs, anchorPath string, next func(line string) string) func(strand reedengine.Strand, line string) string {
	load := func() (shuttleengine.Config, shuttleengine.EngineSet, error) {
		cfg, err := shuttleengine.LoadConfig(dirs, "shuttle")
		if err != nil {
			return shuttleengine.Config{}, shuttleengine.EngineSet{}, err
		}
		engines, err := New(cfg, dirs)
		return cfg, engines, err
	}
	return shuttleengine.CurrentSessionRevival(load, anchorPath, next)
}
