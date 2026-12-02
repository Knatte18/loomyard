// accountlisting.go resolves the account each entry of the `list --text` listing uses.
// The result fills the listing's account column.

package boardcli

import (
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// listedAccountCells returns the account cell of each entry of listed by slug, from one read of the board at boardDir.
// Each cell is the one hubgeom.ListedAccounts resolves, such as "account auto → B (inherited)".
// An entry that does not resolve shows as not read, and one warning per listing names every failure.
func listedAccountCells(location *lymcwd.Location, boardDir string, listed []boardengine.BriefTask) map[string]string {
	cells := make(map[string]string, len(listed))
	prime, err := hubgeom.PrimeWithoutGit(location)
	var tasks []boardengine.Task
	if err == nil {
		tasks, err = boardengine.ReadTasks(boardDir)
	}
	if err != nil {
		logger.Warn("boardcli: the accounts did not read, listing them as not read", "error", err)
		for _, entry := range listed {
			cells[entry.Slug] = boardengine.ListedAccount{Unread: true}.Text()
		}
		return cells
	}
	entries := make([]hubgeom.ListedEntry, 0, len(listed))
	for _, entry := range listed {
		entries = append(entries, hubgeom.ListedEntry{Slug: entry.Slug, Kind: entry.Kind})
	}
	accounts, failures := hubgeom.ListedAccounts(prime, tasks, entries)
	if failures != nil {
		logger.Warn("boardcli: some accounts did not read, listing them as not read", "error", failures)
	}
	for slug, account := range accounts {
		cells[slug] = account.Text()
	}
	return cells
}
