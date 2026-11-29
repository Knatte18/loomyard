// recordings_test.go replays each scenario over its recording through a real pullrequest client.
// It also pins how a recording is made and what a replay answers and refuses.

package ghrec_test

import (
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/testkit/ghrec"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRecordings_Replay(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, name := range ghrec.Names() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			scenario, ok := scenarios[name]
			if !ok {
				t.Fatalf("recording %s names no scenario of the package", name)
			}
			rec, err := ghrec.Embedded(name)
			if err != nil {
				t.Fatalf("Embedded(%q) error = %v", name, err)
			}
			replayScenario(t, name, scenario, rec)
		})
	}
}

// replayScenario drives the scenario over a replay of rec bound to values of its own.
// It reports on t each way the replay differs from the recording.
func replayScenario(t *testing.T, name string, scenario scenario, rec ghrec.Recording) {
	t.Helper()
	const owner, repo, number, base = "replay-owner", "replay-repo", 7, "replay-base"
	bindings := scenarioBindings(owner, repo, number, base)
	bindings["{head}"] = "replay-head-commit"
	bindings["{pr-title}"] = "replay pull request title"
	bindings["{pr-body}"] = "replay pull request body"
	replay := ghrec.NewReplay(name, rec, bindings)

	got, _ := scenario.run(t.Context(), pullrequest.NewWithClient(replay.Client(), owner, repo), number, base)

	if diff := cmp.Diff(replay.Readings(), got); diff != "" {
		t.Errorf("readings over the replay mismatch (-recorded +got):\n%s", diff)
	}
	if unanswered := replay.Unanswered(); len(unanswered) > 0 {
		t.Errorf("recording %s holds no answer to %q", name, unanswered)
	}
	if remaining := replay.Remaining(); len(remaining) > 0 {
		t.Errorf("recorded changes the scenario never made: %q", remaining)
	}
}

func TestNamesAndEmbedded_HoldTheTestdataRecordings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	files, err := filepath.Glob("testdata/*.json")
	if err != nil {
		t.Fatalf("Glob() error = %v", err)
	}
	var want []string
	for _, file := range files {
		want = append(want, strings.TrimSuffix(filepath.Base(file), ".json"))
	}
	if got := ghrec.Names(); !slices.Equal(got, want) {
		t.Errorf("Names() = %q; want %q", got, want)
	}
	if _, err := ghrec.Embedded("no-such"); err == nil {
		t.Errorf("Embedded(%q) error = nil; want a refusal", "no-such")
	}
}

// roundTripFunc is an http.RoundTripper that answers through a function.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// send sends one request, which names an API version, through client and returns the answer's status, headers and body.
func send(t *testing.T, client *http.Client, method, target, body string) (int, http.Header, string, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, target, strings.NewReader(body))
	if err != nil {
		t.Fatalf("NewRequest(%s %s) error = %v", method, target, err)
	}
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read the answer to %s %s: %v", method, target, err)
	}
	return resp.StatusCode, resp.Header, string(data), nil
}

func TestReplayClient_SendsToTheReplayAndDecodes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	recorder := ghrec.NewRecorder(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{},
			Body: io.NopCloser(strings.NewReader(`{"opaque":"answer"}`)), Request: req}, nil
	}))
	if _, _, _, err := send(t, &http.Client{Transport: recorder}, http.MethodGet, "https://api.github.com/x/thing", ""); err != nil {
		t.Fatalf("send through the recorder: %v", err)
	}
	path := ghrec.Path(t.TempDir(), "opaque")
	if err := ghrec.Save(path, recorder.Recording("record command", time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC), nil, nil)); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	loaded, err := ghrec.Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	replay := ghrec.NewReplay("opaque", loaded, nil)

	client := replay.Client()
	req, err := client.NewRequest(http.MethodGet, "x/thing", nil)
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	var got map[string]string
	resp, err := client.Do(t.Context(), req, &got)
	if err != nil {
		t.Fatalf("Do() error = %v", err)
	}
	if target := resp.Request.URL.String(); target != "http://ghrec.invalid/x/thing" {
		t.Errorf("request URL = %s; want it under the replay's root", target)
	}
	if diff := cmp.Diff(map[string]string{"opaque": "answer"}, got); diff != "" {
		t.Errorf("decoded answer mismatch (-want +got):\n%s", diff)
	}
}

