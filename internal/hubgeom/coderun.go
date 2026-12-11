// coderun.go implements CodeRunConfiner, which tells an engine the tenter a worktree's code runs inside.
// It also implements TentAccounts, the reader of the account a start inside tenter runs on.

package hubgeom

import (
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// CodeRunConfiner returns the reader of the tenter that lym's own programs run code of l's worktree inside.
// Each call reads the tenting switch through l's config layers and, with it on, makes a check start of tenter.
// The code runs on the account TentAccounts reads for l.
// An error it returns names its way forward, and the code it was read for must not run.
func CodeRunConfiner(l *lymcwd.Location) func() (tenting.Confinement, error) {
	return func() (tenting.Confinement, error) {
		return shuttleengine.CodeRunConfinement(fabricengine.ConfigDirs(l), l.WorktreePath(), l.AnchorPath(), TentAccounts(l))
	}
}

// TentAccounts returns the reader of the account a start inside tenter from l's worktree runs on.
// The reader is built over l's config layers and told l's worktree.
// It returns nil when no registered engine keeps accounts.
func TentAccounts(l *lymcwd.Location) shuttleengine.TentAccountReader {
	keeper, ok := shuttleengines.AccountKeeper(fabricengine.ConfigDirs(l), EngineWorktree(l))
	if !ok {
		return nil
	}
	reader, _ := keeper.(shuttleengine.TentAccountReader)
	return reader
}
