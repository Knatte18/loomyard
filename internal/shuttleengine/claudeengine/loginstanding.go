// loginstanding.go reads when each account's login runs out, so the operator logs it in again before then.
// Claude Code records that moment in the account's credentials file as `claudeAiOauth.refreshTokenExpiresAt`.

package claudeengine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"github.com/Knatte18/loomyard/internal/durfmt"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// readLoginEnd returns when the login in configDir runs out, so the account needs a new `/login`.
// It reads `claudeAiOauth.refreshTokenExpiresAt`, in Unix milliseconds, from the credentials file.
// It returns the zero time when that is not known.
// That is so on darwin, whose login is in the keychain lym does not read.
// It is so too for a credentials file that does not read, does not decode or lacks the field.
func readLoginEnd(goos, configDir string) time.Time {
	if goos == "darwin" {
		return time.Time{}
	}
	data, err := os.ReadFile(filepath.Join(configDir, credentialsFileName))
	if err != nil {
		return time.Time{}
	}
	var credentials struct {
		OAuth struct {
			RefreshTokenExpiresAt int64 `json:"refreshTokenExpiresAt"`
		} `json:"claudeAiOauth"`
	}
	if json.Unmarshal(data, &credentials) != nil || credentials.OAuth.RefreshTokenExpiresAt == 0 {
		return time.Time{}
	}
	return time.UnixMilli(credentials.OAuth.RefreshTokenExpiresAt).UTC()
}

// withLoginStanding returns shown with when the login in configDir runs out,
// and the operator's step that logs the account in again, by its first hub letter or else its number.
func (c *Claude) withLoginStanding(shown shuttleengine.AccountUsage, configDir string) shuttleengine.AccountUsage {
	shown.LoginEndsAt = readLoginEnd(runtime.GOOS, configDir)
	account := strconv.Itoa(shown.Number)
	if len(shown.Letters) > 0 {
		account = shown.Letters[0]
	}
	shown.LoginStep = c.loginStep(account)
	return shown
}

// loginStandingText describes for a report at now when the account's login runs out:
// the time left and the moment, that it ran out and the step that logs it in again, or that it is not known.
func loginStandingText(shown shuttleengine.AccountUsage, now time.Time) string {
	switch {
	case shown.LoginEndsAt.IsZero():
		return "not known when it needs a new login"
	case !shown.LoginEndsAt.After(now):
		return fmt.Sprintf("ran out at %s; way forward: log it in again with %s", shown.LoginEndsAt.Format(time.RFC3339), shown.LoginStep)
	}
	return fmt.Sprintf("needs a new login in %s, at %s", durfmt.FormatTwoUnits(shown.LoginEndsAt.Sub(now)), shown.LoginEndsAt.Format(time.RFC3339))
}
