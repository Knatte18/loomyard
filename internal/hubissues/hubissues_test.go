// hubissues_test.go covers Repo's calls against httptest servers and an in-memory transport,
// so no test reaches real token resolution or the network.

package hubissues_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-github/v75/github"

	"github.com/Knatte18/loomyard/internal/githubclient"
	"github.com/Knatte18/loomyard/internal/hubissues"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/testkit/issuerec"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	repoOwner  = "owner"
	repoName   = "hub-repo"
	issuesPath = "/repos/owner/hub-repo/issues"
)

// The constants are top-level so the untagged-test sleep guard can resolve them.
const (
	pageDelay = 250 * time.Millisecond
	pauseHold = 200 * time.Millisecond
)

// roundTripFunc is an http.RoundTripper that is one function.
type roundTripFunc func(*http.Request) (*http.Response, error)

// RoundTrip implements http.RoundTripper.
func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// requestCapture is one request a test server received.
type requestCapture struct {
	method string
	path   string
	body   map[string]any
}

// captureLog collects the requests a test server receives, safe for the server's goroutines.
type captureLog struct {
	mu       sync.Mutex
	requests []requestCapture
}

// add records req.
func (c *captureLog) add(req requestCapture) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.requests = append(c.requests, req)
}

// all returns a copy of the recorded requests, in the order they were added.
func (c *captureLog) all() []requestCapture {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]requestCapture{}, c.requests...)
}

// newRepo returns the test repository reached through a fixed-token client pointed at server, so no token is resolved.
// It trusts trustedLogins beside the token's own login.
func newRepo(t *testing.T, server *httptest.Server, trustedLogins ...string) *hubissues.Repo {
	t.Helper()
	client := github.NewClient(nil).WithAuthToken("test-token")
	parsed, err := url.Parse(server.URL + "/")
	if err != nil {
		t.Fatalf("url.Parse(%s): %v", server.URL, err)
	}
	client.BaseURL = parsed
	return hubissues.New(client, repoOwner, repoName, trustedLogins...)
}

// newIssueServer returns a server that answers every request with status and respBody, recording each request in log.
func newIssueServer(t *testing.T, status int, respBody string, log *captureLog) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(raw, &decoded)
		log.add(requestCapture{method: r.Method, path: r.URL.Path, body: decoded})
		w.WriteHeader(status)
		if respBody != "" {
			_, _ = w.Write([]byte(respBody))
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestOpen_RefusesNonGitHubURL(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const local = "/srv/git/hub-repo.git"

	repo, err := hubissues.Open(local)

	if err == nil || !strings.Contains(err.Error(), local) {
		t.Errorf("Open(%q) = %v, %v; want an error naming the URL", local, repo, err)
	}
}

func TestListOpenIssues_PaginatesAndExcludesPullRequests(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	var mu sync.Mutex
	var paths []string
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path+"?"+r.URL.RawQuery)
		mu.Unlock()
		if r.URL.Query().Get("page") == "2" {
			_, _ = w.Write([]byte(`[{"number":3,"title":"three","state":"open","labels":[]}]`))
			return
		}
		w.Header().Set("Link", fmt.Sprintf(`<%s%s?page=2>; rel="next"`, server.URL, issuesPath))
		_, _ = w.Write([]byte(`[
			{"number":1,"title":"one","body":"b","html_url":"https://x/1","state":"open","labels":[{"name":"bug"}],"created_at":"2026-01-02T03:04:05Z","comments":4},
			{"number":2,"title":"pr","state":"open","pull_request":{"url":"https://x/pr"}}
		]`))
	}))
	t.Cleanup(server.Close)

	got, err := newRepo(t, server).ListOpenIssues()
	if err != nil {
		t.Fatalf("ListOpenIssues() error = %v; want nil", err)
	}

	if len(got) != 2 || got[0].Number != 1 || got[1].Number != 3 {
		t.Fatalf("ListOpenIssues() = %+v; want issues 1 and 3 with the pull request excluded", got)
	}
	if got[0].Title != "one" || got[0].Body != "b" || got[0].URL != "https://x/1" ||
		len(got[0].Labels) != 1 || got[0].Labels[0] != "bug" || got[0].CreatedAt.Year() != 2026 || got[0].Comments != 4 {
		t.Errorf("ListOpenIssues()[0] = %+v; want its fields carried over, comments 4 included", got[0])
	}
	if got[1].Comments != 0 {
		t.Errorf("ListOpenIssues()[1].Comments = %d; want 0 for an issue whose response omits the count", got[1].Comments)
	}
	if len(paths) != 2 {
		t.Fatalf("request count = %d; want 2 pages", len(paths))
	}
	for _, p := range paths {
		if !strings.HasPrefix(p, issuesPath+"?") || !strings.Contains(p, "state=open") {
			t.Errorf("request = %q; want the %s path with state=open", p, issuesPath)
		}
	}
}

