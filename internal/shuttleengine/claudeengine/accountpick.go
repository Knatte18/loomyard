// accountpick.go holds the rules that pick a numbered account for a worktree.
// They are pure functions over the registered accounts and the usage records.
// The login check is the one exception, since it stats the account's directory.

package claudeengine

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// credentialsFileName is the file a logged-in Claude account's config directory holds.
const credentialsFileName = ".credentials.json"

// minimumResetLead is the least time to a reset the pace of a window's expiry is judged over,
// so a reading about to reset ranks high but never divides by zero.
const minimumResetLead = time.Minute

// hasHeadroom reports whether an account whose usage record is usage may take a worktree at now:
// it has none while a usage limit blocks it.
func hasHeadroom(usage usageRecord, now time.Time) bool {
	return !usage.BlockedUntil.After(now)
}

// quotaExpiry is the window of an account whose headroom a reset would discard fastest if no session spent it.
// Its zero value is an account with no headroom to discard.
type quotaExpiry struct {
	// window names the window, empty when no window has headroom.
	window string
	// headroom is the window's headroom in percentage points: 100 less its use,
	// and no more than any longer window with a reading ahead of now leaves.
	headroom float64
	// resetsIn is the time to the window's reset, the window's whole length for a fresh window.
	resetsIn time.Duration
	// fresh reports that the window has no reading ahead of now, so it counts as just started.
	fresh bool
}

// rate returns the headroom the window's reset discards per hour of the time left, in percentage points.
func (e quotaExpiry) rate() float64 {
	if e.window == "" {
		return 0
	}
	return e.headroom / max(e.resetsIn, minimumResetLead).Hours()
}

// text describes the expiry for a report, such as `five_hour: 40% headroom, resets in 0h30m, 80.0%/h`.
func (e quotaExpiry) text() string {
	if e.window == "" {
		return "no headroom expires unused"
	}
	reset := "resets in " + durationText(e.resetsIn)
	if e.fresh {
		reset = "a fresh window of " + durationText(e.resetsIn)
	}
	return fmt.Sprintf("%s: %g%% headroom, %s, %.1f%%/h", e.window, e.headroom, reset, e.rate())
}

// durationText renders d in whole hours and minutes, such as `4h05m`.
func durationText(d time.Duration) string {
	minutes := int(d.Round(time.Minute) / time.Minute)
	return fmt.Sprintf("%dh%02dm", minutes/60, minutes%60)
}

// expiringQuota returns the window whose headroom, as the usage record usage says, a reset would discard fastest at now.
// A window's pace is its headroom over the hours left to its reset.
// A window whose reading has reset counts as just started: its whole allowance over its whole length.
// So does every window of an account with no reading at all.
// A window an account with readings never reported is one its plan lacks, unlimited, so it discards nothing.
// A window's headroom is capped at the headroom of every window with a reading ahead of now that resets no sooner.
// Quota of a window that renews cannot be spent past what the longer window leaves.
// Of two windows at one pace, the first in accountWindows is returned.
func expiringQuota(usage usageRecord, now time.Time) quotaExpiry {
	var candidates []quotaExpiry
	for _, window := range accountWindows {
		reading, read := usage.Windows[window]
		if !read && len(usage.Windows) > 0 {
			continue
		}
		candidate := quotaExpiry{window: window, headroom: 100, resetsIn: statusLineWindowLengths[window], fresh: true}
		if reset := time.Unix(reading.ResetsAt, 0); read && reset.After(now) {
			candidate = quotaExpiry{window: window, headroom: max(100-reading.UsedPercentage, 0), resetsIn: reset.Sub(now)}
		}
		candidates = append(candidates, candidate)
	}
	var fastest quotaExpiry
	for _, candidate := range candidates {
		for _, other := range candidates {
			if !other.fresh && other.resetsIn >= candidate.resetsIn {
				candidate.headroom = min(candidate.headroom, other.headroom)
			}
		}
		if candidate.rate() > fastest.rate() {
			fastest = candidate
		}
	}
	return fastest
}

