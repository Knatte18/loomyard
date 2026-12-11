// coderun.go implements CodeRunConfiner, which tells an engine the tenter a worktree's code runs inside.

package hubgeom

import (
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// CodeRunConfiner returns the reader of the tenter that lym's own programs run code of l's worktree inside.
// Each call reads the tenting switch through l's config layers and, with it on, makes a check start of tenter.
// An error it returns names its way forward, and the code it was read for must not run.
func CodeRunConfiner(l *lymcwd.Location) func() (tenting.Confinement, error) {
	return func() (tenting.Confinement, error) {
		return shuttleengine.CodeRunConfinement(fabricengine.ConfigDirs(l), l.WorktreePath())
	}
}