// It sets environment variables and installs the process-wide pause gate, so it does not run in parallel.
func TestListOpenIssues_PausedPageGetsItsOwnDeadline(t *testing.T) {
	tiergate.Require(t, 0)
	// One page fits in the deadline.
	// Two pages do not, and neither does the hold with a page after it.
	const perRequest = 400 * time.Millisecond
	const baseURL = "http://github.invalid"
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("GH_TOKEN", "test-token")
	t.Setenv("GITHUB_TOKEN", "")

	synctest.Test(t, func(t *testing.T) {
		recordPath := filepath.Join(t.TempDir(), pauserecord.RecordFileName)
		setLive := func(live bool) {
			if _, err := pauserecord.Update(recordPath, time.Now(), func(r *pauserecord.Record) error {
				r.Live = nil
				if live {
					r.Live = []pauserecord.Entry{{Scope: pauserecord.ScopeHub, PausedAt: time.Now()}}
				}
				return nil
			}); err != nil {
				t.Errorf("update the pause record: %v", err)
			}
		}
		var sleeps atomic.Int32
		t.Cleanup(pauserecord.InstallGate(pauserecord.Gate{
			Geometry: pauserecord.Geometry{RecordPath: recordPath},
			Notify:   func(string) {},
			Sleep: func(ctx context.Context, d time.Duration) error {
				sleeps.Add(1)
				time.Sleep(pauseHold)
				setLive(false)
				return nil
			},
		}))

		// A connection to a real server would keep the fake clock from moving.
		answer := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			w := httptest.NewRecorder()
			if r.URL.Query().Get("page") == "2" {
				_, _ = w.WriteString(`[{"number":3,"title":"three","state":"open","labels":[]}]`)
			} else {
				setLive(true)
				w.Header().Set("Link", fmt.Sprintf(`<%s%s?page=2>; rel="next"`, baseURL, issuesPath))
				_, _ = w.WriteString(`[{"number":1,"title":"one","state":"open","labels":[]}]`)
			}
			select {
			case <-time.After(pageDelay):
				return w.Result(), nil
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		})
		client, err := githubclient.NewWithBaseURL(baseURL, &http.Client{Transport: answer})
		if err != nil {
			t.Fatalf("NewWithBaseURL(%s): %v", baseURL, err)
		}
		repo := hubissues.New(client, repoOwner, repoName)
		repo.SetPerRequest(perRequest)

		got, err := repo.ListOpenIssues()
		if err != nil {
			t.Fatalf("ListOpenIssues() with a %v deadline error = %v; want nil", perRequest, err)
		}
		if len(got) != 2 || got[0].Number != 1 || got[1].Number != 3 {
			t.Fatalf("ListOpenIssues() = %+v; want issues 1 and 3", got)
		}
		if sleeps.Load() != 1 {
			t.Errorf("gate waits = %d; want the second page held once", sleeps.Load())
		}
	})
}

