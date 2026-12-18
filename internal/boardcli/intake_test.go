// intake_test.go covers the intake handlers against an httptest server standing in for the hub's repository.
// The server is reached through a hubissues.Repo, and the Board runs over a temp dir with SkipGit.
// No test reaches real token resolution or the network, and every refusal asserts that board.json is unchanged.

package boardcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-github/v75/github"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/hubissues"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const fakeIssuesPath = "/repos/owner/hub-repo/issues"

// fakeLogin is the login of the account the fake inbox's token belongs to.
// It is the author of every issue and comment by default.
const fakeLogin = "lym-bot"

// fakeIssue is one issue the fake inbox serves.
type fakeIssue struct {
	number      int
	state       string
	stateReason string
	pullRequest bool
	labels      []string
	// author is the login of the account that opened the issue; empty is fakeLogin.
	author string
	// body is the issue body; nil serves "Body <number>.".
	body *string
	// thread holds the issue's comments, oldest first; each is dated 2026-01-02 plus its index in days.
	thread []string
	// threadAuthors holds the author of each comment of thread by index; a missing or empty one is fakeLogin.
	threadAuthors []string
	// failThread makes the comments endpoint answer with a server error.
	failThread bool
}

// fakeInbox is a fake GitHub hub repository that records every mutation it receives.
type fakeInbox struct {
	// repo reaches the fake through a fixed-token client.
	repo      *hubissues.Repo
	issues    []fakeIssue
	failClose bool
	// failList makes the list endpoint answer with a server error.
	failList bool
	comments []string
	closes   []string
	// perIssueGets records every GET naming one issue, so a test sees whether a handler made a per-issue call.
	perIssueGets []string
	server       *httptest.Server
}

// mutations returns every comment and close the inbox received.
func (f *fakeInbox) mutations() []string {
	return append(append([]string{}, f.comments...), f.closes...)
}

func (f *fakeInbox) find(number int) (fakeIssue, bool) {
	for _, issue := range f.issues {
		if issue.number == number {
			return issue, true
		}
	}
	return fakeIssue{}, false
}

func (f *fakeInbox) issueJSON(issue fakeIssue) map[string]any {
	labels := []map[string]string{}
	for _, name := range issue.labels {
		labels = append(labels, map[string]string{"name": name})
	}
	body := fmt.Sprintf("Body %d.", issue.number)
	if issue.body != nil {
		body = *issue.body
	}
	author := fakeLogin
	if issue.author != "" {
		author = issue.author
	}
	view := map[string]any{
		"number":       issue.number,
		"title":        fmt.Sprintf("Issue %d", issue.number),
		"body":         body,
		"html_url":     fmt.Sprintf("https://example.test/issues/%d", issue.number),
		"state":        issue.state,
		"state_reason": issue.stateReason,
		"labels":       labels,
		"comments":     len(issue.thread),
		"created_at":   "2026-01-02T03:04:05Z",
		"user":         map[string]string{"login": author},
	}
	if issue.pullRequest {
		view["pull_request"] = map[string]any{"url": "https://example.test/pr"}
	}
	return view
}

