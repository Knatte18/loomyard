// accountpick.go takes a numbered account for a worktree or a launch from the pick's candidate order.
// The rules are pure functions over the ordered candidates.
// The login check is the one exception, since it stats the account's directory.

package claudeengine

import (
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// credentialsFileName is the file a logged-in Claude account's config directory holds.
const credentialsFileName = ".credentials.json"

// hasHeadroom reports whether an account whose usage record is usage may take a worktree at now:
// it has none while a usage limit blocks it.
func hasHeadroom(usage usageRecord, now time.Time) bool {
	return !usage.BlockedUntil.After(now)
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
	// candidates are the accounts in the order the pick takes them, every blocked one after the others by block end.
	candidates []pickCandidate
	// loggedIn reports whether an account holds a login.
	loggedIn func(numberedAccount) bool
	// exclude is the number of an account the pick never takes, 0 for none.
	exclude int
	// fallback lets a pick with every candidate blocked take the one whose block ends first.
	fallback bool
	// now is the time a block is judged at.
	now time.Time
}

// pickAccount takes the first candidate in order that holds a login, is not excluded and no usage limit blocks.
// It reports whether it took one.
// With every such candidate blocked and the fallback on, it takes the first of them, whose block ends first.
func pickAccount(req pickRequest) (pickCandidate, bool) {
	for _, candidate := range req.candidates {
		if candidate.account.number == req.exclude || !req.loggedIn(candidate.account) {
			continue
		}
		if !candidate.blocked(req.now) || req.fallback {
			return candidate, true
		}
	}
	return pickCandidate{}, false
}

// nextAutoPick returns the candidate a worktree that lets the engine pick would take now from order, and why.
// It writes nothing.
// The pick's fallback is on, as at a worktree's creation; ok is false when no candidate holds a login.
func nextAutoPick(order []pickCandidate, now time.Time) (candidate pickCandidate, reason string, ok bool) {
	candidate, ok = pickAccount(pickRequest{
		candidates: order,
		loggedIn:   func(account numberedAccount) bool { return loggedIn(runtime.GOOS, account) },
		fallback:   true,
		now:        now,
	})
	switch {
	case len(order) == 0:
		return candidate, "no registered account is one the hub's letters map to", false
	case !ok:
		return candidate, "no registered account holds a login", false
	case candidate.blocked(now):
		return candidate, "every account is blocked by a usage limit, and its block ends first", true
	}
	return candidate, candidate.reason(), true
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
