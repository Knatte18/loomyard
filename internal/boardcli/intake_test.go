// intake_test.go covers the intake verbs against an httptest server standing in for the hub's repository.
// No test reaches real token resolution or the network.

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
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-github/v75/github"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/hubissues"
	"github.com/Knatte18/loomyard/internal/intakeagent"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/issuerec"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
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
	// author is the login of the account that opened the issue;
	// empty is fakeLogin.
	author string
	// body is the issue body;
	// nil serves "Body <number>.".
	body *string
	// thread holds the issue's comments, oldest first;
	// each is dated 2026-01-02 plus its index in days.
	thread []string
	// threadAuthors holds the author of each comment of thread by index;
	// a missing or empty one is fakeLogin.
	threadAuthors []string
	// failThread makes the comments endpoint answer with a server error.
	failThread bool
	// edited serves the recorded edits of an edited issue in place of those of an unedited one.
	edited bool
	// editsMissing answers the read of the issue's edits with the recorded answer for an issue that does not exist.
	editsMissing bool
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

// find returns the issue with the given number, and reports whether the inbox holds one.
func (f *fakeInbox) find(number int) (fakeIssue, bool) {
	for _, issue := range f.issues {
		if issue.number == number {
			return issue, true
		}
	}
	return fakeIssue{}, false
}

// issueJSON returns the JSON object the fake serves for issue.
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

// handle answers one request to the fake repository, and records each comment, close and per-issue GET.
func (f *fakeInbox) handle(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/user" {
		_ = json.NewEncoder(w).Encode(map[string]string{"login": fakeLogin})
		return
	}
	if r.URL.Path == "/graphql" {
		var body struct {
			Variables struct {
				Number int `json:"number"`
			} `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		recording := issuerec.Unedited
		issue, _ := f.find(body.Variables.Number)
		switch {
		case issue.editsMissing:
			recording = issuerec.Missing
		case issue.edited:
			recording = issuerec.Edited
		}
		_, _ = w.Write(recording)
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

// serveComments serves the comments of issue number in pages of two.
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

// newFakeInbox starts a fake hub repository that serves issues, and returns it with its repo ready.
// The server closes when the test ends.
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

// intakeRun runs one intake verb for caller and returns its exit code.
type intakeRun func(out *bytes.Buffer, b *boardengine.Board, repo *hubissues.Repo, caller intakeCaller) int

// listRun returns the run of the list verb, in its full form when full is true.
func listRun(full bool) intakeRun {
	return func(out *bytes.Buffer, b *boardengine.Board, repo *hubissues.Repo, caller intakeCaller) int {
		return intakeList(out, b, repo, full, caller)
	}
}

// importRun returns the run of the import verb on payload.
func importRun(payload string) intakeRun {
	return func(out *bytes.Buffer, b *boardengine.Board, repo *hubissues.Repo, caller intakeCaller) int {
		return intakeImport(out, b, repo, payload, caller)
	}
}

// closeRun returns the run of the close verb on payload.
func closeRun(payload string) intakeRun {
	return func(out *bytes.Buffer, b *boardengine.Board, repo *hubissues.Repo, caller intakeCaller) int {
		return intakeClose(out, b, repo, payload, caller)
	}
}

// startRun returns the run of the start verb with leave, over a prime no machine owns.
// Use it only where no agent is started.
func startRun(t *testing.T, leave intakeLeaveOut) intakeRun {
	places := intakeGeometry{prime: &lymcwd.Location{HubPath: t.TempDir()}}
	return func(out *bytes.Buffer, b *boardengine.Board, repo *hubissues.Repo, caller intakeCaller) int {
		places := places
		places.waitingPath = caller.waitingPath
		return intakeStart(out, b, repo, places, leave)
	}
}

// inTurn returns the run of first and then last, which gives the output and the exit code.
func inTurn(first, last intakeRun) intakeRun {
	return func(out *bytes.Buffer, b *boardengine.Board, repo *hubissues.Repo, caller intakeCaller) int {
		first(&bytes.Buffer{}, b, repo, caller)
		return last(out, b, repo, caller)
	}
}

// asSession returns the run of run for a caller whose agent name is name.
func asSession(name string, run intakeRun) intakeRun {
	return func(out *bytes.Buffer, b *boardengine.Board, repo *hubissues.Repo, caller intakeCaller) int {
		caller.strandName = name
		return run(out, b, repo, caller)
	}
}

// rereadSincePattern matches the reread_since value a refusal prints.
var rereadSincePattern = regexp.MustCompile(`"reread_since":"([^"]+)"`)

