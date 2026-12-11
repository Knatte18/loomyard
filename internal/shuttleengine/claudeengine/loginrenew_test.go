// loginrenew_test.go tests the renewal of a tented session's login:
// when Claude Code is run outside the tent, and when the login then counts as renewed.

package claudeengine

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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
		// renews makes the stand-in for Claude Code write a new token that expires in eight hours.
		renews   bool
		wantRuns int
		wantErr  bool
	}{
		{name: "AnUnexpiredLoginCountsAsRenewedWithNoCommandRun", expiresIn: time.Hour},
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
			if err := writeLaunchedAccount(runDir, launchedAccount{ConfigDir: configDir, Account: "2"}); err != nil {
				t.Fatalf("record the run's account: %v", err)
			}
			var runs []string
			engine := &Claude{now: func() time.Time { return now }, insideTentCheck: func() bool { return tt.inside }}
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

			err := engine.RenewLogin(runDir, tt.again)
			if (err != nil) != tt.wantErr {
				t.Fatalf("RenewLogin(again %v) error = %v; want an error %v", tt.again, err, tt.wantErr)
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

// writeLogin writes a credentials file in configDir whose login holds token, expiring at expiresAt.
func writeLogin(t *testing.T, configDir, token string, expiresAt time.Time) {
	t.Helper()
	writeClaudeLayer(t, filepath.Join(configDir, credentialsFileName),
		fmt.Sprintf(`{"claudeAiOauth":{"accessToken":%q,"refreshToken":"refresh","expiresAt":%d}}`, token, expiresAt.UnixMilli()))
}