// TestRecorderAndReplay_BindTheTestsOwnValues records a run of requests, then saves and loads the recording.
// It replays the loaded recording with other bound values.
// The answers it records are opaque text the kit never interprets, standing for no GitHub answer.
func TestRecorderAndReplay_BindTheTestsOwnValues(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		mainRead    = "https://api.github.com/x/recorded-org/7?base=main&head=recorded-org%3Atask"
		mainChange  = "https://api.github.com/x/recorded-org/7"
		otherRead   = "https://api.github.com/y/recorded-org-tools"
		failedRead  = "https://api.github.com/x/recorded-org/7/fail"
		firstChange = `{"title":"recorded-org's \"title\"","text":"one line\n\"quoted\""}`
		nextChange  = `{"title":"second"}`
	)
	answers := 0
	recorder := ghrec.NewRecorder(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/fail") {
			return nil, errors.New("connection reset by recorded peer")
		}
		answers++
		header := http.Header{"Content-Type": {"application/json"}, "X-Dropped": {"1"}}
		body := `{"n":` + strings.Repeat("1", answers) + `}`
		if answers == 1 {
			header.Set("Link", `<https://api.github.com/x/recorded-org/7?page=2>; rel="next"`)
			body = `{"n":1,"who":"recorded-org","url":"https://api.github.com/x/recorded-org",` +
				`"repo":"recorded-org-tools","text":"one line\n\"quoted\""}`
		}
		return &http.Response{StatusCode: http.StatusOK, Header: header, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	}))
	recording := &http.Client{Transport: recorder}
	for _, call := range [][3]string{
		{http.MethodGet, mainRead, ""},
		{http.MethodPatch, mainChange, firstChange},
		{http.MethodGet, mainRead, ""},
		{http.MethodGet, otherRead, ""},
		{http.MethodPatch, mainChange, nextChange},
		{http.MethodPatch, mainChange, firstChange},
	} {
		if _, _, _, err := send(t, recording, call[0], call[1], call[2]); err != nil {
			t.Fatalf("send %s %s through the recorder: %v", call[0], call[1], err)
		}
	}
	const wantFailure = `Get "https://api.github.com/x/recorded-org/7/fail": connection reset by recorded peer`
	if _, _, _, err := send(t, recording, http.MethodGet, failedRead, ""); err == nil || err.Error() != wantFailure {
		t.Errorf("failed request through the recorder error = %v; want %s", err, wantFailure)
	}
	const editFailure = "PATCH https://api.github.com/x/recorded-org/7: 422 on pull request #7, not #77"
	readings := []ghrec.Reading{
		ghrec.NewReading("read", map[string]string{"who": "recorded-org"}, nil),
		ghrec.NewReading("edit", nil, errors.New(editFailure)),
	}
	if diff := cmp.Diff(ghrec.Reading{Step: "edit", Err: editFailure}, readings[1]); diff != "" {
		t.Errorf("NewReading() of a failed step mismatch (-want +got):\n%s", diff)
	}
	rec := recorder.Recording("record command", time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC), ghrec.Bindings{
		"{owner}": "recorded-org", "{repo}": "recorded-org-tools", "{number}": "7", "{body}": "one line\n\"quoted\"",
		"{base}": "main",
	}, readings)

	jsonType := map[string]string{"Content-Type": "application/json"}
	const query = "base=%7Bbase%7D&head=%7Bowner%7D%3Atask"
	const recordedPath = "/x/{owner}/{number}"
	const placedChange = `{"title":"{owner}'s \"title\"","text":"{body}"}`
	wantRec := ghrec.Recording{
		Source: ghrec.Source{Command: "record command", Date: "2026-11-28", APIVersion: "2022-11-28"},
		Exchanges: []ghrec.Exchange{
			{Method: http.MethodGet, Path: recordedPath, Query: query, Status: http.StatusOK,
				Header:   map[string]string{"Content-Type": "application/json", "Link": `<{api}x/{owner}/{number}?page=2>; rel="next"`},
				Response: `{"n":1,"who":"{owner}","url":"{api}x/{owner}","repo":"{repo}","text":"{body}"}`},
			{Method: http.MethodPatch, Path: recordedPath, Body: placedChange, Status: http.StatusOK, Header: jsonType, Response: `{"n":11}`},
			{Method: http.MethodGet, Path: recordedPath, Query: query, Status: http.StatusOK, Header: jsonType, Response: `{"n":111}`},
			{Method: http.MethodGet, Path: "/y/{repo}", Status: http.StatusOK, Header: jsonType, Response: `{"n":1111}`},
			{Method: http.MethodPatch, Path: recordedPath, Body: nextChange, Status: http.StatusOK, Header: jsonType, Response: `{"n":11111}`},
			{Method: http.MethodPatch, Path: recordedPath, Body: placedChange, Status: http.StatusOK, Header: jsonType, Response: `{"n":111111}`},
			{Method: http.MethodGet, Path: recordedPath + "/fail", Err: "connection reset by recorded peer"},
		},
		Readings: []ghrec.Reading{
			{Step: "read", Value: map[string]any{"who": "{owner}"}},
			{Step: "edit", Err: "PATCH {api}x/{owner}/{number}: 422 on pull request #{number}, not #77"},
		},
	}
	path := ghrec.Path(t.TempDir(), "opaque")
	if err := ghrec.Save(path, rec); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	loaded, err := ghrec.Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if diff := cmp.Diff(wantRec, loaded); diff != "" {
		t.Errorf("saved recording mismatch (-want +got):\n%s", diff)
	}

	replay := ghrec.NewReplay("opaque", loaded, ghrec.Bindings{
		"{owner}": "test-org", "{repo}": "test-tools", "{number}": "12", "{body}": "other\n\"words\"",
		"{base}": "trunk",
	})
	replaying := &http.Client{Transport: replay}
	answer := func(method, target, body string) (http.Header, string) {
		t.Helper()
		status, header, got, err := send(t, replaying, method, "http://ghrec.invalid"+target, body)
		if err != nil {
			t.Fatalf("replay %s %s: %v", method, target, err)
		}
		if status != http.StatusOK {
			t.Errorf("replay %s %s status = %d; want %d", method, target, status, http.StatusOK)
		}
		return header, got
	}
	expect := func(step, method, target, body, want string) {
		t.Helper()
		if _, got := answer(method, target, body); got != want {
			t.Errorf("%s = %s; want %s", step, got, want)
		}
	}
	refuse := func(step, body string) {
		t.Helper()
		if _, _, _, err := send(t, replaying, http.MethodPatch, "http://ghrec.invalid/x/test-org/12", body); err == nil {
			t.Errorf("%s was answered; want a refusal", step)
		}
	}
	const target = "/x/test-org/12?base=trunk&head=test-org%3Atask"
	const change = `{"title":"test-org's \"title\"","text":"other\n\"words\""}`
	const firstRead = `{"n":1,"who":"test-org","url":"http://ghrec.invalid/x/test-org","repo":"test-tools","text":"other\n\"words\""}`
	header, got := answer(http.MethodGet, target, "")
	if got != firstRead {
		t.Errorf("first read = %s; want %s", got, firstRead)
	}
	const wantLink = `<http://ghrec.invalid/x/test-org/12?page=2>; rel="next"`
	if link := header.Get("Link"); link != wantLink {
		t.Errorf("replayed Link header = %s; want %s", link, wantLink)
	}
	expect("repeated read before the change", http.MethodGet, target, "", firstRead)
	described := "PATCH /x/test-org/12 with body " + change
	wantRemaining := []string{described, `PATCH /x/test-org/12 with body {"title":"second"}`, described}
	if diff := cmp.Diff(wantRemaining, replay.Remaining()); diff != "" {
		t.Errorf("Remaining() before the changes mismatch (-want +got):\n%s", diff)
	}
	refuse("a PATCH whose body the recording does not hold", `{"title":"another title"}`)
	refuse("the second recorded PATCH sent first", nextChange)
	expect("first change", http.MethodPatch, "/x/test-org/12",
		`{ "text": "other\n\"words\"", "title": "test-org's \"title\"" }`, `{"n":11}`)
	expect("a later read of the window", http.MethodGet, "/y/test-tools", "", `{"n":1111}`)
	expect("an earlier read of the window, asked after it", http.MethodGet, target, "", `{"n":111}`)
	expect("that read repeated", http.MethodGet, target, "", `{"n":111}`)
	expect("second change", http.MethodPatch, "/x/test-org/12", nextChange, `{"n":11111}`)
	expect("the first change's body again", http.MethodPatch, "/x/test-org/12", change, `{"n":111111}`)
	if remaining := replay.Remaining(); len(remaining) > 0 {
		t.Errorf("Remaining() after every change = %q; want none", remaining)
	}
	const replayedFailure = `Get "http://ghrec.invalid/x/test-org/12/fail": connection reset by recorded peer`
	if _, _, _, err := send(t, replaying, http.MethodGet, "http://ghrec.invalid/x/test-org/12/fail", ""); err == nil || err.Error() != replayedFailure {
		t.Errorf("replayed failure error = %v; want %s", err, replayedFailure)
	}
	refuse("a change past the last recorded one", change)
	_, _, _, err = send(t, replaying, http.MethodGet, "http://ghrec.invalid/x/test-org/13", "")
	const wantRefusal = "ghrec: recording opaque holds no answer to GET /x/test-org/13 after exchange 7"
	if err == nil || !strings.Contains(err.Error(), wantRefusal) {
		t.Errorf("unrecorded GET error = %v; want one naming %q", err, wantRefusal)
	}
	wantUnanswered := []string{
		`PATCH /x/test-org/12 with body {"title":"another title"}`,
		`PATCH /x/test-org/12 with body {"title":"second"}`,
		described,
		"GET /x/test-org/13",
	}
	if diff := cmp.Diff(wantUnanswered, replay.Unanswered()); diff != "" {
		t.Errorf("Unanswered() mismatch (-want +got):\n%s", diff)
	}
	wantReadings := []ghrec.Reading{
		{Step: "read", Value: map[string]any{"who": "test-org"}},
		{Step: "edit", Err: "PATCH http://ghrec.invalid/x/test-org/12: 422 on pull request #12, not #77"},
	}
	if diff := cmp.Diff(wantReadings, replay.Readings()); diff != "" {
		t.Errorf("Readings() mismatch (-want +got):\n%s", diff)
	}
}

