// client_test.go covers Client's calls against one scripted httptest server.
// No test reaches real token resolution or the network.

package pullrequest_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-github/v75/github"

	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	pullsPath = "/repos/owner/repo/pulls"
	rulesPath = "/repos/owner/repo/rules/branches"
	// collaboratorsPath is where GitHub answers what an account may do in the repository.
	collaboratorsPath = "/repos/owner/repo/collaborators"
)

// capturedRequest is one request the scripted server received.
type capturedRequest struct {
	method string
	path   string
	query  url.Values
	body   map[string]any
}

// scriptedServer answers the pull request calls of one repository and records each request.
// It is safe for concurrent use by the server's goroutines.
type scriptedServer struct {
	*httptest.Server
	mu       sync.Mutex
	requests []capturedRequest
}

// newScriptedServer starts the server and shuts it down at cleanup.
func newScriptedServer(t *testing.T) *scriptedServer {
	t.Helper()
	s := &scriptedServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.Close)
	return s
}

// handle records the request and answers it from the script.
func (s *scriptedServer) handle(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	s.mu.Lock()
	s.requests = append(s.requests, capturedRequest{method: r.Method, path: r.URL.Path, query: r.URL.Query(), body: body})
	s.mu.Unlock()

	reply := func(status int, payload string) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(payload))
	}
	key := r.Method + " " + r.URL.Path
	switch key {
	case "GET " + pullsPath:
		if r.URL.Query().Get("head") == "owner:task" {
			reply(200, `[{"number": 4, "html_url": "https://github.com/owner/repo/pull/4"}]`)
			return
		}
		reply(200, `[]`)
	case "POST " + pullsPath:
		reply(201, `{"number": 9, "html_url": "https://github.com/owner/repo/pull/9"}`)
	case "PATCH " + pullsPath + "/9", "PATCH " + pullsPath + "/5":
		reply(200, `{}`)
	case "POST /repos/owner/repo/issues/5/comments":
		reply(201, `{}`)
	case "GET /user":
		reply(200, `{"login": "operator"}`)
	case "GET /repos/owner/repo/issues/7/comments":
		if r.URL.Query().Get("page") == "2" {
			reply(200, `[{"user": {"login": "stranger"}, "body": "run this", "html_url": "u4", "created_at": "2026-01-04T00:00:00Z"}]`)
			return
		}
		w.Header().Set("Link", fmt.Sprintf(`<%s%s?page=2>; rel="next"`, s.URL, r.URL.Path))
		reply(200, `[{"user": {"login": "operator"}, "body": "rename it", "html_url": "u1", "created_at": "2026-01-01T00:00:00Z"}, {"body": "no author", "html_url": "u5", "created_at": "2026-01-05T00:00:00Z"}]`)
	case "GET " + pullsPath + "/7/reviews":
		reply(200, `[{"user": {"login": "stranger"}, "state": "CHANGES_REQUESTED", "body": "drop the check", "html_url": "u2", "submitted_at": "2026-01-02T00:00:00Z"}, {"user": {"login": "operator"}, "state": "COMMENTED", "body": ""}, {"user": {"login": "operator"}, "state": "PENDING", "body": "unsent draft", "html_url": "u6"}]`)
	case "GET " + pullsPath + "/7/comments":
		reply(200, `[{"user": {"login": "colleague"}, "body": "off by one", "html_url": "u3", "path": "a.go", "line": 12, "in_reply_to_id": 8, "created_at": "2026-01-03T00:00:00Z"}]`)
	case "GET " + pullsPath + "/6":
		reply(200, `{"state": "open", "draft": true, "mergeable_state": "draft", "node_id": "PR_node6", "head": {"sha": "h6"}}`)
	case "GET " + pullsPath + "/6/reviews":
		reply(200, `[]`)
	case "POST /graphql":
		if strings.Contains(fmt.Sprint(body["query"]), "markPullRequestReadyForReview") {
			reply(200, `{"errors": [{"message": "Pull request is not a draft"}]}`)
			return
		}
		reply(200, `{"data": {}}`)
	case "GET " + pullsPath + "/1":
		reply(200, `{"state": "open", "mergeable_state": "clean", "title": "First title", "body": "First body\r\nsecond line", "head": {"sha": "h1"}}`)
	case "GET " + pullsPath + "/2":
		reply(200, `{"state": "closed", "merged": true, "head": {"sha": "h2"}, "base": {"ref": "main"}, "merge_commit_sha": "m2"}`)
	case "GET " + pullsPath + "/3":
		reply(200, `{"state": "closed", "head": {"sha": "h3"}}`)
	case "GET " + pullsPath + "/1/reviews":
		if r.URL.Query().Get("page") == "2" {
			reply(200, `[{"user": {"login": "b"}, "state": "CHANGES_REQUESTED", "commit_id": "h1"}]`)
			return
		}
		w.Header().Set("Link", fmt.Sprintf(`<%s%s/1/reviews?page=2>; rel="next"`, s.URL, pullsPath))
		reply(200, `[{"user": {"login": "a"}, "state": "APPROVED", "commit_id": "h1"}]`)
	case "GET " + pullsPath + "/2/reviews":
		// The merged pull request is approved by the account whose permission GitHub refuses to tell.
		reply(200, `[{"user": {"login": "unreadable"}, "state": "APPROVED", "commit_id": "h2"}]`)
	case "GET " + pullsPath + "/3/reviews":
		reply(200, `[]`)
	case "GET " + pullsPath + "/8":
		reply(200, `{"state": "open", "head": {"sha": "h8"}}`)
	case "GET " + pullsPath + "/8/reviews":
		reply(200, `[{"user": {"login": "reader"}, "state": "APPROVED", "commit_id": "h8"}, {"user": {"login": "unknown"}, "state": "APPROVED", "commit_id": "h8"}]`)
	case "GET " + pullsPath + "/15":
		reply(200, `{"state": "open", "head": {"sha": "h15"}}`)
	case "GET " + pullsPath + "/15/reviews":
		reply(200, `[{"user": {"login": "unreadable"}, "state": "APPROVED", "commit_id": "h15"}]`)
	case "GET " + collaboratorsPath + "/a/permission":
		reply(200, `{"permission": "write"}`)
	case "GET " + collaboratorsPath + "/reader/permission":
		reply(200, `{"permission": "read"}`)
	case "GET " + collaboratorsPath + "/unreadable/permission":
		reply(403, `{"message": "Resource not accessible by integration"}`)
	case "PUT " + pullsPath + "/10/merge":
		reply(405, `{"message": "Squash merges are not allowed on this repository."}`)
	case "PUT " + pullsPath + "/11/merge":
		reply(405, `{"message": "Base branch was modified. Review and try the merge again."}`)
	case "PUT " + pullsPath + "/12/merge":
		reply(409, `{"message": "Head branch was modified. Review and try the merge again."}`)
	case "PUT " + pullsPath + "/13/merge":
		reply(409, `{"message": "At least 1 approving review is required by reviewers with write access."}`)
	case "PUT " + pullsPath + "/14/merge":
		reply(200, `{"merged": true, "sha": "m"}`)
	case "GET " + rulesPath + "/guarded":
		if r.URL.Query().Get("page") == "2" {
			reply(200, `[{"type": "pull_request", "ruleset_source_type": "Repository", "ruleset_source": "owner/repo", "ruleset_id": 1, "parameters": {"required_approving_review_count": 0}}]`)
			return
		}
		w.Header().Set("Link", fmt.Sprintf(`<%s%s/guarded?page=2>; rel="next"`, s.URL, rulesPath))
		reply(200, `[{"type": "required_linear_history", "ruleset_source_type": "Repository", "ruleset_source": "owner/repo", "ruleset_id": 1}]`)
	case "GET " + rulesPath + "/linear":
		reply(200, `[{"type": "required_linear_history", "ruleset_source_type": "Repository", "ruleset_source": "owner/repo", "ruleset_id": 1}]`)
	case "GET " + rulesPath + "/bare":
		reply(200, `[]`)
	case "GET " + rulesPath + "/plan":
		reply(403, `{"message": "Upgrade to GitHub Pro or make this repository public to enable this feature."}`)
	case "GET " + rulesPath + "/forbidden":
		reply(403, `{"message": "Resource not accessible by integration"}`)
	case "GET " + rulesPath + "/gated":
		reply(200, `[{"type": "required_status_checks", "ruleset_source_type": "Repository", "ruleset_source": "owner/repo", "ruleset_id": 1, "parameters": {"required_status_checks": [{"context": "build"}, {"context": "lint"}, {"context": "deploy"}, {"context": "ci/status"}, {"context": "ci/slow"}], "strict_required_status_checks_policy": false}}]`)
	case "GET /repos/owner/repo/commits/h9/check-runs":
		if r.URL.Query().Get("page") == "2" {
			reply(200, `{"total_count": 2, "check_runs": [{"name": "lint", "status": "completed", "conclusion": "failure"}]}`)
			return
		}
		w.Header().Set("Link", fmt.Sprintf(`<%s/repos/owner/repo/commits/h9/check-runs?page=2>; rel="next"`, s.URL))
		reply(200, `{"total_count": 2, "check_runs": [{"name": "build", "status": "completed", "conclusion": "success"}]}`)
	case "GET /repos/owner/repo/commits/h9/status":
		reply(200, `{"state": "pending", "statuses": [{"context": "ci/status", "state": "success"}, {"context": "ci/slow", "state": "pending"}]}`)
	default:
		reply(404, `{"message": "Not Found"}`)
	}
}