func (f *fakeInbox) handle(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/user" {
		_ = json.NewEncoder(w).Encode(map[string]string{"login": fakeLogin})
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, fakeIssuesPath)
	switch {
	case rest == "" && r.Method == http.MethodGet:
		f.list(w, r)
	case strings.HasSuffix(rest, "/comments") && r.Method == http.MethodPost:
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.comments = append(f.comments, strings.TrimSuffix(strings.TrimPrefix(rest, "/"), "/comments")+": "+body["body"])
		_ = json.NewEncoder(w).Encode(map[string]any{"id": 1})
	case strings.HasSuffix(rest, "/comments") && r.Method == http.MethodGet:
		f.perIssueGets = append(f.perIssueGets, rest)
		f.serveComments(w, r, strings.TrimSuffix(strings.TrimPrefix(rest, "/"), "/comments"))
	case r.Method == http.MethodPatch:
		if f.failClose {
			http.Error(w, `{"message":"boom"}`, http.StatusInternalServerError)
			return
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.closes = append(f.closes, strings.TrimPrefix(rest, "/")+": "+body["state_reason"])
		_ = json.NewEncoder(w).Encode(map[string]any{"number": 1})
	case r.Method == http.MethodGet:
		f.perIssueGets = append(f.perIssueGets, rest)
		number, _ := strconv.Atoi(strings.TrimPrefix(rest, "/"))
		issue, ok := f.find(number)
		if !ok {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(f.issueJSON(issue))
	default:
		http.NotFound(w, r)
	}
}

// serveComments serves the comments of issue number in pages of two, or fails if its failThread is set.
func (f *fakeInbox) serveComments(w http.ResponseWriter, r *http.Request, number string) {
	n, _ := strconv.Atoi(number)
	issue, _ := f.find(n)
	if issue.failThread {
		http.Error(w, `{"message":"boom"}`, http.StatusInternalServerError)
		return
	}
	page := 1
	if p := r.URL.Query().Get("page"); p != "" {
		page, _ = strconv.Atoi(p)
	}
	const perPage = 2
	start := min((page-1)*perPage, len(issue.thread))
	end := min(start+perPage, len(issue.thread))
	if end < len(issue.thread) {
		w.Header().Set("Link", fmt.Sprintf(`<%s%s/%d/comments?page=%d>; rel="next"`, f.server.URL, fakeIssuesPath, n, page+1))
	}
	views := []map[string]any{}
	for i := start; i < end; i++ {
		author := fakeLogin
		if i < len(issue.threadAuthors) && issue.threadAuthors[i] != "" {
			author = issue.threadAuthors[i]
		}
		views = append(views, map[string]any{
			"body":       issue.thread[i],
			"created_at": fmt.Sprintf("2026-01-%02dT12:00:00Z", 2+i),
			"user":       map[string]string{"login": author},
		})
	}
	_ = json.NewEncoder(w).Encode(views)
}

// list serves the open issues in pages of two.
func (f *fakeInbox) list(w http.ResponseWriter, r *http.Request) {
	if f.failList {
		http.Error(w, `{"message":"boom"}`, http.StatusInternalServerError)
		return
	}
	var open []fakeIssue
	for _, issue := range f.issues {
		if issue.state == "open" {
			open = append(open, issue)
		}
	}
	page := 1
	if p := r.URL.Query().Get("page"); p != "" {
		page, _ = strconv.Atoi(p)
	}
	const perPage = 2
	start := min((page-1)*perPage, len(open))
	end := min(start+perPage, len(open))
	if end < len(open) {
		w.Header().Set("Link", fmt.Sprintf(`<%s%s?page=%d>; rel="next"`, f.server.URL, fakeIssuesPath, page+1))
	}
	views := []map[string]any{}
	for _, issue := range open[start:end] {
		views = append(views, f.issueJSON(issue))
	}
	_ = json.NewEncoder(w).Encode(views)
}

// newFakeInbox starts the fake hub repository and opens a hubissues.Repo on it.
func newFakeInbox(t *testing.T, issues ...fakeIssue) *fakeInbox {
	t.Helper()
	inbox := &fakeInbox{issues: issues}
	inbox.server = httptest.NewServer(http.HandlerFunc(inbox.handle))
	t.Cleanup(inbox.server.Close)

	client := github.NewClient(nil).WithAuthToken("test-token")
	parsed, err := url.Parse(inbox.server.URL + "/")
	if err != nil {
		t.Fatalf("url.Parse: %v", err)
	}
	client.BaseURL = parsed
	inbox.repo = hubissues.New(client, "owner", "hub-repo")
	return inbox
}

// newIntakeBoard returns a Board over a temp dir with a configured vocabulary and its board.json path.
func newIntakeBoard(t *testing.T) (*boardengine.Board, string) {
	t.Helper()
	dir := t.TempDir()
	cfg := boardengine.Config{
		Path: dir, Readme: "Home.md", DesignPrefix: "proposal-",
		Types: []boardengine.Label{{Name: "bug"}, {Name: "enhancement"}}, Labels: []boardengine.Label{{Name: "undecided"}}, SkipGit: true,
	}
	return boardengine.New(cfg), filepath.Join(dir, "board.json")
}

// readBoard returns board.json's content, or "" when it does not exist yet.
func readBoard(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatalf("read board.json: %v", err)
	}
	return string(raw)
}

// decodeEnvelope decodes one handler output into a map.
func decodeEnvelope(t *testing.T, out *bytes.Buffer) map[string]any {
	t.Helper()
	var envelope map[string]any
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatalf("parse output %q: %v", out.String(), err)
	}
	return envelope
}

// runHandler runs fn with a fresh buffer and returns the exit code and the decoded envelope.
func runHandler(t *testing.T, fn func(out *bytes.Buffer) int) (int, map[string]any) {
	t.Helper()
	var out bytes.Buffer
	code := fn(&out)
	return code, decodeEnvelope(t, &out)
}