func TestListIssueComments_PaginatesOldestFirst(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	t.Run("TwoPagesInOrder", func(t *testing.T) {
		t.Parallel()
		commentsPath := issuesPath + "/5/comments"
		var mu sync.Mutex
		var queries []string
		var server *httptest.Server
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != commentsPath {
				t.Errorf("request path = %q; want %q", r.URL.Path, commentsPath)
			}
			mu.Lock()
			queries = append(queries, r.URL.RawQuery)
			mu.Unlock()
			if r.URL.Query().Get("page") == "2" {
				_, _ = w.Write([]byte(`[{"body":"third","created_at":"2026-03-01T00:00:00Z"}]`))
				return
			}
			w.Header().Set("Link", fmt.Sprintf(`<%s%s?page=2>; rel="next"`, server.URL, commentsPath))
			_, _ = w.Write([]byte(`[
				{"body":"first","created_at":"2026-01-01T00:00:00Z","user":{"login":"a"}},
				{"body":"second","created_at":"2026-02-01T00:00:00Z","user":{"login":"b"}}
			]`))
		}))
		t.Cleanup(server.Close)

		got, err := newRepo(t, server).ListIssueComments(5)
		if err != nil {
			t.Fatalf("ListIssueComments() error = %v; want nil", err)
		}

		want := []hubissues.IssueComment{
			{Body: "first", CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)},
			{Body: "second", CreatedAt: time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)},
			{Body: "third", CreatedAt: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)},
		}
		if len(got) != len(want) {
			t.Fatalf("ListIssueComments() = %+v; want %+v", got, want)
		}
		for i := range want {
			if got[i].Body != want[i].Body || !got[i].CreatedAt.Equal(want[i].CreatedAt) {
				t.Errorf("ListIssueComments()[%d] = %+v; want %+v", i, got[i], want[i])
			}
		}
		if len(queries) != 2 {
			t.Fatalf("request count = %d; want 2 pages", len(queries))
		}
		if !strings.Contains(queries[0], "sort=created") || !strings.Contains(queries[0], "direction=asc") {
			t.Errorf("first query = %q; want sort=created and direction=asc", queries[0])
		}
	})

	t.Run("RejectedResponse", func(t *testing.T) {
		t.Parallel()
		server := newIssueServer(t, http.StatusNotFound, `{"message":"Not Found thing"}`, &captureLog{})

		_, err := newRepo(t, server).ListIssueComments(5)

		if err == nil || !strings.Contains(err.Error(), "Not Found thing") || !strings.Contains(err.Error(), "owner/hub-repo") {
			t.Errorf("ListIssueComments() error = %v; want the response message and the repository", err)
		}
	})
}

func TestGetIssue_ReportsPullRequestAndClosedState(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	log := &captureLog{}
	server := newIssueServer(t, http.StatusOK,
		`{"number":7,"title":"t","state":"closed","state_reason":"not_planned","pull_request":{"url":"https://x/pr"}}`, log)

	got, err := newRepo(t, server).GetIssue(7)
	if err != nil {
		t.Fatalf("GetIssue() error = %v; want nil", err)
	}

	if got.Number != 7 || got.State != "closed" || got.StateReason != "not_planned" || !got.PullRequest {
		t.Errorf("GetIssue() = %+v; want issue 7, closed, not_planned, a pull request", got)
	}
	captured := log.all()
	if len(captured) != 1 || captured[0].method != http.MethodGet || captured[0].path != issuesPath+"/7" {
		t.Errorf("requests = %+v; want one GET %s/7", captured, issuesPath)
	}
}

func TestCommentAndClose_SendsCommentThenClose(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		completed bool
		reason    string
	}{{true, "completed"}, {false, "not_planned"}}
	for _, tt := range tests {
		t.Run(tt.reason, func(t *testing.T) {
			t.Parallel()
			log := &captureLog{}
			server := newIssueServer(t, http.StatusOK, `{"number":9}`, log)

			if err := newRepo(t, server).CommentAndClose(9, "folded into x", tt.completed); err != nil {
				t.Fatalf("CommentAndClose() error = %v; want nil", err)
			}

			captured := log.all()
			if len(captured) != 2 {
				t.Fatalf("request count = %d; want 2", len(captured))
			}
			if captured[0].method != http.MethodPost || captured[0].path != issuesPath+"/9/comments" {
				t.Errorf("first request = %s %s; want POST %s/9/comments", captured[0].method, captured[0].path, issuesPath)
			}
			if body, _ := captured[0].body["body"].(string); body != "folded into x" {
				t.Errorf("comment body = %q; want %q", body, "folded into x")
			}
			if captured[1].method != http.MethodPatch || captured[1].path != issuesPath+"/9" {
				t.Errorf("second request = %s %s; want PATCH %s/9", captured[1].method, captured[1].path, issuesPath)
			}
			if captured[1].body["state"] != "closed" || captured[1].body["state_reason"] != tt.reason {
				t.Errorf("close body = %v; want state closed with reason %s", captured[1].body, tt.reason)
			}
		})
	}
}

