// loginrenew.go renews the Claude login of the account a tented session runs under, from a process outside every tent.
// A tented session cannot write the account's credentials file, so it cannot store a token it renews.
// The renewal runs Claude Code itself on the account's config directory and judges by the credentials file it leaves.

package claudeengine

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/tenting"
)

var _ shuttleengine.LoginRenewer = (*Claude)(nil)

// loginRenewalArgs are the arguments of the Claude Code command a renewal runs.
// It loads the account's login without starting a session or sending a prompt.
// Whether it renews a token it finds expired is Claude Code's own,
// so the renewal judges by the credentials file afterwards.
var loginRenewalArgs = []string{"auth", "status"}

// loginRenewalTimeout bounds the Claude Code command a renewal runs.
const loginRenewalTimeout = 30 * time.Second

// resumedLoginFileName is the record, in a run's directory, of the access token a renewal last counted as renewed.
// The run's session was restarted on that token, so a failed login after the restart is the provider refusing it.
// The record lives in the run's directory, so a process that attaches to the run anew reads it too.
const resumedLoginFileName = "login-resumed.json"

// resumedLogin is the record resumedLoginFileName holds: the token's SHA-256 digest, never the token.
type resumedLogin struct {
	TokenSHA256 string `json:"tokenSha256"`
}

// loginTokenDigest returns the hex SHA-256 digest of token.
func loginTokenDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// readResumedLogin returns the digest of the token last counted as renewed for the run in runDir.
// It also reports whether there is one.
// An unreadable record counts as none.
func readResumedLogin(runDir string) (string, bool) {
	path := filepath.Join(runDir, resumedLoginFileName)
	record, found, err := state.ReadJSON[resumedLogin](path, lockPathOf(path))
	if err != nil || !found || record.TokenSHA256 == "" {
		return "", false
	}
	return record.TokenSHA256, true
}

// rememberResumedLogin records token as the one last counted as renewed for the run in runDir.
// A failed write is logged at Warn, since the renewal it follows still holds.
func rememberResumedLogin(runDir, token string) {
	path := filepath.Join(runDir, resumedLoginFileName)
	if err := state.WriteJSON(path, lockPathOf(path), resumedLogin{TokenSHA256: loginTokenDigest(token)}); err != nil {
		logger.Warn("claudeengine: record the token a login renewal counted failed", "runDir", runDir, "error", err)
	}
}

// RenewLogin implements shuttleengine.LoginRenewer for the config directory the run's account record names.
// A token that is not expired counts as renewed, since another session or a login may have renewed it since.
// With again set the provider refused the token the run's last renewal counted, which the run's directory records.
// Only an unexpired token other than that one then counts without the command.
// Otherwise it runs `claude auth status` with CLAUDE_CONFIG_DIR set to that directory.
// It runs it only when this process is outside every tent, since a token renewed inside one could not be stored.
// Inside a tent it returns an error instead.
// The login is renewed when the credentials file then holds a token that is not expired.
// With again set it must also differ from the refused token.
// That is the file's token before the command when the engine counted none for the run.
// The executable is claude.binary when the engine is told a hub's directories, and `claude` on PATH otherwise.
// An error names `lym claude login` for the account as the way forward, and none holds the file's content.
func (c *Claude) RenewLogin(runDir string, again bool) error {
	launched, found, err := readLaunchedAccount(runDir)
	if err != nil {
		return fmt.Errorf("claudeengine: read the account the run in %s launched under: %w", runDir, err)
	}
	if !found || launched.ConfigDir == "" {
		return fmt.Errorf("claudeengine: the run in %s records no account it launched under, so no login is renewed; way forward: log the run's account in again with %s",
			runDir, c.loginStep("<account>"))
	}
	configDir := launched.ConfigDir
	wayForward := "way forward: log the account in again with " + c.loginStep(cmp.Or(launched.Account, "<account>"))
	before, beforeErr := readLoginToken(configDir)
	refused, refusedKnown := readResumedLogin(runDir)
	if beforeErr == nil && before.usableAt(c.now()) && (!again || refusedKnown && loginTokenDigest(before.accessToken) != refused) {
		rememberResumedLogin(runDir, before.accessToken)
		return nil
	}
	if c.insideTent() {
		return fmt.Errorf("claudeengine: the login in %s was not renewed, since this process runs inside a tent, where a renewed login cannot be stored; %s",
			configDir, wayForward)
	}
	if !refusedKnown && beforeErr == nil {
		refused, refusedKnown = loginTokenDigest(before.accessToken), true
	}
	binary, err := c.configuredBinary()
	if err != nil {
		return err
	}
	runErr := c.runLoginRenewal(binary, configDir)
	after, err := readLoginToken(configDir)
	switch {
	case err != nil:
		return fmt.Errorf("claudeengine: the login in %s was not renewed: %w; %s", configDir, errors.Join(runErr, err), wayForward)
	case !after.usableAt(c.now()):
		return fmt.Errorf("claudeengine: the login in %s was not renewed, and its access token expired at %s%s; %s",
			configDir, after.expiresAt.UTC().Format(time.RFC3339), causeSuffix(runErr), wayForward)
	case again && refusedKnown && loginTokenDigest(after.accessToken) == refused:
		return fmt.Errorf("claudeengine: the provider refused the login in %s again, and Claude Code did not replace its access token%s; %s",
			configDir, causeSuffix(runErr), wayForward)
	}
	rememberResumedLogin(runDir, after.accessToken)
	return nil
}

// insideTent reports whether this process runs inside a tent an agent session was started in.
func (c *Claude) insideTent() bool {
	if c.insideTentCheck != nil {
		return c.insideTentCheck()
	}
	return tenting.Inside()
}

// causeSuffix returns ": " and err's text for a non-nil err, and "" for nil.
func causeSuffix(err error) string {
	if err == nil {
		return ""
	}
	return ": " + err.Error()
}

// runLoginRenewal runs the renewal's Claude Code command with binary on configDir.
func (c *Claude) runLoginRenewal(binary, configDir string) error {
	if c.loginRenewal != nil {
		return c.loginRenewal(binary, configDir)
	}
	return runAuthStatus(binary, configDir)
}

// runAuthStatus runs `<binary> auth status` with CLAUDE_CONFIG_DIR set to configDir, and waits for it.
// The command inherits this process's environment, its confinement included.
// Its output is discarded, since it names the account's login.
// It returns an error naming the timeout once loginRenewalTimeout passes, and one carrying the exit status for a failure.
func runAuthStatus(binary, configDir string) error {
	ctx, cancel := context.WithTimeout(context.Background(), loginRenewalTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, loginRenewalArgs...)
	cmd.Env = append(os.Environ(), claudeConfigDirEnv+"="+configDir)

	logger.Info("claudeengine: running Claude Code to renew an account's login", "binary", binary, "configDir", configDir)
	err := cmd.Run()
	logger.Info("claudeengine: the login renewal's Claude Code command ended", "configDir", configDir, "err", err)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("`%s auth status` timed out after %s", binary, loginRenewalTimeout)
	}
	if err != nil {
		return fmt.Errorf("`%s auth status` failed: %w", binary, err)
	}
	return nil
}
