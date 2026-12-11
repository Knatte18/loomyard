// selfreading.go takes an account's usage reading itself, from Claude's usage endpoint with the account's own login.
// Otherwise only a running session's status line reads an account, so one whose sessions all ended keeps an old reading.
// The endpoint and the credentials file are Claude Code internals.
// Every failure leaves the stored reading as it stands.

package claudeengine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

const (
	// claudeUsageEndpoint is Claude's account usage endpoint, the one Claude Code's own usage view reads.
	claudeUsageEndpoint = "https://api.anthropic.com/api/oauth/usage"
	// usageEndpointBeta is the beta flag the endpoint requires of a request that carries an OAuth access token.
	usageEndpointBeta = "oauth-2025-04-20"
	// selfReadingAge is the age past which an account's reading is stale for a judgment.
	// A running session's status line reads its account every sampleSpacing, so an account with one never reaches it.
	selfReadingAge = 10 * time.Minute
	// selfReadingTimeout bounds one request to the endpoint.
	selfReadingTimeout = 5 * time.Second
	// accessTokenMargin is how long before its expiry an access token counts as expired,
	// so no request carries a token that lapses in flight.
	accessTokenMargin = time.Minute
	// usageAnswerLimit caps the bytes of an answer the endpoint's reader takes.
	usageAnswerLimit = 64 * 1024
)

// errNoAccessToken reports a login whose credentials file holds no OAuth access token, or one lym cannot read.
var errNoAccessToken = errors.New("the account's login holds no OAuth access token lym can read")

// refreshStaleReadings takes a usage reading itself for each of accounts whose stored reading is stale.
// A reading is stale when no window of the account's machine-wide record was read within selfReadingAge,
// and no hub of the machine tried a reading of its own within that span either.
// It sends the accounts' requests at once and returns when all have ended.
// An account whose login holds no usable access token is skipped, and a failed request is logged.
// Either way the stored record stands, and nothing here fails the judgment that follows.
func (c *Claude) refreshStaleReadings(accounts []numberedAccount) {
	dir, err := c.machineDir()
	if err != nil {
		// The judgment that follows resolves the directory again and reports the error.
		return
	}
	var group sync.WaitGroup
	for _, account := range accounts {
		group.Go(func() { c.refreshStaleReading(dir, account) })
	}
	group.Wait()
}

// refreshStaleReading takes account's reading itself when its record in the machine-wide directory dir is stale.
// It first marks the record as tried, under the record's lock, so no other hub sends the same request within the span.
// A record a status line or another hub refreshed in the meantime is left alone.
func (c *Claude) refreshStaleReading(dir string, account numberedAccount) {
	path := usageFilePath(dir, account.id())
	now := c.now()
	stored, err := readCacheRecord[usageRecord](path)
	if err != nil || !stored.readingStale(now) {
		return
	}
	token, err := accountAccessToken(runtime.GOOS, account, now)
	if err != nil {
		logger.Debug("claudeengine: the account's usage reading is stale, and its login gives lym no token to take one", "account", account.number, "err", err)
		return
	}
	tried := false
	err = updateCacheRecord(path, func(stored usageRecord) (usageRecord, error) {
		if stored.readingStale(now) {
			stored.SelfReadAt, tried = now.Unix(), true
		}
		return stored, nil
	})
	if err != nil {
		logger.Warn("claudeengine: the try of the account's own usage reading was not recorded, so none is taken", "account", account.number, "err", err)
		return
	}
	if !tried {
		return
	}
	answer, err := requestUsageEndpoint(cmp.Or(c.usageEndpoint, claudeUsageEndpoint), token)
	if err != nil {
		logger.Warn("claudeengine: the account's usage endpoint gave no reading, so its stale reading stands", "account", account.number, "err", err)
		return
	}
	read, err := parseUsageAnswer(answer, now)
	if err != nil {
		logger.Warn("claudeengine: the account's usage endpoint answered in a form lym does not read, so its stale reading stands", "account", account.number, "err", err)
		return
	}
	if len(read.Windows) == 0 {
		return
	}
	if err := writeUsage(dir, account.id(), read); err != nil {
		logger.Warn("claudeengine: the account's own usage reading was not written", "account", account.number, "err", err)
	}
}

// readingStale reports whether the record's reading is stale at now:
// none of its windows was read within selfReadingAge, and no reading of its own was tried within it.
func (r usageRecord) readingStale(now time.Time) bool {
	cutoff := now.Add(-selfReadingAge).Unix()
	if r.SelfReadAt > cutoff {
		return false
	}
	for _, window := range r.Windows {
		if window.ReadAt > cutoff {
			return false
		}
	}
	return true
}

