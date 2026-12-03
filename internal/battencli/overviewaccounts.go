// overviewaccounts.go draws the account block of a beam's window and of `lym beam status`:
// each of the hub's Claude accounts registered on the machine with its letters, number, windows and forecasts.

package battencli

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/durfmt"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

const (
	// accountsHeading heads the account block.
	accountsHeading = "accounts"
	// accountRefresh is how long the window draws one read of the accounts before it reads them again.
	accountRefresh = 30 * time.Second
	// accountResetLayout formats when a usage window resets or a block ends.
	accountResetLayout = "Jan 2 15:04 UTC"
)

// AccountLines draws overview at now.
// It gives a heading, one line per account, one naming the account a fresh auto session takes, and one per warning.
// An account's line names it by its letters and number, then an active usage limit's block, then each window.
// A window shows its use, reset, reading age and forecast, with a reading older than its window marked stale.
// A window the account's plan lacks, or one the account never reported, is named as such.
func AccountLines(overview shuttleengine.AccountOverview, now time.Time) []string {
	lines := []string{accountsHeading}
	for _, account := range overview.Accounts {
		var parts []string
		if !account.BlockedUntil.IsZero() {
			parts = append(parts, "blocked until "+account.BlockedUntil.UTC().Format(accountResetLayout))
		}
		for _, window := range account.Windows {
			parts = append(parts, accountWindowText(window, now))
		}
		lines = append(lines, "  "+account.Name+": "+strings.Join(parts, " · "))
	}
	if overview.NextReason != "" {
		lines = append(lines, "  next auto: "+cmp.Or(overview.Next, "none")+": "+overview.NextReason)
	}
	for _, warning := range overview.Warnings {
		lines = append(lines, "  warning: "+warning)
	}
	return lines
}

// accountWindowText draws one usage window at now.
func accountWindowText(window shuttleengine.UsageWindow, now time.Time) string {
	switch {
	case window.Absent:
		return window.Label + " absent"
	case !window.Read:
		return window.Label + " not reported"
	}
	text := fmt.Sprintf("%s %g%% used, resets %s", window.Label, window.UsedPercentage, window.ResetsAt.UTC().Format(accountResetLayout))
	if !window.ReadAt.IsZero() {
		text += ", read " + durfmt.FormatMinutes(now.Sub(window.ReadAt)) + " ago"
	}
	if window.Stale {
		text += ", stale"
	}
	return text + fmt.Sprintf(", forecast %.0f%%", window.Forecast)
}

// accountBlock draws a window's account block from reads of the accounts.
// It reads them again once accountRefresh has passed.
// It is not safe for concurrent use.
type accountBlock struct {
	// read reads the accounts; kept is false when no engine keeps accounts.
	read func() (overview shuttleengine.AccountOverview, kept bool, err error)
	// readAt is the time of the last read, zero before the first.
	readAt   time.Time
	overview shuttleengine.AccountOverview
	kept     bool
	err      error
}

// lines draws the block at now: nothing when no engine keeps accounts, and the read's error in place of the accounts.
func (b *accountBlock) lines(now time.Time) []string {
	if b.readAt.IsZero() || now.Sub(b.readAt) >= accountRefresh {
		b.overview, b.kept, b.err = b.read()
		b.readAt = now
		if b.err != nil {
			logger.Debug("batten: reading the accounts for the overview failed", "err", b.err)
		}
	}
	switch {
	case !b.kept:
		return nil
	case b.err != nil:
		return []string{accountsHeading, "  not read: " + firstLine(b.err.Error())}
	}
	return AccountLines(b.overview, now)
}
