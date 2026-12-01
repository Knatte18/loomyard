// accountpick.go holds the rules that pick a numbered account for a worktree and resolve the one it runs under.
// They are pure functions over the registered accounts, the account file and the usage records.
// The login check is the one exception, since it stats the account's directory.

package claudeengine

import (
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// credentialsFileName is the file a logged-in Claude account's config directory holds.
const credentialsFileName = ".credentials.json"

// hasHeadroom reports whether account may take a worktree at now.
// It has none while usage says a usage limit blocks it.
// It also has none while a window with a threshold reads at or above it before the window's reset.
func hasHeadroom(account numberedAccount, usage usageRecord, now time.Time) bool {
	return len(blockingResets(account, usage, now)) == 0
}

// blockingResets returns the times at which each reason the account lacks headroom ends.
// A reason is a limit block or a thresholded window at or above its threshold.
// A limit block ends at BlockedUntil, and a window ends at its reset.
// The result is empty exactly when the account has headroom.
func blockingResets(account numberedAccount, usage usageRecord, now time.Time) []time.Time {
	var resets []time.Time
	if usage.BlockedUntil.After(now) {
		resets = append(resets, usage.BlockedUntil)
	}
	for window, threshold := range account.windows {
		reading, ok := usage.Windows[window]
		if !ok {
			continue
		}
		reset := time.Unix(reading.ResetsAt, 0)
		if reset.After(now) && reading.UsedPercentage >= float64(threshold) {
			resets = append(resets, reset)
		}
	}
	return resets
}

// quotaUse returns how much of an account's quota usage says is used at now:
// the highest used percentage over the windows whose reset is still ahead, every window weighed.
// An account with no such reading counts as unused, 0.
func quotaUse(usage usageRecord, now time.Time) float64 {
	highest := 0.0
	for _, reading := range usage.Windows {
		if time.Unix(reading.ResetsAt, 0).After(now) && reading.UsedPercentage > highest {
			highest = reading.UsedPercentage
		}
	}
	return highest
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
	// now is the time headroom and use are judged at.
	now time.Time
}

// pickAccount picks the account with the most quota left and reports whether it took one.
// The candidates are the logged-in accounts of the request but the excluded one.
// A candidate without headroom is passed over.
// Of the rest it takes the one of lowest quota use, a tie going to the lower number.
// With every candidate passed over and the fallback on, it takes the candidate whose latest block ends first.
// A tie again goes to the lower number.
func pickAccount(req pickRequest) (numberedAccount, bool) {
	var candidates, eligible []numberedAccount
	for _, account := range req.accounts {
		if account.number == req.exclude || !req.loggedIn(account) {
			continue
		}
		candidates = append(candidates, account)
		if hasHeadroom(account, req.usage[account.id()], req.now) {
			eligible = append(eligible, account)
		}
	}
	switch {
	case len(eligible) > 0:
		return leastUsed(eligible, req.usage, req.now), true
	case len(candidates) > 0 && req.fallback:
		return earliestUnblocked(candidates, req.usage, req.now), true
	}
	return numberedAccount{}, false
}

// leastUsed returns the account of candidates with the lowest quota use at now, a tie going to the earlier entry.
// candidates is not empty and in ascending number.
func leastUsed(candidates []numberedAccount, usage map[string]usageRecord, now time.Time) numberedAccount {
	best := candidates[0]
	for _, account := range candidates[1:] {
		if quotaUse(usage[account.id()], now) < quotaUse(usage[best.id()], now) {
			best = account
		}
	}
	return best
}

// earliestUnblocked returns the account of candidates whose latest blocking reset is earliest.
// A tie goes to the earlier entry.
// candidates is not empty, in ascending number, and holds only accounts without headroom.
func earliestUnblocked(candidates []numberedAccount, usage map[string]usageRecord, now time.Time) numberedAccount {
	latest := func(account numberedAccount) time.Time {
		var last time.Time
		for _, reset := range blockingResets(account, usage[account.id()], now) {
			if reset.After(last) {
				last = reset
			}
		}
		return last
	}
	best := candidates[0]
	for _, account := range candidates[1:] {
		if latest(account).Before(latest(best)) {
			best = account
		}
	}
	return best
}

// resolveAccount returns the registered account a launch in worktree runs under, and whether it runs under one.
// It is the account the worktree's entry in file names.
// A zero worktree, no entry, and an entry naming a number accounts does not hold all count as none.
func resolveAccount(accounts []numberedAccount, worktree shuttleengine.Worktree, file accountFile) (numberedAccount, bool) {
	if worktree.Name == "" {
		return numberedAccount{}, false
	}
	number, ok := parseAccountNumber(file.Worktrees[worktree.Name])
	if !ok {
		return numberedAccount{}, false
	}
	for _, account := range accounts {
		if account.number == number {
			return account, true
		}
	}
	return numberedAccount{}, false
}