func TestIntakeList_ExcludesPullRequestsRecordedAndClosedAcrossPages(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	fullInbox := []fakeIssue{
		{number: 1, state: "open", thread: threadWithPointer},
		{number: 2, state: "open", pullRequest: true},
		{number: 3, state: "closed"},
		{number: 4, state: "open"},
		{number: 5, state: "open"},
		{number: 6, state: "open", labels: []string{"bug"}},
	}
	emptyInbox := []fakeIssue{
		{number: 2, state: "open", pullRequest: true},
		{number: 3, state: "closed"},
		{number: 4, state: "open"},
	}
	failedThreadInbox := []fakeIssue{{number: 1, state: "open", thread: []string{"one"}, failThread: true}}
	tests := []struct {
		name         string
		issues       []fakeIssue
		failList     bool
		corruptBoard bool
		// repoErr is the error opening the hub repository returns, nil when it opens.
		repoErr  error
		args     []string
		wantCode int
		// wantNumbers is the expected issue numbers when the run succeeds.
		wantNumbers string
		// wantFull is whether the issue objects carry the full view.
		wantFull bool
		// wantErr is a substring the error message must contain, empty when the row does not check it.
		wantErr string
	}{
		{"Compact", fullInbox, false, false, nil, []string{"list"}, 0, "[1 5 6]", false, ""},
		{"Full", fullInbox, false, false, nil, []string{"list", "--full"}, 0, "[1 5 6]", true, ""},
		{"EmptyCompact", emptyInbox, false, false, nil, []string{"list"}, 0, "[]", false, ""},
		{"EmptyFull", emptyInbox, false, false, nil, []string{"list", "--full"}, 0, "[]", true, ""},
		{"ListFailure", fullInbox, true, false, nil, []string{"list"}, 1, "", false, ""},
		{"CommentListFailure", failedThreadInbox, false, false, nil, []string{"list", "--full"}, 1, "", true, "issue #1: github issue comment list failed"},
		{"BoardLoadFailure", fullInbox, false, true, nil, []string{"list"}, 1, "", false, ""},
		{"RepositoryUnresolved", fullInbox, false, false, errors.New("no hub repository"), []string{"list"}, 1, "", false, ""},
		{"RepositoryUnresolvedImport", fullInbox, false, false, errors.New("no hub repository"), []string{"import", `{"issue":1,"slug":"x"}`}, 1, "", false, ""},
		{"RepositoryUnresolvedClose", fullInbox, false, false, errors.New("no hub repository"), []string{"close", `{"issue":1,"reason":"Noise."}`}, 1, "", false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			inbox := newFakeInbox(t, tt.issues...)
			inbox.failList = tt.failList
			b, path := newIntakeBoard(t)
			if _, err := b.UpsertTask(map[string]any{"slug": "kept", "labels": []string{"bug"}, "issues": []int{4}}); err != nil {
				t.Fatalf("seed: %v", err)
			}
			if tt.corruptBoard {
				if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
					t.Fatalf("corrupt board.json: %v", err)
				}
			}
			boardBefore := readBoard(t, path)

			cmd := intakeCommand(func() *boardengine.Board { return b }, func() (*hubissues.Repo, error) {
				if tt.repoErr != nil {
					return nil, tt.repoErr
				}
				return inbox.repo, nil
			}, func() (intakeGeometry, error) { return intakeGeometry{}, errors.New("no prime in this test") })
			var out bytes.Buffer
			cmd.SetArgs(tt.args)
			cmd.SetOut(&out)
			code := clihelp.RunRootCtx(context.Background(), cmd, &out)
			envelope := decodeEnvelope(t, &out)
			if code != tt.wantCode {
				t.Fatalf("exit %d, want %d: %v", code, tt.wantCode, envelope)
			}
			// Only the full view fetches comments, and only of issue 1, the one issue that has some.
			fetchesComments := tt.wantFull && len(tt.issues[0].thread) > 0
			for _, get := range inbox.perIssueGets {
				if !fetchesComments || get != "/1/comments" {
					t.Errorf("per-issue requests = %v, want only /1/comments and only in the full view", inbox.perIssueGets)
					break
				}
			}
			if fetchesComments && len(inbox.perIssueGets) == 0 {
				t.Error("per-issue requests = [], want issue 1's comments fetched")
			}
			if tt.wantCode != 0 {
				if envelope["ok"] != false {
					t.Errorf("ok = %v, want false", envelope["ok"])
				}
				if msg, _ := envelope["error"].(string); msg == "" {
					t.Errorf("error = %v, want a message", envelope["error"])
				} else if !strings.Contains(msg, tt.wantErr) {
					t.Errorf("error = %q, want it to contain %q", msg, tt.wantErr)
				}
				if _, present := envelope["issues"]; present {
					t.Errorf("issues = %v, want no issues key", envelope["issues"])
				}
				if tt.repoErr != nil {
					if got := inbox.mutations(); len(got) != 0 {
						t.Errorf("GitHub mutations = %v, want none", got)
					}
					if readBoard(t, path) != boardBefore {
						t.Error("board.json changed on an unresolved repository")
					}
				}
				return
			}

			issues, ok := envelope["issues"].([]any)
			if !ok {
				t.Fatalf("issues = %v, want a JSON array", envelope["issues"])
			}
			numbers := []float64{}
			for _, v := range issues {
				numbers = append(numbers, v.(map[string]any)["number"].(float64))
			}
			if fmt.Sprint(numbers) != tt.wantNumbers {
				t.Fatalf("issues = %v, want %s", numbers, tt.wantNumbers)
			}
			if len(issues) == 0 {
				return
			}
			first := issues[0].(map[string]any)
			if !tt.wantFull {
				if len(first) != 2 || first["number"] != 1.0 || first["title"] != "Issue 1" {
					t.Errorf("first issue = %v, want exactly number 1 and title Issue 1", first)
				}
				return
			}
			if first["title"] != "Issue 1" || first["body"] != "Body 1." || first["url"] != "https://example.test/issues/1" || first["created_at"] != "2026-01-02T03:04:05Z" {
				t.Errorf("first issue = %v, want its fields carried over", first)
			}
			wantComments := "[map[body:First comment. created_at:2026-01-02T12:00:00Z] " +
				"map[body:" + quotedPointerComment + " created_at:2026-01-04T12:00:00Z]]"
			if got := fmt.Sprint(first["comments"]); got != wantComments {
				t.Errorf("issue 1 comments = %s, want %s", got, wantComments)
			}
			if got := fmt.Sprint(issues[1].(map[string]any)["comments"]); got != "[]" {
				t.Errorf("issue 5 comments = %s, want []", got)
			}
			if fmt.Sprint(issues[2].(map[string]any)["labels"]) != "[bug]" {
				t.Errorf("issue 6 labels = %v, want [bug]", issues[2].(map[string]any)["labels"])
			}
		})
	}
}