func TestRecorder_DropsA401OnlyWhenTheSameRequestFollows(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// paths are the paths requested in order, and statuses what the real transport answers each with.
		paths    []string
		statuses []int
		want     []ghrec.Exchange
	}{
		{
			name: "ARetried401IsDropped", paths: []string{"/x/a", "/x/a"}, statuses: []int{http.StatusUnauthorized, http.StatusOK},
			want: []ghrec.Exchange{{Method: http.MethodGet, Path: "/x/a", Status: http.StatusOK}},
		},
		{
			name: "A401AnotherRequestFollowsIsKept", paths: []string{"/x/a", "/x/b"}, statuses: []int{http.StatusUnauthorized, http.StatusOK},
			want: []ghrec.Exchange{
				{Method: http.MethodGet, Path: "/x/a", Status: http.StatusUnauthorized},
				{Method: http.MethodGet, Path: "/x/b", Status: http.StatusOK},
			},
		},
		{
			name: "A401NothingFollowsIsKept", paths: []string{"/x/a"}, statuses: []int{http.StatusUnauthorized},
			want: []ghrec.Exchange{{Method: http.MethodGet, Path: "/x/a", Status: http.StatusUnauthorized}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			answered := 0
			recorder := ghrec.NewRecorder(roundTripFunc(func(req *http.Request) (*http.Response, error) {
				status := tt.statuses[answered]
				answered++
				return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
			}))
			for _, p := range tt.paths {
				if _, _, _, err := send(t, &http.Client{Transport: recorder}, http.MethodGet, "https://api.github.com"+p, ""); err != nil {
					t.Fatalf("send GET %s through the recorder: %v", p, err)
				}
			}
			rec := recorder.Recording("record command", time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC), nil, nil)
			if diff := cmp.Diff(tt.want, rec.Exchanges); diff != "" {
				t.Errorf("recorded exchanges mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// failingBody is an answer body whose every read fails with err.
type failingBody struct{ err error }

func (b failingBody) Read([]byte) (int, error) { return 0, b.err }

func (b failingBody) Close() error { return nil }

func TestReplay_FailsABodyReadWithTheTextTheClientReadWhenRecorded(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// cause is the failure's own text, which the client wraps with the request's method and URL.
	const cause = "unexpected EOF in the recorded answer"
	recorder := ghrec.NewRecorder(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		body := failingBody{err: errors.New(cause)}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: body, Request: req}, nil
	}))
	const recordedTarget = "https://api.github.com/repos/recorded-org/recorded-tools/pulls/7"
	_, _, _, err := send(t, &http.Client{Transport: recorder}, http.MethodGet, recordedTarget, "")
	if want := `Get "` + recordedTarget + `": ` + cause; err == nil || err.Error() != want {
		t.Fatalf("send through the recorder error = %v; want %s", err, want)
	}
	rec := recorder.Recording("record command", time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC),
		ghrec.Bindings{"{owner}": "recorded-org", "{repo}": "recorded-tools", "{number}": "7"},
		[]ghrec.Reading{ghrec.NewReading("read", nil, err)})
	wantExchanges := []ghrec.Exchange{{Method: http.MethodGet, Path: "/repos/{owner}/{repo}/pulls/{number}", Err: cause}}
	if diff := cmp.Diff(wantExchanges, rec.Exchanges); diff != "" {
		t.Errorf("recorded exchanges mismatch (-want +got):\n%s", diff)
	}

	replay := ghrec.NewReplay("failed-body-read", rec, ghrec.Bindings{"{owner}": "test-org", "{repo}": "test-tools", "{number}": "12"})
	const replayedTarget = "http://ghrec.invalid/repos/test-org/test-tools/pulls/12"
	want := `Get "` + replayedTarget + `": ` + cause
	_, _, _, err = send(t, &http.Client{Transport: replay}, http.MethodGet, replayedTarget, "")
	if err == nil || err.Error() != want {
		t.Errorf("replayed failure error = %v; want %s", err, want)
	}
	if got := replay.Readings()[0].Err; got != want {
		t.Errorf("replayed reading's error = %s; want %s", got, want)
	}
}

