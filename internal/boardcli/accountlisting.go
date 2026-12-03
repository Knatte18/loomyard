// accountlisting.go reads the account each running task of the `list --text` listing runs on.
// The result fills the listing's account column.

package boardcli

import (
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// listedAccountCells returns the account cell of each task of listed that runs on an account, by slug.
// Each cell is the one hubgeom.ListedAccounts reads, such as "account A [1]".
// A task whose account does not read shows as not read, and one warning per listing names every failure.
func listedAccountCells(location *lymcwd.Location, listed []boardengine.BriefTask) map[string]string {
	var slugs []string
	for _, entry := range listed {
		if entry.Kind == boardengine.KindTask {
			slugs = append(slugs, entry.Slug)
		}
	}
	cells := make(map[string]string, len(slugs))
	prime, err := hubgeom.PrimeWithoutGit(location)
	if err != nil {
		logger.Warn("boardcli: the prime did not resolve, listing the accounts as not read", "error", err)
		for _, slug := range slugs {
			cells[slug] = boardengine.ListedAccount{Unread: true}.Text()
		}
		return cells
	}
	accounts, failures := hubgeom.ListedAccounts(prime, slugs)
	if failures != nil {
		logger.Warn("boardcli: some accounts did not read, listing them as not read", "error", failures)
	}
	for slug, account := range accounts {
		cells[slug] = account.Text()
	}
	return cells
}