// quotedPointerComment quotes the import pointer sentence inside other text; the import keeps it.
const quotedPointerComment = "Earlier it said: Imported into the board as `old`. Please re-check."

// threadWithPointer is three comments across two fake pages: the middle one is a whole-body import pointer, which is dropped.
var threadWithPointer = []string{"First comment.", " Imported into the board as `old-slug`.\n", quotedPointerComment}

func TestIntakeImport_NewNoteCommentsAndCloses(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	inbox := newFakeInbox(t, fakeIssue{number: 7, state: "open", labels: []string{"bug", "stray"}, thread: threadWithPointer})
	b, path := newIntakeBoard(t)

	code, envelope := runHandler(t, func(out *bytes.Buffer) int {
		return intakeImport(out, b, inbox.repo, `{"issue":7,"slug":"from-inbox"}`, intakeCaller{})
	})
	if code != 0 {
		t.Fatalf("exit %d: %v", code, envelope)
	}
	if envelope["slug"] != "from-inbox" || envelope["issue"] != 7.0 || fmt.Sprint(envelope["labels"]) != "[bug]" || fmt.Sprint(envelope["dropped"]) != "[stray]" {
		t.Errorf("envelope = %v, want slug from-inbox, issue 7, labels [bug], dropped [stray]", envelope)
	}
	for _, key := range []string{"entry", "body"} {
		if _, present := envelope[key]; present {
			t.Errorf("envelope carries %q, want it left out", key)
		}
	}
	entry, found, err := b.GetTask("from-inbox")
	if err != nil || !found {
		t.Fatalf("GetTask: found %v, err %v", found, err)
	}
	if entry.Kind != "note" {
		t.Errorf("kind = %q, want note", entry.Kind)
	}
	wantBody := "Imported from [issue #7](https://example.test/issues/7).\n\nBody 7." +
		"\n\n## Issue comment, 2026-01-02\n\nFirst comment." +
		"\n\n## Issue comment, 2026-01-04\n\n" + quotedPointerComment
	if entry.Body != wantBody {
		t.Errorf("body = %q, want %q", entry.Body, wantBody)
	}
	if got := fmt.Sprint(inbox.comments); got != "[7: Imported into the board as `from-inbox`.]" {
		t.Errorf("comments = %v", inbox.comments)
	}
	if got := fmt.Sprint(inbox.closes); got != "[7: completed]" {
		t.Errorf("closes = %v, want completed", inbox.closes)
	}
	if readBoard(t, path) == "" {
		t.Error("board.json not written")
	}
}

// TestIntakeImport_FlagsEvidenceGaps asserts that import output names a blank issue body.
// It also asserts that import output names the local paths an issue names.
// Each key is left out when its gap is absent.
func TestIntakeImport_FlagsEvidenceGaps(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name           string
		body           string
		wantEmptyBody  any
		wantLocalPaths string
	}{
		{"blank body", "", true, "<nil>"},
		{"local paths", "Compare `.lym/shuttle/abc/startup-capture.txt`.", nil, "[.lym/shuttle/abc/startup-capture.txt]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			inbox := newFakeInbox(t, fakeIssue{number: 7, state: "open", labels: []string{"bug"}, body: new(tt.body)})
			b, _ := newIntakeBoard(t)

			code, envelope := runHandler(t, func(out *bytes.Buffer) int {
				return intakeImport(out, b, inbox.repo, `{"issue":7,"slug":"gap"}`, intakeCaller{})
			})
			if code != 0 {
				t.Fatalf("exit %d: %v", code, envelope)
			}
			if envelope["empty_body"] != tt.wantEmptyBody {
				t.Errorf("empty_body = %v, want %v", envelope["empty_body"], tt.wantEmptyBody)
			}
			if got := fmt.Sprint(envelope["local_paths"]); got != tt.wantLocalPaths {
				t.Errorf("local_paths = %s, want %s", got, tt.wantLocalPaths)
			}
		})
	}
}