// accountAccessToken returns the OAuth access token account's login holds on the platform goos names, at now.
// On darwin the login is in the keychain, which lym does not read, so it returns errNoAccessToken.
// Elsewhere it reads `claudeAiOauth.accessToken` from the credentials file in the account's config directory.
// It refuses a token that expires within accessTokenMargin, since only Claude Code renews it:
// a renewal by lym would rotate the login's refresh token under the sessions that hold it.
// A login that records no expiry gives its token unchecked.
// No error it returns holds the file's content.
func accountAccessToken(goos string, account numberedAccount, now time.Time) (string, error) {
	if goos == "darwin" {
		return "", errNoAccessToken
	}
	login, err := readLoginToken(account.configDir)
	if err != nil {
		return "", err
	}
	if !login.usableAt(now) {
		return "", fmt.Errorf("the login's access token expires at %s; a Claude session on the account renews it", login.expiresAt.UTC().Format(time.RFC3339))
	}
	return login.accessToken, nil
}

// loginToken is the OAuth access token a login holds, with its expiry; a zero expiry is a login that records none.
type loginToken struct {
	accessToken string
	expiresAt   time.Time
}

// readLoginToken reads `claudeAiOauth.accessToken` and its expiry from the credentials file in configDir.
// It returns errNoAccessToken for a file that holds no token, and for one that does not decode.
// No error it returns holds the file's content.
func readLoginToken(configDir string) (loginToken, error) {
	data, err := os.ReadFile(filepath.Join(configDir, credentialsFileName))
	if err != nil {
		return loginToken{}, fmt.Errorf("read the credentials file: %w", err)
	}
	var credentials struct {
		OAuth struct {
			AccessToken string `json:"accessToken"`
			// ExpiresAt is the token's expiry in Unix milliseconds.
			ExpiresAt int64 `json:"expiresAt"`
		} `json:"claudeAiOauth"`
	}
	if json.Unmarshal(data, &credentials) != nil || credentials.OAuth.AccessToken == "" {
		return loginToken{}, errNoAccessToken
	}
	login := loginToken{accessToken: credentials.OAuth.AccessToken}
	if credentials.OAuth.ExpiresAt != 0 {
		login.expiresAt = time.UnixMilli(credentials.OAuth.ExpiresAt)
	}
	return login, nil
}

// usableAt reports whether the token still holds accessTokenMargin after now; a login that records no expiry does.
func (l loginToken) usableAt(now time.Time) bool {
	return l.expiresAt.IsZero() || now.Add(accessTokenMargin).Before(l.expiresAt)
}

// requestUsageEndpoint returns the answer the usage endpoint at url gives a request that carries token.
// It returns an error for a request that fails or times out, and for a status other than 200.
func requestUsageEndpoint(url, token string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), selfReadingTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("build the usage request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("anthropic-beta", usageEndpointBeta)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("request the account's usage: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the usage endpoint answered %s", response.Status)
	}
	answer, err := io.ReadAll(io.LimitReader(response.Body, usageAnswerLimit))
	if err != nil {
		return nil, fmt.Errorf("read the usage endpoint's answer: %w", err)
	}
	return answer, nil
}

// parseUsageAnswer reads the usage windows of the usage endpoint's answer, each stamped as read at now.
// It takes `five_hour` and `seven_day`, each with its `utilization`, a percentage, and its `resets_at`, an RFC 3339 time.
// A window's reset is rounded to the nearest second.
// It drops a window the answer holds as null, as it holds one not yet started, and one that lacks either value.
// It also drops a window readWindow refuses.
// It returns an error for an answer that does not decode; an answer with no window left reads as no window.
func parseUsageAnswer(answer []byte, now time.Time) (usageRecord, error) {
	type answerWindow struct {
		Utilization *float64   `json:"utilization"`
		ResetsAt    *time.Time `json:"resets_at"`
	}
	var payload struct {
		FiveHour *answerWindow `json:"five_hour"`
		SevenDay *answerWindow `json:"seven_day"`
	}
	if err := json.Unmarshal(answer, &payload); err != nil {
		return usageRecord{}, fmt.Errorf("decode the usage endpoint's answer: %w", err)
	}
	record := usageRecord{Windows: map[string]usageWindow{}}
	for window, reading := range map[string]*answerWindow{fiveHourWindow: payload.FiveHour, sevenDayWindow: payload.SevenDay} {
		if reading == nil || reading.Utilization == nil || reading.ResetsAt == nil {
			continue
		}
		if kept, ok := readWindow(window, *reading.Utilization, reading.ResetsAt.Round(time.Second).Unix(), now); ok {
			record.Windows[window] = kept
		}
	}
	return record, nil
}
