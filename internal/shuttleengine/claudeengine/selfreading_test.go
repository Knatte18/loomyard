// selfreading_test.go tests the usage reading the engine takes itself from the account usage endpoint:
// the reader over every recorded answer, and when a judgment sends a request, what it writes and what it leaves alone.

package claudeengine

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// usageAnswersDir holds the recorded answers of the account usage endpoint.
const usageAnswersDir = "testdata/usageendpoint"

// selfReadingNow is a time within the window of every reset the recorded answers name.
var selfReadingNow = time.Date(2026, 12, 6, 15, 0, 0, 0, time.UTC)

func TestParseUsageAnswer_RecordedAnswers(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	readAt := selfReadingNow.Unix()
	// 2026-12-09T13:00:00Z, the live answer's seven-day reset of 12:59:59.747 rounded to the second.
	liveSevenDayReset := int64(1796821200)
	tests := []struct {
		file string
		want usageRecord
	}{
		{"five-hour-not-started.json", usageRecord{Windows: map[string]usageWindow{
			sevenDayWindow: {UsedPercentage: 72, ResetsAt: liveSevenDayReset, ReadAt: readAt},
		}, EndpointReadAt: readAt}},
	}
	recorded, err := filepath.Glob(filepath.Join(usageAnswersDir, "*.json"))
	if err != nil {
		t.Fatalf("list the recorded answers: %v", err)
	}
	for i, path := range recorded {
		recorded[i] = filepath.Base(path)
	}
	covered := make([]string, 0, len(tests))
	for _, tt := range tests {
		covered = append(covered, tt.file)
	}
	if slices.Sort(covered); !slices.Equal(recorded, covered) {
		t.Errorf("recorded answers = %v; want the table to cover exactly them, it covers %v", recorded, covered)
	}
	for _, tt := range tests {
		t.Run(strings.TrimSuffix(tt.file, ".json"), func(t *testing.T) {
			t.Parallel()
			answer, err := os.ReadFile(filepath.Join(usageAnswersDir, tt.file))
			if err != nil {
				t.Fatalf("read the recorded answer: %v", err)
			}
			got, err := parseUsageAnswer(answer, selfReadingNow)
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parseUsageAnswer(%s) = %+v, %v; want %+v", tt.file, got, err, tt.want)
			}
		})
	}
}

// usageEndpoint is a local stand-in of the account usage endpoint that answers every request with one recorded answer.
type usageEndpoint struct {
	server *httptest.Server
	mu     sync.Mutex
	// requests are the headers of each request it was sent.
	requests []http.Header
}

// newUsageEndpoint starts a usage endpoint answering with the recorded answer file, closed when t ends.
func newUsageEndpoint(t *testing.T, file string) *usageEndpoint {
	t.Helper()
	answer, err := os.ReadFile(filepath.Join(usageAnswersDir, file))
	if err != nil {
		t.Fatalf("read the recorded answer %s: %v", file, err)
	}
	endpoint := &usageEndpoint{}
	endpoint.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		endpoint.mu.Lock()
		endpoint.requests = append(endpoint.requests, r.Header.Clone())
		endpoint.mu.Unlock()
		_, _ = w.Write(answer)
	}))
	t.Cleanup(endpoint.server.Close)
	return endpoint
}

// sent returns the headers of the requests the endpoint was sent.
func (e *usageEndpoint) sent() []http.Header {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.requests)
}

// loginWithToken gives account number under home a credentials file holding token, which expires at expiresAt.
// The file takes the shape the contract test checks on the machine's real logins.
func loginWithToken(t *testing.T, home string, number int, token string, expiresAt time.Time) {
	t.Helper()
	writeClaudeLayer(t, filepath.Join(numberedConfigDir(home, number), credentialsFileName),
		fmt.Sprintf(`{"claudeAiOauth":{"accessToken":%q,"refreshToken":"refresh","expiresAt":%d}}`, token, expiresAt.UnixMilli()))
}

