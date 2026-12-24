// overviewaccounts.go draws the account block of a beam's window and of `lym beam status`:
// each of the hub's Claude accounts registered on the machine with its letters, number, windows and forecasts.

package battencli

import (
	"cmp"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/durfmt"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

const (
	// accountsHeading heads the account block.
	accountsHeading = "accounts"
	// accountRefresh is how long the window draws one read of the accounts before it reads them again.
	accountRefresh = 30 * time.Second
)

// AccountLines draws overview at now.
// It gives a heading, each account's lines, one naming the account a fresh auto session takes, and one per warning.
// An account takes a line for an active usage limit's block and one per window,
// its letters and number on its first line only and padded so every account's lines align.
// A window shows its use, reading age, forecast and time to its reset, with a reading older than its window marked stale.
// A window the account's plan lacks, or one the account never reported, is named as such.
// Each launch that waits for account room takes a line after the next auto one.
// That line names its worktree, its kind of session and the account that refuses it with the forecast.
// It ends with how long the launch has waited.
func AccountLines(overview shuttleengine.AccountOverview, now time.Time) []string {
	lines := []string{accountsHeading}
	nameWidth := 0
	for _, account := range overview.Accounts {
		nameWidth = max(nameWidth, len(account.Name))
	}
	for _, account := range overview.Accounts {
		name := account.Name
		for _, line := range boardengine.AccountUsageLines(hubAccountOf(account), now) {
			lines = append(lines, fmt.Sprintf("  %-*s  %s", nameWidth, name, line))
			name = ""
		}
	}
	if overview.NextReason != "" {
		lines = append(lines, "  next auto: "+cmp.Or(overview.Next, "none")+": "+overview.NextReason)
	}
	for _, wait := range overview.Waits {
		line := fmt.Sprintf("  launch %s %s: waits on account room on %s", wait.Worktree, wait.Kind, renderAccountPick(wait.Account))
		if wait.Forecast != "" {
			line += ", forecast " + wait.Forecast
		}
		lines = append(lines, line+", for "+durfmt.FormatMinutes(now.Sub(wait.Since)))
	}
	for _, warning := range overview.Warnings {
		lines = append(lines, "  warning: "+warning)
	}
	return lines
}

// hubAccountOf returns account in the form the account usage lines draw.
func hubAccountOf(account shuttleengine.AccountUsage) boardengine.HubAccount {
	shown := boardengine.HubAccount{BlockedUntil: account.BlockedUntil}
	for _, window := range account.Windows {
		shown.Windows = append(shown.Windows, boardengine.HubAccountWindow(window))
	}
	return shown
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
