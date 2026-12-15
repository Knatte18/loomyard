// loginrenew.go renews the Claude login of the account a tented session runs under, from a process outside every tent.
// A tented session cannot write the account's credentials file, so it cannot store a token it renews.
// The renewal runs Claude Code itself on the account's config directory and judges by the credentials file it leaves.
// It renews after a failed login, and ahead of the expiry of the token the session holds.
// It also renews the hub's account whose token runs out first, one per call, for a caller outside every tent.
// Every renewal of one config directory holds that directory's lock, so two never spend one refresh token.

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
	"runtime"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/tenting"
)

var (
	_ shuttleengine.LoginRenewer    = (*Claude)(nil)
	_ shuttleengine.LoginKeeper     = (*Claude)(nil)
	_ shuttleengine.LoginFileReader = (*Claude)(nil)
)

// loginRenewalArgs are the arguments of the Claude Code command a renewal runs.
// It loads the account's login without starting a session or sending a prompt.
// Whether it renews a token it finds expired is Claude Code's own,
// so the renewal judges by the credentials file afterwards.
var loginRenewalArgs = []string{"auth", "status"}

// loginRenewalTimeout bounds the Claude Code command a renewal runs.
const loginRenewalTimeout = 30 * time.Second

// The back-off of an account whose renewal for tented sessions keeps failing.
const (
	// loginRenewalBackoffFirst is how long an account is left alone after its first failed renewal in a row.
	// Each further failure doubles it.
	loginRenewalBackoffFirst = time.Minute
	// loginRenewalBackoffMax caps how long an account is left alone.
	loginRenewalBackoffMax = time.Hour
)

// loginRenewalBackoff is the record of an account whose renewal for tented sessions failed.
type loginRenewalBackoff struct {
	// Failures counts the renewals that failed in a row.
	Failures int `json:"failures,omitempty"`
	// RetryAt is the Unix time in milliseconds before which the account is not renewed again; 0 for none.
	RetryAt int64 `json:"retryAt,omitempty"`
}

// heldLoginFileName is the record, in a run's directory, of the access token the run's session holds.
// A launch records the token its session takes up as it starts,
// and a renewal after a failed login records the token it counted as renewed.
// A run inside tenter records its token with no expiry, since no restart ahead of expiry applies to it.
// The record lives in the run's directory, so a process that attaches to the run anew reads it too.
const heldLoginFileName = "login-held.json"

// heldLogin is the record heldLoginFileName holds: the token's SHA-256 digest, never the token, and its expiry.
type heldLogin struct {
	TokenSHA256 string `json:"tokenSha256"`
	// ExpiresAt is the token's expiry in Unix milliseconds, 0 for a login that records none.
	ExpiresAt int64 `json:"expiresAt,omitempty"`
}

// loginTokenDigest returns the hex SHA-256 digest of token.
func loginTokenDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// readHeldLogin returns the record of the token the session of the run in runDir holds, and whether there is one.
// An unreadable record counts as none.
func readHeldLogin(runDir string) (heldLogin, bool) {
	path := filepath.Join(runDir, heldLoginFileName)
	record, found, err := state.ReadJSON[heldLogin](path, lockPathOf(path))
	if err != nil || !found || record.TokenSHA256 == "" {
		return heldLogin{}, false
	}
	return record, true
}

// rememberHeldLogin records login as the one the session of the run in runDir holds.
// confined marks a run inside tenter, whose record keeps no expiry.
// A failed write is logged at Warn, since the launch or renewal it follows still holds.
func rememberHeldLogin(runDir string, login loginToken, confined bool) {
	path := filepath.Join(runDir, heldLoginFileName)
	record := heldLogin{TokenSHA256: loginTokenDigest(login.accessToken)}
	if !confined && !login.expiresAt.IsZero() {
		record.ExpiresAt = login.expiresAt.UnixMilli()
	}
	if err := state.WriteJSON(path, lockPathOf(path), record); err != nil {
		logger.Warn("claudeengine: record the token a run's session holds failed", "runDir", runDir, "error", err)
	}
}