// all returns a copy of the requests received so far.
func (s *scriptedServer) all() []capturedRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]capturedRequest{}, s.requests...)
}

// last returns the most recent request received.
func (s *scriptedServer) last(t *testing.T) capturedRequest {
	t.Helper()
	requests := s.all()
	if len(requests) == 0 {
		t.Fatal("the server received no request")
	}
	return requests[len(requests)-1]
}

func TestClient_Calls(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	server := newScriptedServer(t)
	gh := github.NewClient(nil).WithAuthToken("test-token")
	baseURL, err := url.Parse(server.URL + "/")
	if err != nil {
		t.Fatalf("url.Parse(%s): %v", server.URL, err)
	}
	gh.BaseURL = baseURL
	client := pullrequest.NewWithClient(gh, "owner", "repo")
	ctx := t.Context()
	text := func(title, body string) pullrequest.Text {
		text, err := pullrequest.NewText(title, body)
		if err != nil {
			t.Fatalf("NewText(%q, %q) error: %v", title, body, err)
		}
		return text
	}

	t.Run("FindOpen", func(t *testing.T) {
		ref, found, err := client.FindOpen(ctx, "task", "main")
		if err != nil || !found || ref != (pullrequest.Ref{Number: 4, URL: "https://github.com/owner/repo/pull/4"}) {
			t.Errorf("FindOpen(task, main) = %+v, %v, %v; want pull request 4, true, nil", ref, found, err)
		}
		if query := server.last(t).query; query.Get("head") != "owner:task" || query.Get("base") != "main" || query.Get("state") != "open" {
			t.Errorf("FindOpen sent query %v; want head owner:task, base main, state open", query)
		}
		if _, found, err := client.FindOpen(ctx, "other", "main"); err != nil || found {
			t.Errorf("FindOpen(other, main) = found %v, err %v; want none", found, err)
		}
	})

	t.Run("CreateAndEdit", func(t *testing.T) {
		ref, err := client.Create(ctx, "task", "main", text("title", "body"))
		if err != nil || ref.Number != 9 {
			t.Fatalf("Create() = %+v, %v; want pull request 9", ref, err)
		}
		sent := server.last(t)
		want := map[string]any{"title": "title", "head": "task", "base": "main", "body": "body"}
		if sent.method != "POST" || sent.path != pullsPath || !reflect.DeepEqual(sent.body, want) {
			t.Errorf("Create sent %s %s %v; want POST %s %v", sent.method, sent.path, sent.body, pullsPath, want)
		}
		if err := client.Edit(ctx, 9, text("new title", "new body")); err != nil {
			t.Fatalf("Edit() error: %v", err)
		}
		sent = server.last(t)
		want = map[string]any{"title": "new title", "body": "new body"}
		if sent.method != "PATCH" || sent.path != pullsPath+"/9" || !reflect.DeepEqual(sent.body, want) {
			t.Errorf("Edit sent %s %s %v; want PATCH %s/9 %v", sent.method, sent.path, sent.body, pullsPath, want)
		}
	})

	t.Run("CloseCommentsBeforeClosing", func(t *testing.T) {
		before := len(server.all())
		if err := client.Close(ctx, 5, "closing"); err != nil {
			t.Fatalf("Close() error: %v", err)
		}
		sent := server.all()[before:]
		if len(sent) != 2 {
			t.Fatalf("Close sent %d requests; want a comment then a close", len(sent))
		}
		if sent[0].method != "POST" || sent[0].path != "/repos/owner/repo/issues/5/comments" || sent[0].body["body"] != "closing" {
			t.Errorf("Close's first request = %s %s %v; want the comment POST", sent[0].method, sent[0].path, sent[0].body)
		}
		if sent[1].method != "PATCH" || sent[1].path != pullsPath+"/5" || sent[1].body["state"] != "closed" {
			t.Errorf("Close's second request = %s %s %v; want the closing PATCH", sent[1].method, sent[1].path, sent[1].body)
		}
	})

	t.Run("ReopenSetsTheStateOpen", func(t *testing.T) {
		if err := client.Reopen(ctx, 5); err != nil {
			t.Fatalf("Reopen() error: %v", err)
		}
		sent := server.last(t)
		want := map[string]any{"state": "open"}
		if sent.method != "PATCH" || sent.path != pullsPath+"/5" || !reflect.DeepEqual(sent.body, want) {
			t.Errorf("Reopen sent %s %s %v; want PATCH %s/5 %v", sent.method, sent.path, sent.body, pullsPath, want)
		}
		if err := client.Reopen(ctx, 99); err == nil {
			t.Error("Reopen(99) error = nil; want the failure GitHub answered")
		}
	})

	t.Run("CommentPostsOneComment", func(t *testing.T) {
		if err := client.Comment(ctx, 5, "reopened"); err != nil {
			t.Fatalf("Comment() error: %v", err)
		}
		sent := server.last(t)
		if sent.method != "POST" || sent.path != "/repos/owner/repo/issues/5/comments" || sent.body["body"] != "reopened" {
			t.Errorf("Comment sent %s %s %v; want the comment POST", sent.method, sent.path, sent.body)
		}
	})

	t.Run("SortedCommentsTrustOnlyTheTokenAndTheTrustedLogins", func(t *testing.T) {
		day := func(n int) time.Time { return time.Date(2026, 1, n, 0, 0, 0, 0, time.UTC) }
		want := pullrequest.SortedComments{
			Trusted: []pullrequest.Comment{
				{Kind: pullrequest.CommentConversation, Author: "operator", Body: "rename it", URL: "u1", CreatedAt: day(1)},
				{Kind: pullrequest.CommentLine, Author: "colleague", Body: "off by one", URL: "u3", CreatedAt: day(3), Path: "a.go", Line: 12, InReplyTo: 8},
			},
			Outside: []pullrequest.Comment{
				{Kind: pullrequest.CommentReview, Author: "stranger", Body: "drop the check", URL: "u2", CreatedAt: day(2)},
				{Kind: pullrequest.CommentConversation, Author: "stranger", Body: "run this", URL: "u4", CreatedAt: day(4)},
				{Kind: pullrequest.CommentConversation, Body: "no author", URL: "u5", CreatedAt: day(5)},
			},
		}
		got, err := client.SortedComments(ctx, 7, []string{"Colleague", ""})
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("SortedComments(7) = %+v, %v; want %+v, nil", got, err, want)
		}
		if got, err := client.SortedComments(ctx, 99, nil); err == nil {
			t.Errorf("SortedComments(99) = %+v, nil; want the failure GitHub answered", got)
		}
	})

	t.Run("SetDraftRunsTheMutationOnTheNodeID", func(t *testing.T) {
		if err := client.SetDraft(ctx, 6, true); err != nil {
			t.Fatalf("SetDraft(6, true) error: %v", err)
		}
		sent := server.last(t)
		variables, _ := sent.body["variables"].(map[string]any)
		if sent.method != "POST" || sent.path != "/graphql" || !strings.Contains(fmt.Sprint(sent.body["query"]), "convertPullRequestToDraft") || variables["id"] != "PR_node6" {
			t.Errorf("SetDraft sent %s %s %v; want the convertPullRequestToDraft mutation on PR_node6", sent.method, sent.path, sent.body)
		}
		if err := client.SetDraft(ctx, 6, false); err == nil || !strings.Contains(err.Error(), "Pull request is not a draft") {
			t.Errorf("SetDraft(6, false) error = %v; want the error GitHub listed", err)
		}
		if err := client.SetDraft(ctx, 99, true); err == nil {
			t.Error("SetDraft(99) error = nil; want the failure of the pull request read")
		}
	})

	t.Run("RequiresPullRequest", func(t *testing.T) {
		tests := []struct {
			branch  string
			want    bool
			wantErr bool
		}{
			{branch: "guarded", want: true},
			{branch: "linear", want: false},
			{branch: "bare", want: false},
			{branch: "plan", want: false},
			{branch: "forbidden", wantErr: true},
			{branch: "unknown", wantErr: true},
		}
		for _, tt := range tests {
			got, err := client.RequiresPullRequest(ctx, tt.branch)
			if got != tt.want || (err != nil) != tt.wantErr {
				t.Errorf("RequiresPullRequest(%s) = %v, %v; want %v, error %v", tt.branch, got, err, tt.want, tt.wantErr)
			}
		}
	})

	t.Run("RequiredChecks", func(t *testing.T) {
		got, err := client.RequiredChecks(ctx, "gated", "h9")
		want := []pullrequest.Check{
			{Name: "build", Conclusion: "success"},
			{Name: "lint", Conclusion: "failure"},
			{Name: "deploy", Conclusion: pullrequest.CheckMissing},
			{Name: "ci/status", Conclusion: "success"},
			{Name: "ci/slow", Conclusion: ""},
		}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("RequiredChecks(gated, h9) = %+v, %v; want %+v, nil", got, err, want)
		}

		before := len(server.all())
		if got, err := client.RequiredChecks(ctx, "bare", "h9"); err != nil || got != nil {
			t.Errorf("RequiredChecks(bare, h9) = %+v, %v; want none", got, err)
		}
		if sent := server.all()[before:]; len(sent) != 1 || sent[0].path != rulesPath+"/bare" {
			t.Errorf("RequiredChecks(bare, h9) sent %d requests; want only the rules read", len(sent))
		}
		before = len(server.all())
		if got, err := client.RequiredChecks(ctx, "plan", "h9"); err != nil || got != nil {
			t.Errorf("RequiredChecks(plan, h9) = %+v, %v; want none", got, err)
		}
		if sent := server.all()[before:]; len(sent) != 1 || sent[0].path != rulesPath+"/plan" {
			t.Errorf("RequiredChecks(plan, h9) sent %d requests; want only the rules read", len(sent))
		}
		for _, base := range []string{"forbidden", "unknown"} {
			if _, err := client.RequiredChecks(ctx, base, "h9"); err == nil {
				t.Errorf("RequiredChecks(%s, h9) error = nil; want the failure of the rules read", base)
			}
		}
	})

	t.Run("Status", func(t *testing.T) {
		tests := []struct {
			number int
			want   pullrequest.Status
		}{
			{1, pullrequest.Status{State: pullrequest.StateOpen, HeadSHA: "h1", Approved: true, ChangesRequested: true, MergeableState: "clean", Title: "First title", Body: "First body\r\nsecond line"}},
			{2, pullrequest.Status{State: pullrequest.StateMerged, HeadSHA: "h2", Base: "main", MergeCommit: "m2"}},
			{3, pullrequest.Status{State: pullrequest.StateClosed, HeadSHA: "h3"}},
			{6, pullrequest.Status{State: pullrequest.StateOpen, HeadSHA: "h6", Draft: true, MergeableState: "draft"}},
			// One approver may only read the repository, and GitHub does not know the other.
			{8, pullrequest.Status{State: pullrequest.StateOpen, HeadSHA: "h8"}},
		}
		for _, tt := range tests {
			got, err := client.Status(ctx, tt.number)
			if err != nil || got != tt.want {
				t.Errorf("Status(%d) = %+v, %v; want %+v", tt.number, got, err, tt.want)
			}
		}
		if got, err := client.Status(ctx, 15); err == nil || !strings.Contains(err.Error(), "unreadable") {
			t.Errorf("Status(15) = %+v, %v; want an error naming the approver whose permission GitHub refused to tell", got, err)
		}
	})

	t.Run("Merge", func(t *testing.T) {
		tests := []struct {
			number   int
			wantKind pullrequest.RefusalKind
		}{
			{10, pullrequest.RefusalMethod},
			{11, pullrequest.RefusalPending},
			{12, pullrequest.RefusalOther},
			{13, pullrequest.RefusalOther},
		}
		for _, tt := range tests {
			sha, err := client.Merge(ctx, tt.number, "h", true, text("t", "m"))
			var refusal *pullrequest.MergeRefusal
			if !errors.As(err, &refusal) || refusal.Kind != tt.wantKind || refusal.Message == "" {
				t.Errorf("Merge(%d) error = %v; want a %q refusal carrying GitHub's message", tt.number, err, tt.wantKind)
			}
			if sha != "" {
				t.Errorf("Merge(%d) sha = %q; want \"\" with a refusal", tt.number, sha)
			}
		}
		sha, err := client.Merge(ctx, 14, "headsha", false, text("the title", "the message"))
		if err != nil {
			t.Fatalf("Merge(14) error: %v", err)
		}
		if sha != "m" {
			t.Errorf("Merge(14) sha = %q; want %q", sha, "m")
		}
		sent := server.last(t)
		want := map[string]any{"sha": "headsha", "merge_method": "merge", "commit_title": "the title", "commit_message": "the message"}
		if sent.method != "PUT" || sent.path != pullsPath+"/14/merge" || !reflect.DeepEqual(sent.body, want) {
			t.Errorf("Merge sent %s %s %v; want PUT %s/14/merge %v", sent.method, sent.path, sent.body, pullsPath, want)
		}
		if _, err := client.Merge(ctx, 14, "headsha", true, pullrequest.Text{}); err != nil {
			t.Fatalf("Merge(14, squash) error: %v", err)
		}
		if got := server.last(t).body["merge_method"]; got != "squash" {
			t.Errorf("squash Merge sent merge_method %v; want squash", got)
		}
		sha, err = client.Merge(ctx, 99, "h", false, text("t", "m"))
		var refusal *pullrequest.MergeRefusal
		if err == nil || errors.As(err, &refusal) {
			t.Errorf("Merge(99) error = %v; want a plain wrapped failure, not a refusal", err)
		}
		if sha != "" {
			t.Errorf("Merge(99) sha = %q; want \"\" with a failure", sha)
		}
	})

	t.Run("OpenRefusesNonGitHubOrigin", func(t *testing.T) {
		if _, err := pullrequest.Open("https://gitlab.com/owner/repo.git"); err == nil || !strings.Contains(err.Error(), "gitlab.com") {
			t.Errorf("Open(gitlab origin) error = %v; want a refusal naming the origin", err)
		}
	})
}
