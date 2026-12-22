// tentaccounts.go implements TentAccounts, the reader of the account a start inside tenter runs on.

package hubgeom

import (
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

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