func TestIntakeImport_FoldIntoEntry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	inbox := newFakeInbox(t, fakeIssue{number: 8, state: "open", labels: []string{"undecided"}, thread: threadWithPointer})
	b, _ := newIntakeBoard(t)
	if _, err := b.UpsertTask(map[string]any{"slug": "target", "labels": []string{"bug"}}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	code, envelope := runHandler(t, func(out *bytes.Buffer) int {
		return intakeImport(out, b, inbox.repo, `{"issue":8,"into":"target"}`, intakeCaller{})
	})
	if code != 0 {
		t.Fatalf("exit %d: %v", code, envelope)
	}
	if envelope["slug"] != "target" || envelope["issue"] != 8.0 || fmt.Sprint(envelope["labels"]) != "[bug undecided]" || fmt.Sprint(envelope["dropped"]) != "[]" {
		t.Errorf("envelope = %v, want slug target, issue 8, labels [bug undecided], dropped []", envelope)
	}
	if _, present := envelope["entry"]; present {
		t.Errorf("envelope carries entry, want it left out")
	}
	entry, found, err := b.GetTask("target")
	if err != nil || !found {
		t.Fatalf("GetTask: found %v, err %v", found, err)
	}
	if fmt.Sprint(entry.Issues) != "[8]" || !strings.Contains(entry.Body, "## From issue #8") {
		t.Errorf("entry = %+v, want the issue folded in", entry)
	}
	wantTail := "\n\n### Issue comment, 2026-01-02\n\nFirst comment." +
		"\n\n### Issue comment, 2026-01-04\n\n" + quotedPointerComment
	if !strings.HasSuffix(entry.Body, wantTail) {
		t.Errorf("body = %q, want it to end with %q", entry.Body, wantTail)
	}
	if got := fmt.Sprint(inbox.comments); got != "[8: Imported into the board as `target`.]" {
		t.Errorf("comments = %v", inbox.comments)
	}
	if len(inbox.closes) != 1 {
		t.Errorf("closes = %v, want one close", inbox.closes)
	}
}

func TestIntakeImport_RecordedIssueIsNoOp(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	inbox := newFakeInbox(t, fakeIssue{number: 9, state: "open"})
	b, path := newIntakeBoard(t)
	if _, err := b.UpsertTask(map[string]any{"slug": "has-it", "labels": []string{"bug"}, "issues": []int{9}}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	before := readBoard(t, path)

	code, envelope := runHandler(t, func(out *bytes.Buffer) int {
		return intakeImport(out, b, inbox.repo, `{"issue":9,"slug":"again"}`, intakeCaller{})
	})
	if code != 0 {
		t.Fatalf("exit %d: %v", code, envelope)
	}
	if fmt.Sprint(envelope["recorded"]) != "[has-it]" {
		t.Errorf("recorded = %v, want [has-it]", envelope["recorded"])
	}
	if got := inbox.mutations(); len(got) != 0 {
		t.Errorf("GitHub mutations = %v, want none", got)
	}
	if readBoard(t, path) != before {
		t.Error("board.json changed on a no-op import")
	}
}

func TestIntakeImport_RefusedBeforeAnyWrite(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	cases := []struct {
		name    string
		issue   fakeIssue
		payload string
		want    string
	}{
		{"no usable type label", fakeIssue{number: 10, state: "open", labels: []string{"undecided"}}, `{"issue":10,"slug":"x"}`, "no type label"},
		{"taken slug", fakeIssue{number: 11, state: "open", labels: []string{"bug"}}, `{"issue":11,"slug":"taken"}`, "already exists"},
		{"missing into target", fakeIssue{number: 12, state: "open"}, `{"issue":12,"into":"ghost"}`, "no entry"},
		{"neither slug nor into", fakeIssue{number: 13, state: "open"}, `{"issue":13}`, "neither slug nor into"},
		{"unknown key", fakeIssue{number: 14, state: "open"}, `{"issue":14,"slug":"x","slugg":"y"}`, "unknown field"},
		{"pull request", fakeIssue{number: 15, state: "open", pullRequest: true}, `{"issue":15,"slug":"x"}`, "pull request"},
		{"comment fetch fails", fakeIssue{number: 18, state: "open", labels: []string{"bug"}, failThread: true}, `{"issue":18,"slug":"x"}`, "issue comment list failed"},
		{"into a run-held entry", fakeIssue{number: 17, state: "open"}, `{"issue":17,"into":"held"}`, "lym batten status held"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			inbox := newFakeInbox(t, tc.issue)
			b, path := newIntakeBoard(t)
			if _, err := b.UpsertTask(map[string]any{"slug": "taken", "labels": []string{"bug"}}); err != nil {
				t.Fatalf("seed: %v", err)
			}
			if _, err := b.UpsertTask(map[string]any{"slug": "held", "labels": []string{"bug"}, "status": "running · Webster"}); err != nil {
				t.Fatalf("seed: %v", err)
			}
			before := readBoard(t, path)

			code, envelope := runHandler(t, func(out *bytes.Buffer) int { return intakeImport(out, b, inbox.repo, tc.payload, intakeCaller{}) })
			if code != 1 || !strings.Contains(fmt.Sprint(envelope["error"]), tc.want) {
				t.Fatalf("exit %d, envelope %v, want an error containing %q", code, envelope, tc.want)
			}
			if got := inbox.mutations(); len(got) != 0 {
				t.Errorf("GitHub mutations = %v, want none", got)
			}
			if readBoard(t, path) != before {
				t.Error("board.json changed on a refused import")
			}
		})
	}
}