// TestRecorderAndReplay_KeepTheHeadersGoGithubReads records a redirected request and replays it through go-github.
// The replay follows the kept Location to the moved answer.
// go-github reads that answer's rate-limit, Retry-After and OTP headers.
func TestRecorderAndReplay_KeepTheHeadersGoGithubReads(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const movedPath = "/repos/recorded-org/recorded-tools/pulls/7"
	recorder := ghrec.NewRecorder(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		header := http.Header{
			"X-Ratelimit-Limit": {"5000"}, "X-Ratelimit-Remaining": {"4999"}, "X-Ratelimit-Used": {"1"},
			"X-Ratelimit-Reset": {"1795955410"}, "X-Ratelimit-Resource": {"core"}, "X-Dropped": {"1"},
		}
		if req.URL.Path == movedPath {
			header.Set("Location", "https://api.github.com/repositories/42/pulls/7")
			return &http.Response{StatusCode: http.StatusMovedPermanently, Header: header, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
		}
		header.Set("Content-Type", "application/json")
		header.Set("Retry-After", "30")
		header.Set("X-Github-Otp", "required; app")
		return &http.Response{StatusCode: http.StatusOK, Header: header, Body: io.NopCloser(strings.NewReader(`{"n":1}`)), Request: req}, nil
	}))
	status, _, body, err := send(t, &http.Client{Transport: recorder}, http.MethodGet, "https://api.github.com"+movedPath, "")
	if err != nil || status != http.StatusOK || body != `{"n":1}` {
		t.Fatalf("send through the recorder = %d %s, error %v; want 200 with the moved answer", status, body, err)
	}
	rec := recorder.Recording("record command", time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC),
		ghrec.Bindings{"{owner}": "recorded-org", "{repo}": "recorded-tools", "{number}": "7"}, nil)

	wantExchanges := []ghrec.Exchange{
		{Method: http.MethodGet, Path: "/repos/{owner}/{repo}/pulls/{number}", Status: http.StatusMovedPermanently,
			Header: map[string]string{
				"Location":          "{api}repositories/42/pulls/{number}",
				"X-Ratelimit-Limit": "5000", "X-Ratelimit-Remaining": "4999", "X-Ratelimit-Used": "1",
				"X-Ratelimit-Reset": "1795955410", "X-Ratelimit-Resource": "core",
			}},
		{Method: http.MethodGet, Path: "/repositories/42/pulls/{number}", Status: http.StatusOK, Response: `{"n":1}`,
			Header: map[string]string{
				"Content-Type": "application/json", "Retry-After": "30", "X-Github-Otp": "required; app",
				"X-Ratelimit-Limit": "5000", "X-Ratelimit-Remaining": "4999", "X-Ratelimit-Used": "1",
				"X-Ratelimit-Reset": "1795955410", "X-Ratelimit-Resource": "core",
			}},
	}
	if diff := cmp.Diff(wantExchanges, rec.Exchanges); diff != "" {
		t.Errorf("recorded exchanges mismatch (-want +got):\n%s", diff)
	}

	replay := ghrec.NewReplay("headers", rec, ghrec.Bindings{"{owner}": "test-org", "{repo}": "test-tools", "{number}": "12"})
	client := replay.Client()
	req, err := client.NewRequest(http.MethodGet, "repos/test-org/test-tools/pulls/12", nil)
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	var got map[string]int
	resp, err := client.Do(t.Context(), req, &got)
	if err != nil {
		t.Fatalf("Do() error = %v", err)
	}
	if target := resp.Request.URL.String(); target != "http://ghrec.invalid/repositories/42/pulls/12" {
		t.Errorf("the replayed redirect led to %s; want http://ghrec.invalid/repositories/42/pulls/12", target)
	}
	if diff := cmp.Diff(map[string]int{"n": 1}, got); diff != "" {
		t.Errorf("decoded answer mismatch (-want +got):\n%s", diff)
	}
	if rate := resp.Rate; rate.Limit != 5000 || rate.Remaining != 4999 || rate.Used != 1 || rate.Resource != "core" || rate.Reset.Unix() != 1795955410 {
		t.Errorf("Rate = %+v; want limit 5000, remaining 4999, used 1, resource core and reset 1795955410", rate)
	}
	if retry := resp.Header.Get("Retry-After"); retry != "30" {
		t.Errorf("replayed Retry-After = %q; want %q", retry, "30")
	}
	if otp := resp.Header.Get("X-GitHub-OTP"); otp != "required; app" {
		t.Errorf("replayed X-GitHub-OTP = %q; want %q", otp, "required; app")
	}
	if unanswered := replay.Unanswered(); len(unanswered) > 0 {
		t.Errorf("recording headers holds no answer to %q", unanswered)
	}
}
