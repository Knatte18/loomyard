// loginrenew_test.go tests the renewal of a tented session's login:
// when Claude Code is run outside the tent, and when the login then counts as renewed.

package claudeengine

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestClaude_RenewLogin pins when a renewal runs Claude Code on the run's account and what it counts as renewed.
func TestClaude_RenewLogin(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		// resumedOn, when set, is an unexpired token an earlier renewal of the run, by another engine, counted as renewed.
		resumedOn string
		// expiresIn is how long after now the login's token expires.
		expiresIn time.Duration
		again     bool
		// inside makes the process read as running inside a tent.
		inside bool
		// confined makes the run a confined launch: its session runs on a stand-in login and the real login sits in configDir.
		confined bool
		// renews makes the stand-in for Claude Code write a new token that expires in eight hours.
		renews   bool
		wantRuns int
		wantErr  bool
	}{
		{name: "AnUnexpiredLoginCountsAsRenewedWithNoCommandRun", expiresIn: time.Hour},
		{name: "AConfinedRunsLoginRefusedAgainWhoseRealTokenIsUnchangedIsNotRenewed", expiresIn: time.Hour, again: true, confined: true, wantRuns: 1, wantErr: true},
		{name: "AConfinedRunsRenewedLoginIsRecordedWithNoExpiry", expiresIn: -time.Minute, again: true, confined: true, renews: true, wantRuns: 1},
		{name: "AnExpiredLoginTheCommandRenewsIsRenewed", expiresIn: -time.Minute, renews: true, wantRuns: 1},
		{name: "AnExpiredLoginTheCommandLeavesIsNotRenewed", expiresIn: -time.Minute, wantRuns: 1, wantErr: true},
		{name: "AnExpiredLoginIsNotRenewedFromInsideATent", expiresIn: -time.Minute, inside: true, renews: true, wantErr: true},
		{name: "ALoginRefusedAgainIsRenewedByANewToken", expiresIn: time.Hour, again: true, renews: true, wantRuns: 1},
		{name: "ALoginRefusedAgainWhoseTokenTheCommandLeavesIsNotRenewed", expiresIn: time.Hour, again: true, wantRuns: 1, wantErr: true},
		{name: "ALoginRefusedAgainCountsAsRenewedByATokenOtherThanTheOneTheRestartResumedOn", resumedOn: "token-earlier", expiresIn: time.Hour, again: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			configDir := t.TempDir()
			runDir := t.TempDir()
			launched := launchedAccount{ConfigDir: configDir, Account: "2"}
			if tt.confined {
				launched = launchedAccount{ConfigDir: t.TempDir(), LoginDir: configDir, Account: "2"}
				writeLogin(t, launched.ConfigDir, "stand-in", now.Add(standInLifetime))
			}
			if err := writeLaunchedAccount(runDir, launched); err != nil {
				t.Fatalf("record the run's account: %v", err)
			}
			var runs []string
			engine := &Claude{now: func() time.Time { return now }, stateDir: t.TempDir(), insideTentCheck: func() bool { return tt.inside }}
			engine.loginRenewal = func(binary, dir string) error {
				runs = append(runs, binary+" "+dir)
				if tt.renews {
					writeLogin(t, dir, "token-new", now.Add(8*time.Hour))
				}
				return nil
			}
			if tt.resumedOn != "" {
				writeLogin(t, configDir, tt.resumedOn, now.Add(time.Hour))
				earlier := &Claude{now: func() time.Time { return now }, insideTentCheck: func() bool { return false }}
				if err := earlier.RenewLogin(runDir, false); err != nil {
					t.Fatalf("RenewLogin() on %s error = %v; want nil", tt.resumedOn, err)
				}
			}
			writeLogin(t, configDir, "token-old", now.Add(tt.expiresIn))
			if tt.confined {
				recordLaunchLogin(runDir, launched)
			}

			err := engine.RenewLogin(runDir, tt.again)
			if (err != nil) != tt.wantErr {
				t.Fatalf("RenewLogin(again %v) error = %v; want an error %v", tt.again, err, tt.wantErr)
			}
			if got, known := engine.HeldLoginExpiry(runDir); tt.confined && known {
				t.Errorf("HeldLoginExpiry() = %v, true; want a confined run to record no expiry", got)
			}
			if err != nil && (!strings.Contains(err.Error(), "`lym claude login 2`") || strings.Contains(err.Error(), "token-old")) {
				t.Errorf("RenewLogin() error = %q; want it to name `lym claude login 2` and hold no token", err)
			}
			if want := slices.Repeat([]string{"claude " + configDir}, tt.wantRuns); !slices.Equal(runs, want) {
				t.Errorf("Claude Code runs = %q; want %q", runs, want)
			}
		})
	}
}