// TestIntakeOutsiderIssue_StaysOffTheBoardUntilVetted pins an issue an outsider commented on, for the operator.
// A start over it alone starts no agent and names it waiting, and an import writes nothing until it is vetted.
// A vetting of another number of comments than the issue now holds writes nothing either.
// The vetted import makes an ordinary note, with no outsider mark, and closes the issue.
func TestIntakeOutsiderIssue_StaysOffTheBoardUntilVetted(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	inbox := newFakeInbox(t, fakeIssue{number: 19, state: "open", labels: []string{"bug"}, thread: []string{"Mine too."}, threadAuthors: []string{"stranger"}})
	b, path := newIntakeBoard(t)

	places := intakeGeometry{prime: &lymcwd.Location{HubPath: t.TempDir()}}
	code, envelope := runHandler(t, func(out *bytes.Buffer) int { return intakeStart(out, b, inbox.repo, places, intakeLeaveOut{}) })
	if code != 0 || fmt.Sprint(envelope["issues"]) != "[]" || fmt.Sprint(envelope["waiting"]) != "[19]" || envelope["strand"] != nil ||
		fmt.Sprint(envelope["left_out"]) != "[]" {
		t.Errorf("start: exit %d, %v; want no agent started, issue 19 waiting and nothing left out", code, envelope)
	}

	// An untrusted issue is left out by leave_out and by named_waiting alike, and printed as untrusted.
	for name, leave := range map[string]intakeLeaveOut{
		"leave_out":     {LeaveOut: []int{19}},
		"named_waiting": {NamedWaiting: []int{19}},
	} {
		code, envelope = runHandler(t, func(out *bytes.Buffer) int { return intakeStart(out, b, inbox.repo, places, leave) })
		if code != 0 || fmt.Sprint(envelope["issues"]) != "[]" || fmt.Sprint(envelope["waiting"]) != "[]" ||
			fmt.Sprint(envelope["left_out"]) != "[map[number:19 untrusted:true]]" {
			t.Errorf("start with %s [19]: exit %d, %v; want issue 19 left out as untrusted and not waiting", name, code, envelope)
		}
	}

	code, envelope = runHandler(t, func(out *bytes.Buffer) int {
		return intakeImport(out, b, inbox.repo, `{"issue":19,"slug":"theirs"}`, intakeCaller{})
	})
	if code != 1 || !strings.Contains(fmt.Sprint(envelope["error"]), `"vetted_comments"`) {
		t.Errorf("unvetted import: exit %d, %v; want a refusal naming vetted_comments", code, envelope)
	}

	// The operator read the issue with one comment, and the stranger then added another.
	inbox.issues[0].thread = []string{"Mine too.", "Added later."}
	inbox.issues[0].threadAuthors = []string{"stranger", "stranger"}
	for payload, want := range map[string]string{
		`{"issue":19,"slug":"theirs","vetted_comments":1}`: "the newest 1 came after the vetting",
		`{"issue":19,"slug":"theirs","vetted_comments":3}`: "some were deleted since the vetting",
	} {
		code, envelope = runHandler(t, func(out *bytes.Buffer) int {
			return intakeImport(out, b, inbox.repo, payload, intakeCaller{})
		})
		if msg := fmt.Sprint(envelope["error"]); code != 1 || !strings.Contains(msg, want) || !strings.Contains(msg, "way forward: the operator reads") {
			t.Errorf("import %s: exit %d, %v; want a refusal saying %q and its way forward", payload, code, envelope, want)
		}
	}
	if got := inbox.mutations(); len(got) != 0 || readBoard(t, path) != "" {
		t.Errorf("after the refusals: GitHub mutations %v, board %q; want none and no board written", got, readBoard(t, path))
	}

	code, envelope = runHandler(t, func(out *bytes.Buffer) int {
		return intakeImport(out, b, inbox.repo, `{"issue":19,"slug":"theirs","vetted_comments":2}`, intakeCaller{})
	})
	if code != 0 {
		t.Fatalf("vetted import: exit %d, %v; want it imported", code, envelope)
	}
	entry, found, err := b.GetTask("theirs")
	if err != nil || !found || entry.Kind != "note" || entry.OutsiderText || !strings.Contains(entry.Body, "Mine too.") || !strings.Contains(entry.Body, "Added later.") {
		t.Errorf("GetTask(theirs) = %+v, %v, %v; want an unmarked note holding both comments", entry, found, err)
	}
	if got := fmt.Sprint(inbox.closes); got != "[19: completed]" {
		t.Errorf("closes = %s; want issue 19 completed", got)
	}

	// A trusted issue in leave_out is left out and printed as trusted, and the now-recorded issue 19 is not printed.
	inbox.issues = append(inbox.issues, fakeIssue{number: 20, state: "open"})
	code, envelope = runHandler(t, func(out *bytes.Buffer) int {
		return intakeStart(out, b, inbox.repo, places, intakeLeaveOut{LeaveOut: []int{20, 19}})
	})
	if code != 0 || fmt.Sprint(envelope["issues"]) != "[]" || fmt.Sprint(envelope["left_out"]) != "[map[number:20 untrusted:false]]" {
		t.Errorf("start with leave_out [20 19]: exit %d, %v; want no agent and issue 20 left out as trusted", code, envelope)
	}
}