// recordLaunchLogin records the token the launch's session takes up, read from launched's login directory.
// A session inside tenter takes up the real token tenter injects, so the record holds that token's digest and no expiry.
// No renewal ahead of expiry so restarts such a session, and a renewal after a failed login compares the real token.
// A file that holds no readable token drops an earlier launch's record, so no stale expiry stands for the session.
func recordLaunchLogin(runDir string, launched launchedAccount) {
	login, err := readLoginToken(launched.loginDir())
	if err == nil {
		rememberHeldLogin(runDir, login, launched.LoginDir != "")
		return
	}
	if err := os.Remove(filepath.Join(runDir, heldLoginFileName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		logger.Warn("claudeengine: drop the record of the token a run's session holds failed", "runDir", runDir, "error", err)
	}
}

// renewalAccount returns the config directory that holds the real login of the account the run in runDir launched under,
// and the way forward that logs its account in again.
// For a session inside tenter that is the account's own directory, not the confined one the session runs on.
// confined reports whether the session runs inside tenter.
// It refuses a run that records no account.
func (c *Claude) renewalAccount(runDir string) (configDir, wayForward string, confined bool, err error) {
	launched, found, err := readLaunchedAccount(runDir)
	if err != nil {
		return "", "", false, fmt.Errorf("claudeengine: read the account the run in %s launched under: %w", runDir, err)
	}
	if !found || launched.ConfigDir == "" {
		return "", "", false, fmt.Errorf("claudeengine: the run in %s records no account it launched under, so no login is renewed; way forward: log the run's account in again with %s",
			runDir, c.loginStep("<account>"))
	}
	return launched.loginDir(), "way forward: log the account in again with " + c.loginStep(cmp.Or(launched.Account, "<account>")), launched.LoginDir != "", nil
}

// RenewLogin implements shuttleengine.LoginRenewer for the config directory the run's account record names.
// A token that is not expired counts as renewed, since another session or a login may have renewed it since.
// With again set the provider refused the token the run's session holds, which the run's directory records.
// Only an unexpired token other than that one then counts without the command.
// Otherwise it runs `claude auth status` with CLAUDE_CONFIG_DIR set to that directory.
// It runs it only when this process is outside every tent, since a token renewed inside one could not be stored.
// It runs it under the directory's renewal lock.
// Inside a tent it returns an error instead.
// The login is renewed when the credentials file then holds a token that is not expired.
// With again set it must also differ from the refused token.
// That is the file's token before the command when the run's directory records none.
// A file that holds such a token once the lock is held, stored by a renewal that held the lock first, runs no command.
// The executable is claude.binary when the engine is told a hub's directories, and `claude` on PATH otherwise.
// An error names `lym claude login` for the account as the way forward, and none holds the file's content.
func (c *Claude) RenewLogin(runDir string, again bool) error {
	configDir, wayForward, confined, err := c.renewalAccount(runDir)
	if err != nil {
		return err
	}
	before, beforeErr := readLoginToken(configDir)
	held, heldKnown := readHeldLogin(runDir)
	refused := held.TokenSHA256
	if beforeErr == nil && before.usableAt(c.now()) && (!again || heldKnown && loginTokenDigest(before.accessToken) != refused) {
		rememberHeldLogin(runDir, before, confined)
		return nil
	}
	if c.insideTent() {
		return fmt.Errorf("claudeengine: the login in %s was not renewed, since this process runs inside a tent, where a renewed login cannot be stored; %s",
			configDir, wayForward)
	}
	refusedKnown := heldKnown
	if !refusedKnown && beforeErr == nil {
		refused, refusedKnown = loginTokenDigest(before.accessToken), true
	}
	binary, err := c.configuredBinary()
	if err != nil {
		return err
	}
	renewed := func(login loginToken) bool {
		return login.usableAt(c.now()) && (!again || !refusedKnown || loginTokenDigest(login.accessToken) != refused)
	}
	runErr := c.renewLoginUnderLock(binary, configDir, renewed)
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
	rememberHeldLogin(runDir, after, confined)
	return nil
}

// LoginFile implements shuttleengine.LoginFileReader.
// It returns the credentials file that holds the real login of the account the run's account record names.
// found is false for a run whose record is unreadable or names no config directory.
func (c *Claude) LoginFile(runDir string) (path string, found bool) {
	launched, found, err := readLaunchedAccount(runDir)
	if err != nil || !found || launched.ConfigDir == "" {
		return "", false
	}
	return filepath.Join(launched.loginDir(), credentialsFileName), true
}

// HeldLoginExpiry implements shuttleengine.LoginRenewer from the run directory's record of the token its session holds.
// known is false for a run that records no token, and for a token that records no expiry.
func (c *Claude) HeldLoginExpiry(runDir string) (expiresAt time.Time, known bool) {
	held, found := readHeldLogin(runDir)
	if !found || held.ExpiresAt == 0 {
		return time.Time{}, false
	}
	return time.UnixMilli(held.ExpiresAt).UTC(), true
}

// RenewLoginAhead implements shuttleengine.LoginRenewer for the config directory the run's account record names.
// A token other than the one the run's directory records for its session, valid past validPast, counts as renewed.
// Another session, a renewal by a process outside every tent, or a login may have stored such a token.
// Otherwise it runs `claude auth status` with CLAUDE_CONFIG_DIR set to that directory, only outside every tent.
// It runs it under the directory's renewal lock, and not at all when the file holds such a token once the lock is held.
// The login is then renewed when the credentials file holds such a token.
// It records nothing, since the restart that takes up the token records it at its launch.
// No error it returns holds the file's content.
func (c *Claude) RenewLoginAhead(runDir string, validPast time.Time) error {
	configDir, _, _, err := c.renewalAccount(runDir)
	if err != nil {
		return err
	}
	held, heldKnown := readHeldLogin(runDir)
	replaces := func(login loginToken) bool {
		return (!heldKnown || loginTokenDigest(login.accessToken) != held.TokenSHA256) &&
			(login.expiresAt.IsZero() || login.expiresAt.After(validPast))
	}
	if before, err := readLoginToken(configDir); err == nil && replaces(before) {
		return nil
	}
	if c.insideTent() {
		return fmt.Errorf("claudeengine: the login in %s was not renewed ahead of its expiry, since this process runs inside a tent, where a renewed login cannot be stored",
			configDir)
	}
	binary, err := c.configuredBinary()
	if err != nil {
		return err
	}
	runErr := c.renewLoginUnderLock(binary, configDir, replaces)
	after, err := readLoginToken(configDir)
	switch {
	case err != nil:
		return fmt.Errorf("claudeengine: the login in %s was not renewed ahead of its expiry: %w", configDir, errors.Join(runErr, err))
	case !replaces(after):
		return fmt.Errorf("claudeengine: the login in %s was not renewed ahead of its expiry: its credentials hold no access token other than the session's valid past %s%s",
			configDir, validPast.UTC().Format(time.RFC3339), causeSuffix(runErr))
	}
	return nil
}

// RenewDueLogins implements shuttleengine.LoginKeeper over the hub's registered accounts.
// Those are every registered account, except while the hub sets claude.account_letters;
// they are then only the accounts its letters map to.
// It picks the one whose credentials file holds the access token that expires first before due.
// One call so runs at most one command.
// It picks no token that records no expiry, no unreadable file and no login whose refreshTokenExpiresAt has passed.
// Nor does it pick an account its back-off leaves alone.
// It runs `claude auth status` with CLAUDE_CONFIG_DIR set to the picked account's directory.
// It runs it under the directory's renewal lock.
// The login is renewed when the file then holds a token that outlasts due, or one that records no expiry.
// A failed renewal leaves the account alone for loginRenewalBackoffFirst.
// Each further failure in a row doubles that, up to loginRenewalBackoffMax.
// An account whose stored refresh token no longer works so does not run at every call, and a renewal ends the back-off.
// It refuses inside a tent before it reads any account.
// No error it returns holds the file's content.
func (c *Claude) RenewDueLogins(due time.Time) error {
	if c.insideTent() {
		return errors.New("claudeengine: no login is renewed from inside a tent, where a renewed login cannot be stored")
	}
	if _, err := c.loadAccountConfig(); err != nil {
		return err
	}
	accounts, letters, err := c.accountContext()
	if err != nil {
		return err
	}
	hub := letters.hubLetters(accounts)
	now := c.now()
	var (
		picked       numberedAccount
		pickedName   string
		pickedExpiry time.Time
	)
	for _, account := range accounts {
		accountLetters := letters.lettersOf(account.number, hub)
		if letters.listed != nil && len(accountLetters) == 0 {
			continue
		}
		before, err := readLoginToken(account.configDir)
		if err != nil || before.expiresAt.IsZero() || before.expiresAt.After(due) {
			continue
		}
		if !pickedExpiry.IsZero() && !before.expiresAt.Before(pickedExpiry) {
			continue
		}
		if ends := readLoginEnd(runtime.GOOS, account.configDir); !ends.IsZero() && !ends.After(now) {
			continue
		}
		backoff, err := c.readLoginRenewalBackoff(account.configDir)
		if err != nil {
			return err
		}
		if backoff.RetryAt != 0 && now.Before(time.UnixMilli(backoff.RetryAt)) {
			continue
		}
		picked, pickedName, pickedExpiry = account, accountLabel(accountLetters, account.number), before.expiresAt
	}
	if pickedExpiry.IsZero() {
		return nil
	}
	binary, err := c.configuredBinary()
	if err != nil {
		return err
	}
	outlasts := func(login loginToken) bool {
		return login.expiresAt.IsZero() || login.expiresAt.After(due)
	}
	runErr := c.renewLoginUnderLock(binary, picked.configDir, outlasts)
	after, err := readLoginToken(picked.configDir)
	var failure error
	switch {
	case err != nil:
		failure = fmt.Errorf("claudeengine: the login of account %s was not renewed: %w", pickedName, errors.Join(runErr, err))
	case !outlasts(after):
		failure = fmt.Errorf("claudeengine: the login of account %s was not renewed, and its access token expires at %s%s",
			pickedName, after.expiresAt.UTC().Format(time.RFC3339), causeSuffix(runErr))
	}
	return errors.Join(failure, c.recordLoginRenewalOutcome(picked.configDir, failure == nil, now))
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

// renewLoginUnderLock runs the renewal's Claude Code command with binary on configDir.
// It holds the directory's renewal lock while the command runs.
// Two renewals of one directory so never run Claude Code at once, which could spend one rotating refresh token twice.
// Once it holds the lock it reads the credentials file again,
// and it runs nothing when renewed accepts the token there, which a renewal that held the lock first stored.
// It waits for the lock at most loginRenewalTimeout, and returns an error when the lock stays held or cannot be taken.
func (c *Claude) renewLoginUnderLock(binary, configDir string, renewed func(loginToken) bool) error {
	lockPath, err := c.loginRenewalPath(configDir, ".lock")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return fmt.Errorf("create the directory of the login renewal lock %s: %w", lockPath, err)
	}
	held, acquired, err := lock.AcquireWriteLockWithin(lockPath, loginRenewalTimeout)
	if err != nil {
		return fmt.Errorf("lock the login renewal of %s: %w", configDir, err)
	}
	if !acquired {
		return fmt.Errorf("another renewal of the login in %s held its lock past %s", configDir, loginRenewalTimeout)
	}
	defer func() { _ = held.Release() }()
	if current, err := readLoginToken(configDir); err == nil && renewed(current) {
		return nil
	}
	return c.runLoginRenewal(binary, configDir)
}

// loginRenewalPath returns the path, with ext appended, of the login renewal record of configDir.
// It sits under the machine-wide Claude account directory, named by a digest of configDir.
// Every process outside a tent, of any hub on the machine, so reaches the same one.
func (c *Claude) loginRenewalPath(configDir, ext string) (string, error) {
	dir, err := c.machineDir()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(filepath.Clean(configDir)))
	return filepath.Join(dir, lymdirs.ClaudeLoginRenewalDirName, hex.EncodeToString(sum[:8])+ext), nil
}