func TestCommentAndClose_FailedCommentSkipsClose(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	log := &captureLog{}
	server := newIssueServer(t, http.StatusForbidden, `{"message":"Forbidden thing"}`, log)

	err := newRepo(t, server).CommentAndClose(9, "c", true)

	if err == nil || !strings.Contains(err.Error(), "Forbidden thing") {
		t.Fatalf("CommentAndClose() error = %v; want the response message", err)
	}
	if got := len(log.all()); got != 1 {
		t.Errorf("request count = %d; want 1 (no close after a failed comment)", got)
	}
}

func TestCommentAndClose_FailedCloseNamesPostedComment(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	var count atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		count.Add(1)
		if r.Method == http.MethodPatch {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"message":"cannot close"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": 1})
	}))
	t.Cleanup(server.Close)

	err := newRepo(t, server).CommentAndClose(9, "c", false)

	if err == nil {
		t.Fatal("CommentAndClose() error = nil; want the close failure")
	}
	for _, want := range []string{"comment posted", "second comment", "cannot close"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("CommentAndClose() error = %q; want it to contain %q", err.Error(), want)
		}
	}
	if got := count.Load(); got != 2 {
		t.Errorf("request count = %d; want comment then close", got)
	}
}

// recordedEdits is what the issue behind the recording of an edited issue reads as.
var recordedEdits = []hubissues.Edit{
	{Text: "the title", At: time.Date(2019, 11, 22, 19, 0, 0, 0, time.UTC)},
	{Text: "the issue's own text", At: time.Date(2019, 11, 22, 19, 2, 0, 0, time.UTC)},
	{Text: "the comment https://github.com/cli/cli/issues/68#issuecomment-557635957", At: time.Date(2019, 12, 3, 20, 57, 49, 0, time.UTC)},
}

func TestIssueEdits_NamesEachEditedTextWithItsTime(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name      string
		recording []byte
		want      []hubissues.Edit
	}{
		{"Edited", issuerec.Edited, recordedEdits},
		{"Unedited", issuerec.Unedited, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			log := &captureLog{}
			server := newIssueServer(t, http.StatusOK, string(tt.recording), log)

			got, err := newRepo(t, server).IssueEdits(5)
			if err != nil {
				t.Fatalf("IssueEdits(5) error = %v; want nil", err)
			}

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("IssueEdits(5) = %+v; want %+v", got, tt.want)
			}
			captured := log.all()
			if len(captured) != 1 || captured[0].path != "/graphql" {
				t.Fatalf("requests = %+v; want one to /graphql", captured)
			}
			wantVariables := map[string]any{"owner": repoOwner, "name": repoName, "number": 5.0, "after": nil}
			if variables := captured[0].body["variables"]; !reflect.DeepEqual(variables, wantVariables) {
				t.Errorf("variables = %v; want %v", variables, wantVariables)
			}
		})
	}
}

// failingTransport fails every request with err, standing in for a transport that resolves no token.
type failingTransport struct{ err error }

// RoundTrip implements http.RoundTripper.
func (f failingTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, f.err }

func TestCalls_TokenNotResolvable(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	client := github.NewClient(&http.Client{Transport: failingTransport{err: githubclient.ErrTokenUnresolvable}})
	repo := hubissues.New(client, repoOwner, repoName)

	_, listErr := repo.ListOpenIssues()
	_, getErr := repo.GetIssue(1)
	_, commentsErr := repo.ListIssueComments(1)
	closeErr := repo.CommentAndClose(1, "c", true)
	_, readErr := repo.ReadIssue(1)
	_, editsErr := repo.IssueEdits(1)

	for name, err := range map[string]error{"IssueEdits": editsErr, "ListOpenIssues": listErr, "GetIssue": getErr, "ListIssueComments": commentsErr, "CommentAndClose": closeErr, "ReadIssue": readErr} {
		if !errors.Is(err, githubclient.ErrTokenUnresolvable) || !strings.Contains(err.Error(), "github token not resolvable") {
			t.Errorf("%s() error = %v; want the token-not-resolvable error", name, err)
		}
	}
}

// trustServer serves the token's login, issues by number with their authors, and each issue's comments.
// A login of "" answers the login read with a server error.
type trustServer struct {
	login string
	// authors maps an issue number to its author, then each comment's author, oldest first.
	authors map[int][]string
}