// importRereading returns the run that imports payload, a JSON object, twice.
// The second import also carries the reread_since value that the first one's refusal printed.
func importRereading(t *testing.T, payload string) intakeRun {
	return func(out *bytes.Buffer, b *boardengine.Board, repo *hubissues.Repo, caller intakeCaller) int {
		var refusal bytes.Buffer
		intakeImport(&refusal, b, repo, payload, caller)
		message, _ := decodeEnvelope(t, &refusal)["error"].(string)
		printed := rereadSincePattern.FindStringSubmatch(message)
		if printed == nil {
			t.Errorf("error = %q, want it to print a reread_since value", message)
			return 1
		}
		return intakeImport(out, b, repo, strings.TrimSuffix(payload, "}")+`,"reread_since":"`+printed[1]+`"}`, caller)
	}
}

// unresolvedRun returns the run of the command line args with a hub repository that does not open.
func unresolvedRun(args ...string) intakeRun {
	return func(out *bytes.Buffer, b *boardengine.Board, _ *hubissues.Repo, _ intakeCaller) int {
		cmd := intakeCommand(func() *boardengine.Board { return b },
			func() (*hubissues.Repo, error) { return nil, errors.New("no hub repository") },
			func() (intakeGeometry, error) { return intakeGeometry{}, errors.New("no prime in this test") })
		cmd.SetArgs(args)
		cmd.SetOut(out)
		return clihelp.RunRootCtx(context.Background(), cmd, out)
	}
}

// quotedPointerComment quotes the import pointer sentence inside other text;
// the import keeps it.
const quotedPointerComment = "Earlier it said: Imported into the board as `old`. Please re-check."

// threadWithPointer is three comments across two fake pages:
// the middle one is a whole-body import pointer, which is dropped.
var threadWithPointer = []string{"First comment.", " Imported into the board as `old-slug`.\n", quotedPointerComment}

// intakeRow is one verb run over its own inbox and board.
type intakeRow struct {
	name      string
	issues    []fakeIssue
	failList  bool
	failClose bool
	// seed is upserted into the board before the run.
	seed         []map[string]any
	corruptBoard bool
	// listing runs the verb for an intake strand over these issues;
	// nil runs it for the operator.
	listing          []int
	unwritableRecord bool
	// namedAt, when set, is when each of issues was named as waiting for vetting.
	namedAt time.Time
	run     intakeRun

	wantCode int
	// wantNumbers, when set, holds the issue numbers printed,
	// and want then leaves "issues" out.
	wantNumbers []float64
	// want is the whole output envelope as JSON, its error left out.
	want string
	// wantErr lists substrings of the error of a failing run.
	wantErr    []string
	notPrinted []string
	// wantMutations is the GitHub comments then closes received;
	// empty is none.
	wantMutations string
	// wantGets, when set, is every per-issue request.
	wantGets     string
	wantWritten  bool
	wantVerdicts map[int]bool
	check        func(t *testing.T, b *boardengine.Board)
}

// requireEntry returns the entry named slug.
func requireEntry(t *testing.T, b *boardengine.Board, slug string) boardengine.Task {
	t.Helper()
	entry, found, err := b.GetTask(slug)
	if err != nil || !found {
		t.Fatalf("GetTask(%s): found %v, err %v", slug, found, err)
	}
	return entry
}