// readLoginRenewalBackoff returns the back-off record of the account whose config directory is configDir.
// A missing or undecodable record reads as none.
func (c *Claude) readLoginRenewalBackoff(configDir string) (loginRenewalBackoff, error) {
	path, err := c.loginRenewalPath(configDir, ".json")
	if err != nil {
		return loginRenewalBackoff{}, err
	}
	return readCacheRecord[loginRenewalBackoff](path)
}

// recordLoginRenewalOutcome keeps the back-off record of configDir's account after a renewal at now.
// A renewal clears the record.
// A failure leaves the account alone for loginRenewalBackoffFirst, doubled for each failure in a row before it.
// The delay stops growing at loginRenewalBackoffMax.
func (c *Claude) recordLoginRenewalOutcome(configDir string, renewed bool, now time.Time) error {
	path, err := c.loginRenewalPath(configDir, ".json")
	if err != nil {
		return err
	}
	err = updateCacheRecord(path, func(current loginRenewalBackoff) (loginRenewalBackoff, error) {
		if renewed {
			return loginRenewalBackoff{}, nil
		}
		// Six doublings already pass the cap, and stopping there keeps the shift from overflowing.
		delay := min(loginRenewalBackoffFirst<<min(current.Failures, 6), loginRenewalBackoffMax)
		return loginRenewalBackoff{Failures: current.Failures + 1, RetryAt: now.Add(delay).UnixMilli()}, nil
	})
	if err != nil {
		return fmt.Errorf("claudeengine: record the back-off of the login renewal in %s: %w", configDir, err)
	}
	return nil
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