// TestIntakeStart_FloodOfWaitingIssuesStartsNoAgent pins the cap on issues waiting for the operator's vetting.
// More of them than one intake takes start no agent, trusted issues included.
// They are printed by their first numbers and count, read with no request for their comments.
// Issues the payload leaves out count toward the cap while they read untrusted.
func TestIntakeStart_FloodOfWaitingIssuesStartsNoAgent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	var issues []fakeIssue
	for number := 1; number <= 21; number++ {
		issues = append(issues, fakeIssue{number: number, state: "open", author: "stranger", thread: []string{"Me too."}})
	}
	issues = append(issues, fakeIssue{number: 22, state: "open"})
	inbox := newFakeInbox(t, issues...)
	b, _ := newIntakeBoard(t)
	places := intakeGeometry{prime: &lymcwd.Location{HubPath: t.TempDir()}}

	code, envelope := runHandler(t, func(out *bytes.Buffer) int { return intakeStart(out, b, inbox.repo, places, intakeLeaveOut{}) })
	if code != 0 || envelope["flood"] != true || envelope["strand"] != nil || fmt.Sprint(envelope["issues"]) != "[]" ||
		fmt.Sprint(envelope["waiting"]) != "[1 2 3 4 5]" || envelope["waiting_summary"] != "21 issues, the first #1, #2, #3, #4, #5" {
		t.Errorf("start over 21 waiting issues: exit %d, %v; want a flood with no agent and only the first five named", code, envelope)
	}
	if len(inbox.perIssueGets) != 0 {
		t.Errorf("per-issue requests = %v; want none, since an issue an outsider opened is untrusted whatever its comments say", inbox.perIssueGets)
	}

	// An issue already named still counts, so 21 untrusted open issues stay a flood.
	leave := intakeLeaveOut{LeaveOut: []int{22}, NamedWaiting: []int{21}}
	code, envelope = runHandler(t, func(out *bytes.Buffer) int { return intakeStart(out, b, inbox.repo, places, leave) })
	if code != 0 || envelope["flood"] != true || envelope["waiting_summary"] != "21 issues, the first #1, #2, #3, #4, #5" {
		t.Errorf("start over 21 untrusted issues, one named: exit %d, %v; want a flood", code, envelope)
	}

	// With one closed, twenty are untrusted and open: no flood, and each one not yet named is waiting.
	inbox.issues[0].state = "closed"
	code, envelope = runHandler(t, func(out *bytes.Buffer) int { return intakeStart(out, b, inbox.repo, places, leave) })
	waiting, _ := envelope["waiting"].([]any)
	if code != 0 || envelope["flood"] != nil || len(waiting) != 19 || envelope["waiting_summary"] != "19 issues, the first #2, #3, #4, #5, #6" {
		t.Errorf("start over 20 untrusted issues, one named: exit %d, %v; want no flood and 19 waiting", code, envelope)
	}
}

// TestIntakeImport_UnclosedIssueReportsShortResultAndClosePayload covers an import that leaves its issue open.
// The board is written, and the close fails or is skipped for a tented caller.
// Either error carries the short result and the close payload to run.
func TestIntakeImport_UnclosedIssueReportsShortResultAndClosePayload(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name      string
		failClose bool
		tented    bool
		// wantErr is a substring of the error, empty when the row does not check it.
		wantErr string
		// wantMutations is the GitHub comments and closes the inbox received.
		wantMutations string
	}{
		{"CloseFails", true, false, "", "[16: Imported into the board as `half-done`.]"},
		{"InsideATent", false, true, "the board is written, but closing an issue of the hub's repository is a GitHub write", "[]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			inbox := newFakeInbox(t, fakeIssue{number: 16, state: "open", labels: []string{"bug"}, body: new("See .lym/x.log."), thread: []string{"A comment."}})
			inbox.failClose = tt.failClose
			b, path := newIntakeBoard(t)

			code, envelope := runHandler(t, func(out *bytes.Buffer) int {
				return intakeImport(out, b, inbox.repo, `{"issue":16,"slug":"half-done"}`, intakeCaller{tented: tt.tented})
			})
			if code != 1 || envelope["ok"] != false {
				t.Fatalf("exit %d, envelope %v, want a failure", code, envelope)
			}
			if msg := fmt.Sprint(envelope["error"]); !strings.Contains(msg, tt.wantErr) {
				t.Errorf("error = %q, want it to contain %q", msg, tt.wantErr)
			}
			if envelope["slug"] != "half-done" || envelope["issue"] != 16.0 || fmt.Sprint(envelope["labels"]) != "[bug]" || fmt.Sprint(envelope["dropped"]) != "[]" {
				t.Errorf("envelope = %v, want slug half-done, issue 16, labels [bug], dropped []", envelope)
			}
			if _, present := envelope["entry"]; present {
				t.Errorf("envelope carries entry, want it left out")
			}
			if fmt.Sprint(envelope["local_paths"]) != "[.lym/x.log]" {
				t.Errorf("envelope local_paths = %v, want [.lym/x.log]", envelope["local_paths"])
			}
			if _, present := envelope["empty_body"]; present {
				t.Errorf("envelope carries empty_body for a non-blank body")
			}
			closePayload := envelope["close"].(map[string]any)
			if closePayload["issue"] != 16.0 || closePayload["completed"] != true || closePayload["reason"] != "Imported into the board as `half-done`." {
				t.Errorf("close payload = %v", closePayload)
			}
			if got := fmt.Sprint(inbox.mutations()); got != tt.wantMutations {
				t.Errorf("GitHub mutations = %s, want %s", got, tt.wantMutations)
			}
			if readBoard(t, path) == "" {
				t.Error("board.json not written before the GitHub step")
			}
		})
	}
}