// handle answers r with the login, the issues or the comments its path asks for.
func (s trustServer) handle(w http.ResponseWriter, r *http.Request) {
	user := func(login string) map[string]any {
		if login == "" {
			return nil
		}
		return map[string]any{"login": login}
	}
	if r.URL.Path == "/user" {
		if s.login == "" {
			http.Error(w, `{"message":"boom"}`, http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(user(s.login))
		return
	}
	issueJSON := func(number int) map[string]any {
		authors := s.authors[number]
		return map[string]any{"number": number, "title": fmt.Sprintf("Issue %d", number), "state": "open", "user": user(authors[0]), "comments": len(authors) - 1}
	}
	rest := strings.TrimPrefix(r.URL.Path, issuesPath)
	if rest == "" {
		views := []map[string]any{}
		for number := 1; number <= len(s.authors); number++ {
			views = append(views, issueJSON(number))
		}
		_ = json.NewEncoder(w).Encode(views)
		return
	}
	numberText, isComments := strings.CutSuffix(strings.TrimPrefix(rest, "/"), "/comments")
	var number int
	_, _ = fmt.Sscan(numberText, &number)
	if !isComments {
		_ = json.NewEncoder(w).Encode(issueJSON(number))
		return
	}
	comments := []map[string]any{}
	for _, author := range s.authors[number][1:] {
		comments = append(comments, map[string]any{"body": "c", "user": user(author)})
	}
	_ = json.NewEncoder(w).Encode(comments)
}

func TestReadIssue_JudgesEveryAuthorAgainstTheTrustedLogins(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		login string
		// trusted are the logins trusted beside login.
		trusted       []string
		authors       []string
		wantUntrusted bool
		wantErr       bool
	}{
		{name: "AllByTheToken", login: "lym-bot", authors: []string{"lym-bot", "lym-bot"}},
		{name: "OutsiderComment", login: "lym-bot", authors: []string{"lym-bot", "lym-bot", "stranger"}, wantUntrusted: true},
		{name: "OutsiderAuthor", login: "lym-bot", authors: []string{"stranger"}, wantUntrusted: true},
		{name: "UnnamedCommentAuthor", login: "lym-bot", authors: []string{"lym-bot", ""}, wantUntrusted: true},
		{name: "TrustedAuthorInAnotherCase", login: "lym-bot", trusted: []string{"Work-Login"}, authors: []string{"work-login", "lym-bot", "work-login"}},
		{name: "OutsiderCommentOnATrustedIssue", login: "lym-bot", trusted: []string{"work-login"}, authors: []string{"work-login", "stranger"}, wantUntrusted: true},
		{name: "UnnamedAuthorBesideABlankTrustedLogin", login: "lym-bot", trusted: []string{""}, authors: []string{""}, wantUntrusted: true},
		{name: "LoginUnread", login: "", authors: []string{"lym-bot"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(trustServer{login: tt.login, authors: map[int][]string{1: tt.authors}}.handle))
			t.Cleanup(server.Close)

			got, err := newRepo(t, server, tt.trusted...).ReadIssue(1)

			if tt.wantErr {
				if err == nil {
					t.Fatalf("ReadIssue(1) = %+v; want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ReadIssue(1) error = %v; want nil", err)
			}
			if got.Untrusted != tt.wantUntrusted {
				t.Errorf("ReadIssue(1).Untrusted = %v; want %v", got.Untrusted, tt.wantUntrusted)
			}
			if len(got.Comments) != len(tt.authors)-1 || got.Issue.Author != tt.authors[0] {
				t.Errorf("ReadIssue(1) = %+v; want author %q and %d comments", got, tt.authors[0], len(tt.authors)-1)
			}
		})
	}
}

func TestReadOpenIssues_JudgesEachIssueApart(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(trustServer{login: "lym-bot", authors: map[int][]string{
		1: {"lym-bot", "lym-bot"},
		2: {"lym-bot", "stranger"},
	}}.handle))
	t.Cleanup(server.Close)

	got, err := newRepo(t, server).ReadOpenIssues()
	if err != nil {
		t.Fatalf("ReadOpenIssues() error = %v; want nil", err)
	}

	verdicts := map[int]bool{}
	for _, read := range got {
		verdicts[read.Issue.Number] = read.Untrusted
	}
	if want := map[int]bool{1: false, 2: true}; !reflect.DeepEqual(verdicts, want) {
		t.Errorf("ReadOpenIssues() verdicts = %v; want %v", verdicts, want)
	}
}
