// selfreading_contract_test.go drives Claude's real account usage endpoint with a logged-in account of this machine.
// It compares the fields lym reads from its answer with the recorded answers'.
// It also checks that each registered login's credentials file holds the shape lym reads its access token from.
// It needs a registered account whose login holds an unexpired access token, and is run by hand.

package claudeengine

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// usageEndpointRecordEnv names a directory the contract test writes the live answer into, as `live.json`.
const usageEndpointRecordEnv = "LYM_USAGE_ENDPOINT_RECORD"

// readWindowFields returns the fields lym reads that each usage window of answer holds, sorted, by window.
// A window the answer holds as null, as it holds one not yet started, or leaves out is absent from the map.
func readWindowFields(t *testing.T, source string, answer []byte) map[string][]string {
	t.Helper()
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(answer, &payload); err != nil {
		t.Fatalf("decode the %s answer: %v", source, err)
	}
	windows := map[string][]string{}
	for _, window := range accountWindows {
		var fields map[string]json.RawMessage
		if json.Unmarshal(payload[window], &fields) != nil || fields == nil {
			continue
		}
		held := []string{}
		for _, field := range []string{"resets_at", "utilization"} {
			if _, ok := fields[field]; ok {
				held = append(held, field)
			}
		}
		windows[window] = held
	}
	return windows
}

// TestUsageEndpoint_Contract pins that each window of the live answer holds the fields lym reads.
// They must be the fields the same window of every recorded answer holds, and the reader must take the live answer.
// It fails when a registered login's credentials file lacks a string claudeAiOauth.accessToken.
// It also fails when the file's claudeAiOauth.expiresAt is not an integer.
// It skips when no registered account holds a credentials file.
// It takes tier3 and is run by hand only, since it spends a real Claude login.
// Running it is the operator's call, as a desktop session's is.
func TestUsageEndpoint_Contract(t *testing.T) {
	tiergate.Require(t, 3)
	t.Parallel()

	accounts, err := New().registeredAccounts()
	if err != nil {
		t.Fatalf("read the machine's registered accounts: %v", err)
	}
	filesRead := 0
	for _, account := range accounts {
		data, err := os.ReadFile(filepath.Join(account.configDir, credentialsFileName))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatalf("read account %d's credentials file: %v", account.number, err)
		}
		filesRead++
		var credentials struct {
			OAuth map[string]json.RawMessage `json:"claudeAiOauth"`
		}
		if err := json.Unmarshal(data, &credentials); err != nil {
			t.Errorf("account %d's credentials file does not decode as a JSON object with claudeAiOauth", account.number)
			continue
		}
		var accessToken string
		if json.Unmarshal(credentials.OAuth["accessToken"], &accessToken) != nil || accessToken == "" {
			t.Errorf("account %d's claudeAiOauth.accessToken is not a non-empty string", account.number)
		}
		// A login that records no expiry is one the reader accepts, so only a present expiresAt must be an integer.
		var expiresAt int64
		if raw, recorded := credentials.OAuth["expiresAt"]; recorded && json.Unmarshal(raw, &expiresAt) != nil {
			t.Errorf("account %d's claudeAiOauth.expiresAt is not an integer", account.number)
		}
	}
	if filesRead == 0 {
		t.Skip("no registered account holds a credentials file")
	}
	now := time.Now()
	token := ""
	for _, account := range accounts {
		if held, err := accountAccessToken(runtime.GOOS, account, now); err == nil {
			token = held
			break
		}
	}
	if token == "" {
		t.Skip("no registered account on this machine holds an unexpired OAuth access token")
	}
	answer, err := requestUsageEndpoint(claudeUsageEndpoint, token)
	if err != nil {
		t.Fatalf("requestUsageEndpoint() error: %v", err)
	}
	t.Logf("live answer: %s", answer)
	if dir := os.Getenv(usageEndpointRecordEnv); dir != "" {
		if err := os.WriteFile(filepath.Join(dir, "live.json"), answer, 0o644); err != nil {
			t.Errorf("record the live answer: %v", err)
		}
	}
	if _, err := parseUsageAnswer(answer, now); err != nil {
		t.Errorf("parseUsageAnswer(live answer) error: %v", err)
	}
	live := readWindowFields(t, "live", answer)
	if len(live) == 0 {
		t.Errorf("live answer holds no usage window; want at least %s", sevenDayWindow)
	}
	recorded, err := filepath.Glob(filepath.Join(usageAnswersDir, "*.json"))
	if err != nil {
		t.Fatalf("list the recorded answers: %v", err)
	}
	for _, path := range recorded {
		recording, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		for window, want := range readWindowFields(t, path, recording) {
			if got, held := live[window]; held && !slices.Equal(got, want) {
				t.Errorf("live answer's %s fields = %v; want %v, as %s holds", window, got, want, filepath.Base(path))
			}
		}
	}
}