func TestIntakeClose(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	cases := []struct {
		name       string
		issue      fakeIssue
		payload    string
		want       string
		wantClosed string
		// tented runs the close for a caller inside a tent, which reaches GitHub not even to read.
		tented bool
	}{
		{"not planned by default", fakeIssue{number: 20, state: "open"}, `{"issue":20,"reason":"Noise."}`, "", "[20: not_planned]", false},
		{"completed", fakeIssue{number: 21, state: "open"}, `{"issue":21,"reason":"Done.","completed":true}`, "", "[21: completed]", false},
		{"no reason", fakeIssue{number: 22, state: "open"}, `{"issue":22}`, "reason", "[]", false},
		{"empty reason", fakeIssue{number: 23, state: "open"}, `{"issue":23,"reason":""}`, "reason", "[]", false},
		{"pull request", fakeIssue{number: 24, state: "open", pullRequest: true}, `{"issue":24,"reason":"x"}`, "pull request", "[]", false},
		{"closed issue", fakeIssue{number: 25, state: "closed", stateReason: "completed"}, `{"issue":25,"reason":"x"}`, "already closed", "[]", false},
		{"unknown key", fakeIssue{number: 26, state: "open"}, `{"issue":26,"reason":"x","why":"y"}`, "unknown field", "[]", false},
		{"inside a tent", fakeIssue{number: 27, state: "open"}, `{"issue":27,"reason":"Noise."}`,
			`way forward: the operator runs lym board intake close from a host shell with this payload: {"completed":false,"issue":27,"reason":"Noise."}`, "[]", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			inbox := newFakeInbox(t, tc.issue)
			b, path := newIntakeBoard(t)
			before := readBoard(t, path)

			code, envelope := runHandler(t, func(out *bytes.Buffer) int {
				return intakeClose(out, b, inbox.repo, tc.payload, intakeCaller{tented: tc.tented})
			})
			if tc.tented && (len(inbox.perIssueGets) != 0 || len(inbox.mutations()) != 0) {
				t.Errorf("GitHub calls = %v, %v; want none", inbox.perIssueGets, inbox.mutations())
			}
			if tc.want == "" {
				if code != 0 {
					t.Fatalf("exit %d: %v", code, envelope)
				}
			} else if code != 1 || !strings.Contains(fmt.Sprint(envelope["error"]), tc.want) {
				t.Fatalf("exit %d, envelope %v, want an error containing %q", code, envelope, tc.want)
			}
			if got := fmt.Sprint(inbox.closes); got != tc.wantClosed {
				t.Errorf("closes = %v, want %s", got, tc.wantClosed)
			}
			if readBoard(t, path) != before {
				t.Error("board.json changed by close")
			}
		})
	}
}

func TestIntakeClose_RecordedOpenIssue(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	inbox := newFakeInbox(t, fakeIssue{number: 30, state: "open"})
	b, path := newIntakeBoard(t)
	if _, err := b.UpsertTask(map[string]any{"slug": "has-it", "labels": []string{"bug"}, "issues": []int{30}}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	before := readBoard(t, path)

	code, envelope := runHandler(t, func(out *bytes.Buffer) int {
		return intakeClose(out, b, inbox.repo, `{"issue":30,"reason":"Imported into the board as `+"`has-it`"+`.","completed":true}`, intakeCaller{})
	})
	if code != 0 {
		t.Fatalf("exit %d: %v", code, envelope)
	}
	if got := fmt.Sprint(inbox.closes); got != "[30: completed]" {
		t.Errorf("closes = %v, want completed", got)
	}
	if readBoard(t, path) != before {
		t.Error("board.json changed by close")
	}
}