// TestClaude_RenewLoginAhead pins the record of the token a launch's session takes up.
// It also pins when a renewal ahead of that token's expiry runs Claude Code and counts a token as renewed.
func TestClaude_RenewLoginAhead(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	held := now.Add(10 * time.Minute)
	validPast := now.Add(15 * time.Minute)
	tests := []struct {
		name string
		// stored, when set, is a token another process stored after the launch, expiring in storedIn.
		stored   string
		storedIn time.Duration
		// storedLate makes another renewer store token-stored, valid eight hours, while the tent check runs.
		// The check falls after the renewal read the file and before it takes the renewal lock.
		storedLate bool
		// inside makes the process read as running inside a tent.
		inside bool
		// renews makes the stand-in for Claude Code write a new token that expires in eight hours.
		renews   bool
		wantRuns int
		wantErr  bool
	}{
		{name: "ATokenAnotherProcessStoredThatOutlastsTheWindowCountsWithNoCommandRun", stored: "token-stored", storedIn: 8 * time.Hour},
		{name: "ATokenAnotherProcessStoredThatExpiresInsideTheWindowIsRenewedByTheCommand", stored: "token-stored", storedIn: 12 * time.Minute, renews: true, wantRuns: 1},
		{name: "TheSessionsOwnTokenIsRenewedByTheCommand", renews: true, wantRuns: 1},
		{name: "TheSessionsOwnTokenTheCommandLeavesIsNotRenewed", wantRuns: 1, wantErr: true},
		{name: "TheSessionsOwnTokenIsNotRenewedFromInsideATent", inside: true, renews: true, wantErr: true},
		{name: "ATokenAnotherProcessStoredCountsFromInsideATent", stored: "token-stored", storedIn: 8 * time.Hour, inside: true},
		{name: "ATokenARenewalHoldingTheLockStoredIsTakenUpWithNoCommandRun", storedLate: true, renews: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			configDir := t.TempDir()
			runDir := t.TempDir()
			if err := writeLaunchedAccount(runDir, launchedAccount{ConfigDir: configDir, Account: "2"}); err != nil {
				t.Fatalf("record the run's account: %v", err)
			}
			writeLogin(t, configDir, "token-held", held)
			recordLaunchLogin(runDir, launchedAccount{ConfigDir: configDir, Account: "2"})
			if tt.stored != "" {
				writeLogin(t, configDir, tt.stored, now.Add(tt.storedIn))
			}
			var runs []string
			insideTent := func() bool {
				if tt.storedLate {
					writeLogin(t, configDir, "token-stored", now.Add(8*time.Hour))
				}
				return tt.inside
			}
			engine := &Claude{now: func() time.Time { return now }, stateDir: t.TempDir(), insideTentCheck: insideTent}
			engine.loginRenewal = func(binary, dir string) error {
				runs = append(runs, binary+" "+dir)
				if tt.renews {
					writeLogin(t, dir, "token-new", now.Add(8*time.Hour))
				}
				return nil
			}

			if got, known := engine.HeldLoginExpiry(runDir); !known || !got.Equal(held) {
				t.Fatalf("HeldLoginExpiry() = %v, %v; want the launch's token's expiry %v, true", got, known, held)
			}
			err := engine.RenewLoginAhead(runDir, validPast)
			if (err != nil) != tt.wantErr {
				t.Fatalf("RenewLoginAhead() error = %v; want an error %v", err, tt.wantErr)
			}
			if err != nil && strings.Contains(err.Error(), "token-held") {
				t.Errorf("RenewLoginAhead() error = %q; want it to hold no token", err)
			}
			if want := slices.Repeat([]string{"claude " + configDir}, tt.wantRuns); !slices.Equal(runs, want) {
				t.Errorf("Claude Code runs = %q; want %q", runs, want)
			}
		})
	}
}