func TestIntakeFlow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	listInbox := []fakeIssue{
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
	recordsFour := []map[string]any{{"slug": "kept", "labels": []string{"bug"}, "issues": []int{4}}}
	refusalSeed := []map[string]any{
		{"slug": "taken", "labels": []string{"bug"}},
		{"slug": "held", "labels": []string{"bug"}, "status": "running · Weave"},
	}
	strandInbox := []fakeIssue{
		{number: 1, state: "open", thread: []string{"Mine."}},
		{number: 2, state: "open", labels: []string{"bug"}, thread: []string{"Theirs."}, threadAuthors: []string{"stranger"}},
		{number: 3, state: "open"},
	}
	lateInbox := []fakeIssue{{number: 1, state: "open", labels: []string{"bug"}, thread: []string{"Late."}, threadAuthors: []string{"stranger"}}}
	twoInbox := []fakeIssue{{number: 1, state: "open", labels: []string{"bug"}}, {number: 3, state: "open", labels: []string{"bug"}}}
	outsider := []fakeIssue{{number: 19, state: "open", labels: []string{"bug"}, thread: []string{"Mine too."}, threadAuthors: []string{"stranger"}}}
	outsiderAddedTo := []fakeIssue{{number: 19, state: "open", labels: []string{"bug"},
		thread: []string{"Mine too.", "Added later."}, threadAuthors: []string{"stranger", "stranger"}}}
	outsiderEdited := []fakeIssue{{number: 19, state: "open", labels: []string{"bug"}, author: "stranger", edited: true}}
	vettedPayload := `{"issue":19,"slug":"theirs","vetted_comments":0}`
	importEdited := importRun(vettedPayload)
	editsUnread := []fakeIssue{{number: 19, state: "open", labels: []string{"bug"}, author: "stranger", editsMissing: true}}
	// The recorded issue got its title before this time, and its text and a comment were edited after it.
	betweenTheEdits := time.Date(2019, 11, 22, 19, 1, 0, 0, time.UTC)
	editedImported := func(name string, namedAt time.Time, run intakeRun) intakeRow {
		return intakeRow{name: name, issues: outsiderEdited, namedAt: namedAt, run: run,
			want:          `{"ok":true,"slug":"theirs","issue":19,"labels":["bug"],"dropped":[]}`,
			wantMutations: "[19: Imported into the board as `theirs`. 19: completed]", wantWritten: true}
	}
	editedRefused := func(name string, namedAt time.Time, run intakeRun, wantErr ...string) intakeRow {
		return intakeRow{name: name, issues: outsiderEdited, namedAt: namedAt, run: run,
			wantCode: 1, want: `{"ok":false}`, wantErr: append(wantErr, "the issue's own text (2019-11-22T19:02:00Z)", "issuecomment-557635957", "way forward: the operator reads")}
	}
	keptNaming := editedRefused("ALaterNamingDoesNotMoveTheReading", betweenTheEdits, inTurn(startRun(t, intakeLeaveOut{}), importEdited))
	keptNaming.notPrinted = []string{"the title"}
	var flood []fakeIssue
	for number := 1; number <= 21; number++ {
		flood = append(flood, fakeIssue{number: number, state: "open", author: "stranger", thread: []string{"Me too."}})
	}
	flood = append(flood, fakeIssue{number: 22, state: "open"})
	floodLessOne := append([]fakeIssue{}, flood...)
	floodLessOne[0].state = "closed"
	leaveNamed := intakeLeaveOut{LeaveOut: []int{22}, NamedWaiting: []int{21}}

	unclosed := []fakeIssue{{number: 16, state: "open", labels: []string{"bug"}, body: new("See .lym/x.log."), thread: []string{"A comment."}}}
	unclosedWant := `{"ok":false,"slug":"half-done","issue":16,"labels":["bug"],"dropped":[],"local_paths":[".lym/x.log"],` +
		`"close":{"issue":16,"reason":"Imported into the board as ` + "`half-done`" + `.","completed":true}}`

	lateRow := func(name, payload string, verb func(string) intakeRun) intakeRow {
		return intakeRow{name: name, issues: lateInbox, listing: []int{1}, run: verb(payload), wantCode: 1,
			want: `{"ok":false}`, wantErr: []string{"report it `waiting`"}, wantVerdicts: map[int]bool{1: true}}
	}
	refusedImport := func(name string, issue fakeIssue, payload, wantErr string) intakeRow {
		return intakeRow{name: name, issues: []fakeIssue{issue}, seed: refusalSeed, run: importRun(payload), wantCode: 1,
			want: `{"ok":false}`, wantErr: []string{wantErr}}
	}

	rows := []intakeRow{
		{name: "ListCompact", issues: listInbox, seed: recordsFour, run: listRun(false),
			want: `{"ok":true,"issues":[{"number":1,"title":"Issue 1"},{"number":5,"title":"Issue 5"},{"number":6,"title":"Issue 6"}]}`, wantGets: "[]"},
		{name: "ListFull", issues: listInbox, seed: recordsFour, run: listRun(true),
			want: `{"ok":true,"issues":[` +
				`{"number":1,"title":"Issue 1","body":"Body 1.","labels":[],"url":"https://example.test/issues/1","created_at":"2026-01-02T03:04:05Z",` +
				`"comments":[{"body":"First comment.","created_at":"2026-01-02T12:00:00Z"},` +
				`{"body":"` + quotedPointerComment + `","created_at":"2026-01-04T12:00:00Z"}]},` +
				`{"number":5,"title":"Issue 5","body":"Body 5.","labels":[],"url":"https://example.test/issues/5","created_at":"2026-01-02T03:04:05Z","comments":[]},` +
				`{"number":6,"title":"Issue 6","body":"Body 6.","labels":["bug"],"url":"https://example.test/issues/6","created_at":"2026-01-02T03:04:05Z","comments":[]}]}`,
			wantGets: "[/1/comments /1/comments]"},
		{name: "ListEmptyCompact", issues: emptyInbox, seed: recordsFour, run: listRun(false), want: `{"ok":true,"issues":[]}`, wantGets: "[]"},
		{name: "ListEmptyFull", issues: emptyInbox, seed: recordsFour, run: listRun(true), want: `{"ok":true,"issues":[]}`, wantGets: "[]"},
		{name: "ListFailure", issues: listInbox, failList: true, run: listRun(false), wantCode: 1, want: `{"ok":false}`},
		{name: "CommentListFailure", issues: []fakeIssue{{number: 1, state: "open", thread: []string{"one"}, failThread: true}}, run: listRun(true),
			wantCode: 1, want: `{"ok":false}`, wantErr: []string{"issue #1: github issue comment list failed"}},
		{name: "BoardLoadFailure", issues: listInbox, corruptBoard: true, run: listRun(false), wantCode: 1, want: `{"ok":false}`},
		{name: "RepositoryUnresolvedList", run: unresolvedRun("list"), wantCode: 1, want: `{"ok":false}`},
		{name: "RepositoryUnresolvedImport", run: unresolvedRun("import", `{"issue":1,"slug":"x"}`), wantCode: 1, want: `{"ok":false}`},
		{name: "RepositoryUnresolvedClose", run: unresolvedRun("close", `{"issue":1,"reason":"Noise."}`), wantCode: 1, want: `{"ok":false}`},

		{name: "ImportNewNoteCommentsAndCloses", issues: []fakeIssue{{number: 7, state: "open", labels: []string{"bug", "stray"}, thread: threadWithPointer}},
			run:           importRun(`{"issue":7,"slug":"from-inbox"}`),
			want:          `{"ok":true,"slug":"from-inbox","issue":7,"labels":["bug"],"dropped":["stray"]}`,
			wantMutations: "[7: Imported into the board as `from-inbox`. 7: completed]", wantWritten: true,
			check: func(t *testing.T, b *boardengine.Board) {
				entry := requireEntry(t, b, "from-inbox")
				if entry.Kind != "note" {
					t.Errorf("kind = %q, want note", entry.Kind)
				}
				wantBody := "Imported from [issue #7](https://example.test/issues/7).\n\nBody 7." +
					"\n\n## Issue comment, 2026-01-02\n\nFirst comment." +
					"\n\n## Issue comment, 2026-01-04\n\n" + quotedPointerComment
				if entry.Body != wantBody {
					t.Errorf("body = %q, want %q", entry.Body, wantBody)
				}
			}},
		{name: "ImportFlagsABlankBody", issues: []fakeIssue{{number: 7, state: "open", labels: []string{"bug"}, body: new("")}},
			run:           importRun(`{"issue":7,"slug":"gap"}`),
			want:          `{"ok":true,"slug":"gap","issue":7,"labels":["bug"],"dropped":[],"empty_body":true}`,
			wantMutations: "[7: Imported into the board as `gap`. 7: completed]", wantWritten: true},
		{name: "ImportFlagsLocalPaths",
			issues:        []fakeIssue{{number: 7, state: "open", labels: []string{"bug"}, body: new("Compare `.lym/shuttle/abc/startup-capture.txt`.")}},
			run:           importRun(`{"issue":7,"slug":"gap"}`),
			want:          `{"ok":true,"slug":"gap","issue":7,"labels":["bug"],"dropped":[],"local_paths":[".lym/shuttle/abc/startup-capture.txt"]}`,
			wantMutations: "[7: Imported into the board as `gap`. 7: completed]", wantWritten: true},
		{name: "ImportFoldsIntoAnEntry", issues: []fakeIssue{{number: 8, state: "open", labels: []string{"undecided"}, thread: threadWithPointer}},
			seed: []map[string]any{{"slug": "target", "labels": []string{"bug"}}}, run: importRun(`{"issue":8,"into":"target"}`),
			want:          `{"ok":true,"slug":"target","issue":8,"labels":["bug","undecided"],"dropped":[]}`,
			wantMutations: "[8: Imported into the board as `target`. 8: completed]", wantWritten: true,
			check: func(t *testing.T, b *boardengine.Board) {
				entry := requireEntry(t, b, "target")
				wantTail := "\n\n### Issue comment, 2026-01-02\n\nFirst comment." +
					"\n\n### Issue comment, 2026-01-04\n\n" + quotedPointerComment
				if fmt.Sprint(entry.Issues) != "[8]" || !strings.Contains(entry.Body, "## From issue #8") || !strings.HasSuffix(entry.Body, wantTail) {
					t.Errorf("entry = %+v, want the issue folded in, its body ending with %q", entry, wantTail)
				}
			}},
		{name: "ImportOfARecordedIssueIsANoOp", issues: []fakeIssue{{number: 9, state: "open"}},
			seed: []map[string]any{{"slug": "has-it", "labels": []string{"bug"}, "issues": []int{9}}},
			run:  importRun(`{"issue":9,"slug":"again"}`), want: `{"ok":true,"recorded":["has-it"]}`},
		refusedImport("RefusedNoTypeLabel", fakeIssue{number: 10, state: "open", labels: []string{"undecided"}}, `{"issue":10,"slug":"x"}`, "no type label"),
		refusedImport("RefusedTakenSlug", fakeIssue{number: 11, state: "open", labels: []string{"bug"}}, `{"issue":11,"slug":"taken"}`, "already exists"),
		refusedImport("RefusedMissingIntoTarget", fakeIssue{number: 12, state: "open"}, `{"issue":12,"into":"ghost"}`, "no entry"),
		refusedImport("RefusedNeitherSlugNorInto", fakeIssue{number: 13, state: "open"}, `{"issue":13}`, "neither slug nor into"),
		refusedImport("RefusedUnknownKey", fakeIssue{number: 14, state: "open"}, `{"issue":14,"slug":"x","slugg":"y"}`, "unknown field"),
		refusedImport("RefusedPullRequest", fakeIssue{number: 15, state: "open", pullRequest: true}, `{"issue":15,"slug":"x"}`, "pull request"),
		refusedImport("RefusedCommentFetchFails", fakeIssue{number: 18, state: "open", labels: []string{"bug"}, failThread: true},
			`{"issue":18,"slug":"x"}`, "issue comment list failed"),
		refusedImport("RefusedRunHeldEntry", fakeIssue{number: 17, state: "open"}, `{"issue":17,"into":"held"}`, "lym batten status held"),
		{name: "FailedCloseReportsShortResultAndClosePayload", issues: unclosed, failClose: true, run: importRun(`{"issue":16,"slug":"half-done"}`),
			wantCode: 1, want: unclosedWant, wantMutations: "[16: Imported into the board as `half-done`.]", wantWritten: true},

		{name: "OutsiderStartNamesItWaiting", issues: outsider, run: startRun(t, intakeLeaveOut{}),
			want: `{"ok":true,"issues":[],"waiting":[19],"waiting_summary":"#19","left_out":[]}`},
		{name: "OutsiderLeftOutByLeaveOut", issues: outsider, run: startRun(t, intakeLeaveOut{LeaveOut: []int{19}}),
			want: `{"ok":true,"issues":[],"waiting":[],"waiting_summary":"","left_out":[{"number":19,"untrusted":true}]}`},
		{name: "OutsiderLeftOutByNamedWaiting", issues: outsider, run: startRun(t, intakeLeaveOut{NamedWaiting: []int{19}}),
			want: `{"ok":true,"issues":[],"waiting":[],"waiting_summary":"","left_out":[{"number":19,"untrusted":true}]}`},
		{name: "OutsiderUnvettedImportRefused", issues: outsider, run: importRun(`{"issue":19,"slug":"theirs"}`),
			wantCode: 1, want: `{"ok":false}`, wantErr: []string{`"vetted_comments"`}},
		{name: "OutsiderCommentAfterTheVettingRefused", issues: outsiderAddedTo, run: importRun(`{"issue":19,"slug":"theirs","vetted_comments":1}`),
			wantCode: 1, want: `{"ok":false}`, wantErr: []string{"the newest 1 came after the vetting", "way forward: the operator reads"}},
		{name: "OutsiderCommentDeletedAfterTheVettingRefused", issues: outsiderAddedTo, run: importRun(`{"issue":19,"slug":"theirs","vetted_comments":3}`),
			wantCode: 1, want: `{"ok":false}`, wantErr: []string{"some were deleted since the vetting", "way forward: the operator reads"}},
		{name: "OutsiderVettedImportMakesAnUnmarkedNote", issues: outsiderAddedTo, run: importRun(`{"issue":19,"slug":"theirs","vetted_comments":2}`),
			want:          `{"ok":true,"slug":"theirs","issue":19,"labels":["bug"],"dropped":[]}`,
			wantMutations: "[19: Imported into the board as `theirs`. 19: completed]", wantWritten: true,
			check: func(t *testing.T, b *boardengine.Board) {
				entry := requireEntry(t, b, "theirs")
				if entry.Kind != "note" || entry.OutsiderText || !strings.Contains(entry.Body, "Mine too.") || !strings.Contains(entry.Body, "Added later.") {
					t.Errorf("entry = %+v; want an unmarked note holding both comments", entry)
				}
			}},
		editedRefused("EditOfAnIssueNeverNamedRefused", time.Time{}, importEdited, "the title (2019-11-22T19:00:00Z)"),
		keptNaming,
		editedImported("EditBeforeTheNamingImports", time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), importEdited),
		editedImported("EditReadAgainAfterTheRefusalImports", betweenTheEdits, inTurn(importEdited, importEdited)),
		editedRefused("AgentRepeatOfARefusedImportStaysRefused", betweenTheEdits,
			asSession("ly:orch", inTurn(importEdited, importEdited)), `"reread_since"`),
		editedImported("AgentImportAfterANewReadingImports", betweenTheEdits, asSession("ly:orch", importRereading(t, vettedPayload))),
		editedRefused("ANamingAfterARefusalDoesNotCountAsAReading", time.Time{},
			asSession("ly:orch", inTurn(inTurn(importEdited, startRun(t, intakeLeaveOut{})), importEdited)), "the title"),
		editedRefused("ATimedStartDoesNotNameAnIssueNamedBefore", time.Time{},
			inTurn(startRun(t, intakeLeaveOut{NamedWaiting: []int{19}}), importEdited), "the title (2019-11-22T19:00:00Z)"),
		{name: "VettedImportWhoseEditsAreNotReadWritesNothing", issues: editsUnread, run: importEdited,
			wantCode: 1, want: `{"ok":false}`, wantErr: []string{"were not read"}},
		editedImported("StartNamesTheIssue", time.Time{}, inTurn(startRun(t, intakeLeaveOut{}), importEdited)),
		editedImported("UnvettedImportNamesTheIssue", time.Time{}, inTurn(importRun(`{"issue":19,"slug":"theirs"}`), importEdited)),
		{name: "StartLeavesOutATrustedIssueAndSkipsARecordedOne",
			issues: []fakeIssue{outsider[0], {number: 20, state: "open"}},
			seed:   []map[string]any{{"slug": "theirs", "labels": []string{"bug"}, "issues": []int{19}}},
			run:    startRun(t, intakeLeaveOut{LeaveOut: []int{20, 19}}),
			want:   `{"ok":true,"issues":[],"waiting":[],"waiting_summary":"","left_out":[{"number":20,"untrusted":false}]}`},
		{name: "FloodOfWaitingIssuesStartsNoAgent", issues: flood, run: startRun(t, intakeLeaveOut{}),
			want: `{"ok":true,"issues":[],"flood":true,"waiting":[1,2,3,4,5],` +
				`"waiting_summary":"21 issues, the first #1, #2, #3, #4, #5","left_out":[]}`,
			wantGets: "[]"},
		{name: "FloodCountsLeftOutIssues", issues: flood, run: startRun(t, leaveNamed),
			want: `{"ok":true,"issues":[],"flood":true,"waiting":[1,2,3,4,5],"waiting_summary":"21 issues, the first #1, #2, #3, #4, #5",` +
				`"left_out":[{"number":21,"untrusted":true},{"number":22,"untrusted":false}]}`},
		{name: "TwentyWaitingIssuesAreNoFlood", issues: floodLessOne, run: startRun(t, leaveNamed),
			want: `{"ok":true,"issues":[],"waiting":[2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20],` +
				`"waiting_summary":"19 issues, the first #2, #3, #4, #5, #6",` +
				`"left_out":[{"number":21,"untrusted":true},{"number":22,"untrusted":false}]}`},

		{name: "CloseNotPlannedByDefault", issues: []fakeIssue{{number: 20, state: "open"}}, run: closeRun(`{"issue":20,"reason":"Noise."}`),
			want: `{"ok":true,"issue":20,"completed":false}`, wantMutations: "[20: Noise. 20: not_planned]"},
		{name: "CloseCompleted", issues: []fakeIssue{{number: 21, state: "open"}}, run: closeRun(`{"issue":21,"reason":"Done.","completed":true}`),
			want: `{"ok":true,"issue":21,"completed":true}`, wantMutations: "[21: Done. 21: completed]"},
		{name: "CloseOfARecordedOpenIssue", issues: []fakeIssue{{number: 30, state: "open"}},
			seed: []map[string]any{{"slug": "has-it", "labels": []string{"bug"}, "issues": []int{30}}},
			run:  closeRun(`{"issue":30,"reason":"Imported.","completed":true}`),
			want: `{"ok":true,"issue":30,"completed":true}`, wantMutations: "[30: Imported. 30: completed]"},
		{name: "CloseWithoutReason", issues: []fakeIssue{{number: 22, state: "open"}}, run: closeRun(`{"issue":22}`),
			wantCode: 1, want: `{"ok":false}`, wantErr: []string{"reason"}},
		{name: "CloseWithEmptyReason", issues: []fakeIssue{{number: 23, state: "open"}}, run: closeRun(`{"issue":23,"reason":""}`),
			wantCode: 1, want: `{"ok":false}`, wantErr: []string{"reason"}},
		{name: "CloseOfAClosedIssue", issues: []fakeIssue{{number: 25, state: "closed", stateReason: "completed"}},
			run: closeRun(`{"issue":25,"reason":"x"}`), wantCode: 1, want: `{"ok":false}`, wantErr: []string{"already closed"}},
		{name: "CloseWithUnknownKey", issues: []fakeIssue{{number: 26, state: "open"}}, run: closeRun(`{"issue":26,"reason":"x","why":"y"}`),
			wantCode: 1, want: `{"ok":false}`, wantErr: []string{"unknown field"}},

		{name: "StrandListShowsOnlyItsListingOnceVerdictsAreRecorded", issues: strandInbox, listing: []int{1, 2}, run: listRun(true),
			wantNumbers: []float64{1}, want: `{"ok":true,"waiting":[2]}`, notPrinted: []string{"Issue 2", "Body 2.", "Theirs."},
			wantVerdicts: map[int]bool{1: false, 2: true}},
		{name: "StrandListWithAnUnwritableRecordPrintsNoIssueText", issues: strandInbox, listing: []int{1, 2}, unwritableRecord: true,
			run: listRun(true), wantCode: 1, want: `{"ok":false}`, notPrinted: []string{"Body 1.", "Body 2.", "Mine.", "Theirs.", `"issues"`}},
		{name: "StrandImportWithAnUnwritableRecordWritesNothing", issues: strandInbox, listing: []int{1, 2}, unwritableRecord: true,
			run: importRun(`{"issue":2,"slug":"theirs"}`), wantCode: 1, want: `{"ok":false}`},
		lateRow("StrandImportAfterAnOutsiderCommentLeavesTheIssueWaiting", `{"issue":1,"slug":"late-finding"}`, importRun),
		lateRow("StrandCannotVetTheIssueItself", `{"issue":1,"slug":"late-finding","vetted_comments":1}`, importRun),
		lateRow("StrandCloseAfterAnOutsiderCommentLeavesTheIssueWaiting", `{"issue":1,"reason":"Noise."}`, closeRun),
		{name: "StrandImportOutsideTheListing", issues: twoInbox, listing: []int{1}, run: importRun(`{"issue":3,"slug":"stray"}`),
			wantCode: 1, want: `{"ok":false}`, wantErr: []string{"#1", "way forward"}, wantGets: "[]"},
		{name: "StrandCloseOutsideTheListing", issues: twoInbox, listing: []int{1}, run: closeRun(`{"issue":3,"reason":"Noise."}`),
			wantCode: 1, want: `{"ok":false}`, wantErr: []string{"#1", "way forward"}, wantGets: "[]"},
	}

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			inbox := newFakeInbox(t, row.issues...)
			inbox.failList, inbox.failClose = row.failList, row.failClose

			var caller intakeCaller
			var b *boardengine.Board
			var path string
			if row.listing == nil {
				b, path = newIntakeBoard(t)
				caller.waitingPath = filepath.Join(t.TempDir(), "intake-waiting.json")
			} else {
				var beamDir string
				caller, beamDir = newIntakeStrand(t, row.listing...)
				if row.unwritableRecord {
					permkit.Chmod(t, beamDir, 0o555)
				}
				b, path = newStrandBoard(t, caller)
			}
			for _, entry := range row.seed {
				if _, err := b.UpsertTask(entry); err != nil {
					t.Fatalf("seed: %v", err)
				}
			}
			if !row.namedAt.IsZero() {
				for _, issue := range row.issues {
					if err := intakeagent.NameWaiting(caller.waitingPath, []int{issue.number}, row.namedAt); err != nil {
						t.Fatalf("name issue #%d as waiting: %v", issue.number, err)
					}
				}
			}
			if row.corruptBoard {
				if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
					t.Fatalf("corrupt board.json: %v", err)
				}
			}
			before := readBoard(t, path)

			var out bytes.Buffer
			code := row.run(&out, b, inbox.repo, caller)
			printed := out.String()
			envelope := decodeEnvelope(t, &out)

			if code != row.wantCode {
				t.Fatalf("exit %d, want %d: %v", code, row.wantCode, envelope)
			}
			message, _ := envelope["error"].(string)
			delete(envelope, "error")
			if row.wantCode != 0 && message == "" {
				t.Error("a failing run carries no error message")
			}
			for _, want := range row.wantErr {
				if !strings.Contains(message, want) {
					t.Errorf("error = %q, want it to contain %q", message, want)
				}
			}
			if row.wantNumbers != nil {
				if got := issueNumbers(envelope); !reflect.DeepEqual(got, row.wantNumbers) {
					t.Errorf("listed issues = %v, want %v", got, row.wantNumbers)
				}
				delete(envelope, "issues")
			}
			var want map[string]any
			if err := json.Unmarshal([]byte(row.want), &want); err != nil {
				t.Fatalf("parse the wanted envelope: %v", err)
			}
			if !reflect.DeepEqual(envelope, want) {
				t.Errorf("envelope = %v, want %v", envelope, want)
			}
			for _, text := range row.notPrinted {
				if strings.Contains(printed, text) {
					t.Errorf("output %q holds %q", printed, text)
				}
			}
			wantMutations := row.wantMutations
			if wantMutations == "" {
				wantMutations = "[]"
			}
			if got := fmt.Sprint(inbox.mutations()); got != wantMutations {
				t.Errorf("GitHub mutations = %s, want %s", got, wantMutations)
			}
			if got := fmt.Sprint(inbox.perIssueGets); row.wantGets != "" && got != row.wantGets {
				t.Errorf("per-issue requests = %s, want %s", got, row.wantGets)
			}
			if written := readBoard(t, path) != before; written != row.wantWritten {
				t.Errorf("board.json written = %v, want %v", written, row.wantWritten)
			}
			if row.wantVerdicts != nil {
				if got := verdicts(t, caller); !reflect.DeepEqual(got, row.wantVerdicts) {
					t.Errorf("recorded verdicts = %v, want %v", got, row.wantVerdicts)
				}
			}
			if row.check != nil {
				row.check(t, b)
			}
		})
	}
}
