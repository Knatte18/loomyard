// accountpick_test.go tests the pick of a numbered account for a worktree: expiring quota, headroom and the candidates.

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

// account returns the registered account number with windows, its config directory under the fixture's home.
// A logged-in account holds an empty credentials file, which is all a login check stats.
func (f pickFixture) account(number int, loggedIn bool, windows map[string]int) numberedAccount {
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
	return numberedAccount{number: number, configDir: dir, windows: windows}
}

// TestPickAccount pins the pick: the headroom a reset would discard first, the accounts it passes over and its fallback.
func TestPickAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	fixture := pickFixture{t: t, home: t.TempDir()}
	now := time.Unix(1_000_000, 0)
	future, past := now.Add(time.Hour), now.Add(-time.Hour)
	// reading is a usage record of the given windows, each a percentage resetting at reset.
	reading := func(reset time.Time, windows map[string]float64) usageRecord {
		record := usageRecord{Windows: map[string]usageWindow{}}
		for window, percentage := range windows {
			record.Windows[window] = usageWindow{UsedPercentage: percentage, ResetsAt: reset.Unix()}
		}
		return record
	}
	blocked := func(until time.Time) usageRecord { return usageRecord{BlockedUntil: until} }
	one, two := fixture.account(1, true, nil), fixture.account(2, true, nil)
	thresholdedOne := fixture.account(1, true, map[string]int{"five_hour": 80})
	// soonFortyLeft has 40% of its five-hour window left for thirty minutes; lateSixtyLeft has 60% left for four hours.
	soonFortyLeft := reading(now.Add(30*time.Minute), map[string]float64{"five_hour": 60})
	lateSixtyLeft := reading(now.Add(4*time.Hour), map[string]float64{"five_hour": 40})

	tests := []struct {
		name     string
		accounts []numberedAccount
		usage    map[string]usageRecord
		exclude  int
		fallback bool
		// want is the number the pick takes, 0 for none.
		want int
	}{
		{
			name: "LessHeadroomResettingSoonWinsOverMoreHeadroomResettingLate", accounts: []numberedAccount{one, two},
			usage: map[string]usageRecord{"1": lateSixtyLeft, "2": soonFortyLeft}, want: 2,
		},
		{
			name: "TheSoonerResetWinsWhicheverNumberItHas", accounts: []numberedAccount{one, two},
			usage: map[string]usageRecord{"1": soonFortyLeft, "2": lateSixtyLeft}, want: 1,
		},
		{
			name: "MoreHeadroomWinsAtTheSameReset", accounts: []numberedAccount{one, two},
			usage: map[string]usageRecord{"1": reading(future, map[string]float64{"seven_day": 60}), "2": reading(future, map[string]float64{"seven_day": 10})},
			want:  2,
		},
		{
			name: "AWindowTheAccountNeverReportedCountsAsUnlimited", accounts: []numberedAccount{one, two},
			usage: map[string]usageRecord{
				"1": reading(now.Add(6*24*time.Hour), map[string]float64{"seven_day": 50}),
				"2": reading(now.Add(4*time.Hour), map[string]float64{"five_hour": 90}),
			},
			want: 2,
		},
		{
			name: "AnUnreadAccountCountsAsFreshWindows", accounts: []numberedAccount{one, two},
			usage: map[string]usageRecord{"1": reading(now.Add(4*time.Hour), map[string]float64{"five_hour": 50})}, want: 2,
		},
		{
			name: "AThresholdCapsTheHeadroom", accounts: []numberedAccount{thresholdedOne, two},
			usage: map[string]usageRecord{"1": reading(future, map[string]float64{"five_hour": 40}), "2": reading(future, map[string]float64{"five_hour": 50})},
			want:  2,
		},
		{
			name: "ALongerWindowNearlyUsedCapsAFreshShorterWindow", accounts: []numberedAccount{one, two},
			usage: map[string]usageRecord{
				"1": {Windows: map[string]usageWindow{
					"seven_day": {UsedPercentage: 98, ResetsAt: now.Add(6 * 24 * time.Hour).Unix()},
					"five_hour": {UsedPercentage: 50, ResetsAt: past.Unix()},
				}},
				"2": reading(now.Add(3*time.Hour), map[string]float64{"five_hour": 50}),
			},
			want: 2,
		},
		{name: "ATieGoesToTheLowerNumber", accounts: []numberedAccount{one, two}, usage: map[string]usageRecord{"1": soonFortyLeft, "2": soonFortyLeft}, want: 1},
		{name: "TwoUnreadAccountsTieToTheLowerNumber", accounts: []numberedAccount{one, two}, want: 1},
		{
			name: "AReadingWhoseResetPassedCountsAsAFreshWindow", accounts: []numberedAccount{one, two},
			usage: map[string]usageRecord{"1": reading(past, map[string]float64{"five_hour": 95}), "2": reading(now.Add(5*time.Hour), map[string]float64{"five_hour": 10})},
			want:  1,
		},
		{name: "ABlockedAccountIsPassedOver", accounts: []numberedAccount{one, two}, usage: map[string]usageRecord{"1": blocked(future), "2": reading(future, map[string]float64{"five_hour": 50})}, want: 2},
		{
			name: "AWindowAtItsThresholdBeforeItsResetIsPassedOver", accounts: []numberedAccount{thresholdedOne, two},
			usage: map[string]usageRecord{"1": reading(future, map[string]float64{"five_hour": 80}), "2": reading(future, map[string]float64{"seven_day": 90})},
			want:  2,
		},
		{
			name: "AWindowAtItsThresholdWhoseResetPassedIsTaken", accounts: []numberedAccount{thresholdedOne, two},
			usage: map[string]usageRecord{"1": reading(past, map[string]float64{"five_hour": 95}), "2": reading(now.Add(6*24*time.Hour), map[string]float64{"seven_day": 10})},
			want:  1,
		},
		{name: "AnAccountWithoutALoginIsNeverTaken", accounts: []numberedAccount{fixture.account(3, false, nil), two}, want: 2},
		{name: "NoCandidateTakesNothing", accounts: []numberedAccount{fixture.account(3, false, nil)}, fallback: true},
		{name: "TheExcludedAccountIsNeverTaken", accounts: []numberedAccount{one, two}, usage: map[string]usageRecord{"2": reading(future, map[string]float64{"five_hour": 70})}, exclude: 1, want: 2},
		{
			name: "EveryCandidatePassedOverTakesTheEarliestBlockEnd", accounts: []numberedAccount{one, two}, fallback: true,
			usage: map[string]usageRecord{"1": blocked(now.Add(2 * time.Hour)), "2": blocked(future)},
			want:  2,
		},
		{
			name: "AnAccountsBlockEndIsTheLaterOfItsReasons", accounts: []numberedAccount{thresholdedOne, two}, fallback: true,
			usage: map[string]usageRecord{
				"1": {BlockedUntil: future, Windows: reading(now.Add(5*time.Hour), map[string]float64{"five_hour": 90}).Windows},
				"2": blocked(now.Add(2 * time.Hour)),
			},
			want: 2,
		},
		{name: "ATieOfBlockEndsGoesToTheLowerNumber", accounts: []numberedAccount{one, two}, fallback: true, usage: map[string]usageRecord{"1": blocked(future), "2": blocked(future)}, want: 1},
		{name: "EveryCandidatePassedOverTakesNothingWithTheFallbackOff", accounts: []numberedAccount{one, two}, usage: map[string]usageRecord{"1": blocked(future), "2": blocked(future)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := pickAccount(pickRequest{
				accounts: tt.accounts, usage: tt.usage, exclude: tt.exclude, fallback: tt.fallback, now: now,
				loggedIn: func(account numberedAccount) bool { return loggedIn("linux", account) },
			})
			if got.number != tt.want || ok != (tt.want != 0) {
				t.Errorf("pickAccount() = account %d, %v; want account %d, %v", got.number, ok, tt.want, tt.want != 0)
			}
		})
	}

	t.Run("DarwinCountsAnExistingDirectoryWithNoCredentialsFile", func(t *testing.T) {
		t.Parallel()

		bare := fixture.account(4, false, nil)
		missing := numberedAccount{number: 5, configDir: numberedConfigDir(fixture.home, 5)}
		if !loggedIn("darwin", bare) || loggedIn("linux", bare) || loggedIn("darwin", missing) {
			t.Errorf("loggedIn(darwin, bare) = %v, loggedIn(linux, bare) = %v, loggedIn(darwin, missing) = %v; want true, false, false",
				loggedIn("darwin", bare), loggedIn("linux", bare), loggedIn("darwin", missing))
		}
	})
}