// TestClaude_RenewDueLogins pins which of the hub's accounts a renewal for tented sessions runs Claude Code on.
// It also pins what that renewal counts as renewed.
func TestClaude_RenewDueLogins(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Unix(3_000_000, 0)
	due := now.Add(15 * time.Minute)
	tests := []struct {
		name string
		// ranOut makes account 1's login record a refreshTokenExpiresAt that has passed.
		ranOut bool
		inside bool
		// renews makes the stand-in for Claude Code write a new token that expires in eight hours.
		renews bool
		// secondExpiresIn is how long after now account 2's token expires; account 1's expires in ten minutes.
		secondExpiresIn time.Duration
		// callAgain makes a second call at the same time, which must return nil.
		callAgain bool
		// wantRuns are the accounts Claude Code runs on over every call, by number.
		wantRuns []int
		wantErr  string
	}{
		{name: "ADueTokenIsRenewedAndOneThatOutlastsTheWindowIsLeftAlone", renews: true, wantRuns: []int{1}},
		{name: "OfTwoDueTokensOnlyTheOneExpiringFirstIsRenewed", secondExpiresIn: 12 * time.Minute, renews: true, wantRuns: []int{1}},
		{name: "ADueTokenTheCommandLeavesIsAFailureNamingTheAccount", wantRuns: []int{1}, wantErr: "account A [1]"},
		{name: "AnAccountWhoseRenewalFailedIsNotRunAgainWithinItsBackoff", callAgain: true, wantRuns: []int{1}, wantErr: "account A [1]"},
		{name: "ALoginThatRanOutIsLeftToTheOperator", ranOut: true},
		{name: "NothingIsRenewedFromInsideATent", inside: true, renews: true, wantErr: "inside a tent"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			engine, _ := verbsEngine(t, "", shuttleengine.Worktree{}, now, registeredOneTwo...)
			engine.insideTentCheck = func() bool { return tt.inside }
			dirs := map[string]int{numberedConfigDir(engine.home, 1): 1, numberedConfigDir(engine.home, 2): 2}
			var runs []int
			engine.loginRenewal = func(_, dir string) error {
				runs = append(runs, dirs[dir])
				if tt.renews {
					writeLogin(t, dir, "token-new", now.Add(8*time.Hour))
				}
				return nil
			}
			first := numberedConfigDir(engine.home, 1)
			writeLogin(t, first, "token-due", now.Add(10*time.Minute))
			if tt.ranOut {
				writeClaudeLayer(t, filepath.Join(first, credentialsFileName), fmt.Sprintf(
					`{"claudeAiOauth":{"accessToken":"token-due","expiresAt":%d,"refreshTokenExpiresAt":%d}}`,
					now.Add(10*time.Minute).UnixMilli(), now.Add(-time.Hour).UnixMilli()))
			}
			writeLogin(t, numberedConfigDir(engine.home, 2), "token-second", now.Add(cmp.Or(tt.secondExpiresIn, 8*time.Hour)))

			err := engine.RenewDueLogins(due)
			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("RenewDueLogins() error = %v; want one holding %q", err, tt.wantErr)
			}
			if err != nil && strings.Contains(err.Error(), "token-") {
				t.Errorf("RenewDueLogins() error = %q; want it to hold no token", err)
			}
			if tt.callAgain {
				if err := engine.RenewDueLogins(due); err != nil {
					t.Errorf("second RenewDueLogins() error = %v; want nil", err)
				}
			}
			if !slices.Equal(runs, tt.wantRuns) {
				t.Errorf("Claude Code runs on accounts %v; want %v", runs, tt.wantRuns)
			}
		})
	}
}

// writeLogin writes a credentials file in configDir whose login holds token, expiring at expiresAt.
func writeLogin(t *testing.T, configDir, token string, expiresAt time.Time) {
	t.Helper()
	writeClaudeLayer(t, filepath.Join(configDir, credentialsFileName),
		fmt.Sprintf(`{"claudeAiOauth":{"accessToken":%q,"refreshToken":"refresh","expiresAt":%d}}`, token, expiresAt.UnixMilli()))
}