func TestClaude_SelfTakenReading(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := selfReadingNow
	fiveHour := func(percentage float64, readAgo time.Duration) usageWindow {
		return usageWindow{UsedPercentage: percentage, ResetsAt: now.Add(time.Hour).Unix(), ReadAt: now.Add(-readAgo).Unix()}
	}
	stale := usageRecord{Windows: map[string]usageWindow{fiveHourWindow: fiveHour(98, time.Hour)}}
	triedEarlier := stale
	triedEarlier.SelfReadAt = now.Add(-5 * time.Minute).Unix()
	triedNow := stale
	triedNow.SelfReadAt = now.Unix()
	// 2026-12-09T13:00:00Z, the live answer's seven-day reset of 12:59:59.747 rounded to the second.
	sevenDay := func(percentage float64, readAgo time.Duration) usageWindow {
		return usageWindow{UsedPercentage: percentage, ResetsAt: 1796821200, ReadAt: now.Add(-readAgo).Unix()}
	}
	statusLineRead := usageRecord{Windows: map[string]usageWindow{fiveHourWindow: fiveHour(98, time.Minute), sevenDayWindow: sevenDay(90, time.Minute)}}
	// The live answer holds five_hour as null, so the stored five-hour window stays as it is.
	taken := func(fiveHourReadAgo time.Duration) usageRecord {
		return usageRecord{
			Windows:    map[string]usageWindow{fiveHourWindow: fiveHour(98, fiveHourReadAgo), sevenDayWindow: sevenDay(72, 0)},
			SelfReadAt: now.Unix(), EndpointReadAt: now.Unix(),
		}
	}
	reserve := func(engine *Claude) error {
		_, err := engine.ReserveAccount("build", "opus")
		return err
	}
	admit := func(engine *Claude) error {
		_, err := engine.AdmitAccount(1, "build", "opus")
		return err
	}

	tests := []struct {
		name   string
		stored usageRecord
		// tokenExpiresIn is how long after now account 1's token expires; 0 gives its login no token.
		tokenExpiresIn time.Duration
		// unreachable points the engine at an endpoint that refuses every connection.
		unreachable  bool
		judge        func(*Claude) error
		want         usageRecord
		wantRequests int
	}{
		{name: "AReservationTakesAStaleReadingAfresh", stored: stale, tokenExpiresIn: time.Hour, judge: reserve, want: taken(time.Hour), wantRequests: 1},
		{name: "AnAdmissionTakesAStaleReadingAfresh", stored: stale, tokenExpiresIn: time.Hour, judge: admit, want: taken(time.Hour), wantRequests: 1},
		{
			name:   "AReadingAStatusLineJustRefreshedIsStillTakenAndFallsToTheEndpointsFigure",
			stored: statusLineRead, tokenExpiresIn: time.Hour, judge: reserve, want: taken(time.Minute), wantRequests: 1,
		},
		{name: "AReadingTriedWithinTheSpanSendsNoRequest", stored: triedEarlier, tokenExpiresIn: time.Hour, judge: reserve, want: triedEarlier},
		{name: "ATokenAboutToExpireSendsNoRequestAndMarksNoTry", stored: stale, tokenExpiresIn: 30 * time.Second, judge: reserve, want: stale},
		{name: "ALoginWithNoTokenSendsNoRequestAndMarksNoTry", stored: stale, judge: reserve, want: stale},
		{name: "AnUnreachableEndpointLeavesTheReadingAndMarksTheTry", stored: stale, tokenExpiresIn: time.Hour, unreachable: true, judge: reserve, want: triedNow},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Account 2's login holds no token, so it never sends a request.
			engine := reservingEngine(t, "", "t")
			engine.now = func() time.Time { return now }
			if tt.tokenExpiresIn != 0 {
				loginWithToken(t, engine.home, 1, "token-1", now.Add(tt.tokenExpiresIn))
			}
			seedUsage(t, engine, map[string]usageRecord{"1": tt.stored})
			endpoint := newUsageEndpoint(t, "five-hour-not-started.json")
			engine.usageEndpoint = endpoint.server.URL
			if tt.unreachable {
				closed := httptest.NewServer(http.NotFoundHandler())
				closed.Close()
				engine.usageEndpoint = closed.URL
			}

			if err := tt.judge(engine); err != nil {
				t.Fatalf("judge the accounts: %v", err)
			}
			got, err := readCacheRecord[usageRecord](usageFilePath(machineDirOf(t, engine), "1"))
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("account 1's record = %+v, %v; want %+v", got, err, tt.want)
			}
			requests := endpoint.sent()
			if len(requests) != tt.wantRequests {
				t.Fatalf("endpoint sent %d requests; want %d", len(requests), tt.wantRequests)
			}
			for _, header := range requests {
				if header.Get("Authorization") != "Bearer token-1" || header.Get("anthropic-beta") != usageEndpointBeta {
					t.Errorf("request headers = %v; want account 1's token as a bearer and the beta flag %s", header, usageEndpointBeta)
				}
			}
		})
	}
}