// loggedIn reports whether account holds a login on the platform goos names.
// On darwin the login is in the keychain, which a stat cannot see, so the account's directory existing counts.
// Elsewhere the account's config directory holds a credentials file, which the check stats and never reads.
func loggedIn(goos string, account numberedAccount) bool {
	if goos == "darwin" {
		info, err := os.Stat(account.configDir)
		return err == nil && info.IsDir()
	}
	_, err := os.Stat(filepath.Join(account.configDir, credentialsFileName))
	return err == nil
}

// pickRequest is what one pick decides over.
type pickRequest struct {
	// accounts is the candidate set, the registered accounts in ascending number.
	accounts []numberedAccount
	// usage maps an account id to its usage record; an id it lacks has no reading.
	usage map[string]usageRecord
	// loggedIn reports whether an account holds a login.
	loggedIn func(numberedAccount) bool
	// exclude is the number of an account the pick never takes, 0 for none.
	exclude int
	// fallback lets a pick with no account of headroom take the account whose block ends first.
	fallback bool
	// now is the time headroom and expiry are judged at.
	now time.Time
}

// pickAccount picks the account whose quota would otherwise go unused first, and reports whether it took one.
// The candidates are the logged-in accounts of the request but the excluded one.
// A candidate a usage limit blocks is passed over.
// Of the rest it takes the one whose headroom a reset discards fastest, a tie going to the lower number.
// With every candidate passed over and the fallback on, it takes the candidate whose block ends first.
// A tie again goes to the lower number.
func pickAccount(req pickRequest) (numberedAccount, bool) {
	var candidates, eligible []numberedAccount
	for _, account := range req.accounts {
		if account.number == req.exclude || !req.loggedIn(account) {
			continue
		}
		candidates = append(candidates, account)
		if hasHeadroom(req.usage[account.id()], req.now) {
			eligible = append(eligible, account)
		}
	}
	switch {
	case len(eligible) > 0:
		return soonestExpiring(eligible, req.usage, req.now), true
	case len(candidates) > 0 && req.fallback:
		return earliestUnblocked(candidates, req.usage), true
	}
	return numberedAccount{}, false
}

// soonestExpiring returns the account of candidates whose headroom a reset discards fastest at now.
// A tie goes to the earlier entry.
// candidates is not empty and in ascending number.
func soonestExpiring(candidates []numberedAccount, usage map[string]usageRecord, now time.Time) numberedAccount {
	best := candidates[0]
	for _, account := range candidates[1:] {
		if expiringQuota(usage[account.id()], now).rate() > expiringQuota(usage[best.id()], now).rate() {
			best = account
		}
	}
	return best
}

// earliestUnblocked returns the account of candidates whose usage limit block ends earliest.
// A tie goes to the earlier entry.
// candidates is not empty and in ascending number.
func earliestUnblocked(candidates []numberedAccount, usage map[string]usageRecord) numberedAccount {
	best := candidates[0]
	for _, account := range candidates[1:] {
		if usage[account.id()].BlockedUntil.Before(usage[best.id()].BlockedUntil) {
			best = account
		}
	}
	return best
}

// nextAutoPick returns the account a worktree that lets the engine pick would take at now, and why, without writing.
// The pick's fallback is on, as at a worktree's creation; ok is false when no registered account holds a login.
func nextAutoPick(accounts []numberedAccount, usage map[string]usageRecord, now time.Time) (account numberedAccount, reason string, ok bool) {
	account, ok = pickAccount(pickRequest{
		accounts: accounts,
		usage:    usage,
		loggedIn: func(account numberedAccount) bool { return loggedIn(runtime.GOOS, account) },
		fallback: true,
		now:      now,
	})
	switch {
	case !ok:
		return account, "no registered account holds a login", false
	case hasHeadroom(usage[account.id()], now):
		return account, expiringQuota(usage[account.id()], now).text(), true
	}
	return account, "every account is blocked by a usage limit, and its block ends first", true
}

// findAccount returns the account of accounts with the number, and whether accounts holds it.
func findAccount(accounts []numberedAccount, number int) (numberedAccount, bool) {
	for _, account := range accounts {
		if account.number == number {
			return account, true
		}
	}
	return numberedAccount{}, false
}
