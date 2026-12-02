// accountpick_test.go tests the take of a numbered account from the ordered candidates: logins, exclusion and blocks.

package claudeengine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// pickFixture is a home directory holding the config directories of the accounts a test registers.
type pickFixture struct {
	t    testing.TB
	home string
}

// account returns the registered account number, its config directory under the fixture's home.
// A logged-in account holds an empty credentials file, which is all a login check stats.
func (f pickFixture) account(number int, loggedIn bool) numberedAccount {
	f.t.Helper()
	dir := numberedConfigDir(f.home, number)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		f.t.Fatalf("create the config directory of account %d: %v", number, err)
	}
	if loggedIn {
		if err := os.WriteFile(filepath.Join(dir, credentialsFileName), nil, 0o600); err != nil {
			f.t.Fatalf("write the credentials file of account %d: %v", number, err)
		}
	}
	return numberedAccount{number: number, configDir: dir}
}

// TestPickAccount pins the take: the first candidate in order with a login, not excluded and not blocked.
// It also pins the fallback.
func TestPickAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	fixture := pickFixture{t: t, home: t.TempDir()}
	now := time.Unix(1_000_000, 0)
	free := func(account numberedAccount) pickCandidate { return pickCandidate{account: account} }
	blocked := func(account numberedAccount, until time.Duration) pickCandidate {
		return pickCandidate{account: account, blockedUntil: now.Add(until)}
	}
	one, two, unlogged := fixture.account(1, true), fixture.account(2, true), fixture.account(3, false)

	tests := []struct {
		name       string
		candidates []pickCandidate
		exclude    int
		fallback   bool
		// want is the number the pick takes, 0 for none.
		want int
	}{
		{name: "TheFirstCandidateInOrderIsTaken", candidates: []pickCandidate{free(two), free(one)}, want: 2},
		{name: "AnAccountWithoutALoginIsNeverTaken", candidates: []pickCandidate{free(unlogged), free(two)}, want: 2},
		{name: "TheExcludedAccountIsNeverTaken", candidates: []pickCandidate{free(one), free(two)}, exclude: 1, want: 2},
		{name: "ABlockedCandidateIsPassedOver", candidates: []pickCandidate{free(two), blocked(one, time.Hour)}, fallback: true, want: 2},
		{name: "EveryCandidateBlockedTakesTheFirstWithTheFallback", candidates: []pickCandidate{blocked(two, time.Hour), blocked(one, 2*time.Hour)}, fallback: true, want: 2},
		{name: "EveryCandidateBlockedTakesNothingWithTheFallbackOff", candidates: []pickCandidate{blocked(two, time.Hour), blocked(one, 2*time.Hour)}},
		{name: "NoCandidateWithALoginTakesNothing", candidates: []pickCandidate{free(unlogged)}, fallback: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := pickAccount(pickRequest{
				candidates: tt.candidates, exclude: tt.exclude, fallback: tt.fallback, now: now,
				loggedIn: func(account numberedAccount) bool { return loggedIn("linux", account) },
			})
			if got.account.number != tt.want || ok != (tt.want != 0) {
				t.Errorf("pickAccount() = account %d, %v; want account %d, %v", got.account.number, ok, tt.want, tt.want != 0)
			}
		})
	}

	t.Run("DarwinCountsAnExistingDirectoryWithNoCredentialsFile", func(t *testing.T) {
		t.Parallel()

		bare := fixture.account(4, false)
		missing := numberedAccount{number: 5, configDir: numberedConfigDir(fixture.home, 5)}
		if !loggedIn("darwin", bare) || loggedIn("linux", bare) || loggedIn("darwin", missing) {
			t.Errorf("loggedIn(darwin, bare) = %v, loggedIn(linux, bare) = %v, loggedIn(darwin, missing) = %v; want true, false, false",
				loggedIn("darwin", bare), loggedIn("linux", bare), loggedIn("darwin", missing))
		}
	})
}
