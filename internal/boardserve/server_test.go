// server_test.go drives the board server's handler in process, over a temp board built with git skipped.
// It covers the handler's checks and headers, its routes, its writes and its long poll.

package boardserve

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	// testHost is the Host every test request names, the loopback address of testPort.
	testHost  = "127.0.0.1:4321"
	testPort  = 4321
	testToken = "0123456789abcdef0123456789abcdef"
	// testAuth is the bearer header a test request carries unless the test removes it.
	testAuth = "Bearer " + testToken
	// testCurrent in a request's revision stands for the revision the board holds for the request's entry.
	testCurrent = "<current>"
	// runStatus is a run status, the form boardengine reads as held by a run.
	runStatus = "running · Worktree-Create"
	// waitLimit bounds how long a test waits for a handler it started in a goroutine.
	waitLimit = 5 * time.Second
)

var (
	testTypes  = []boardengine.Label{{Name: "bug"}, {Name: "enhancement"}}
	testLabels = []boardengine.Label{{Name: "undecided"}}
	testClock  = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
)

// writeAnswer is the envelope a write answers with.
type writeAnswer struct {
	OK    bool                   `json:"ok"`
	Error string                 `json:"error"`
	Entry *boardengine.ViewEntry `json:"entry"`
}

// TestServer drives the handler's checks and headers, its routes, its writes and its long poll.
func TestServer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	t.Run("ChecksRefuseFailedRequests", checksRefuseFailedRequests)
	t.Run("EveryAnswerCarriesTheHeaders", everyAnswerCarriesTheHeaders)
	t.Run("ServesThePage", servesThePage)
	t.Run("ServesTheProjection", servesTheProjection)
	t.Run("WritesMatchTheCLI", writesMatchTheCLI)
	t.Run("RefusesWritesAndChangesNothing", refusesWritesAndChangesNothing)
	t.Run("EditOfARunningTaskMatchesTheCLI", editOfARunningTaskMatchesTheCLI)
	t.Run("EditSavesTheRevisionTheCreateAnswered", editSavesTheRevisionTheCreateAnswered)
	t.Run("LongPollAnswersAsSpecified", longPollAnswersAsSpecified)
	t.Run("ServesListedFilesOnly", servesListedFilesOnly)
	t.Run("AcceptsAWriteFromItsOwnOrigin", acceptsAWriteFromItsOwnOrigin)
	t.Run("EditClearsDependsOn", editClearsDependsOn)
}

// acceptsAWriteFromItsOwnOrigin checks that a write carrying the server's own Origin is saved.
func acceptsAWriteFromItsOwnOrigin(t *testing.T) {
	t.Helper()
	board, boardPath := seededBoard(t)
	server := newServer(t, board, boardPath, time.Second)
	body, err := json.Marshal(writeRequest{Op: opDraft, Slug: "alpha", Revision: revisionOf(t, board, "alpha")})
	if err != nil {
		t.Fatalf("encode the write: %v", err)
	}
	request := newRequest(http.MethodPost, routeWrite, string(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "http://"+testHost)
	if recorder := serve(server, request); recorder.Code != http.StatusOK {
		t.Errorf("status = %d; want 200: %s", recorder.Code, recorder.Body.String())
	}
}

// editClearsDependsOn checks that an edit sending an empty depends_on list removes every dependency.
func editClearsDependsOn(t *testing.T) {
	t.Helper()
	board, boardPath := seededBoard(t, func(t *testing.T, board *boardengine.Board) {
		mustUpsert(t, board, map[string]any{"slug": "gamma", "depends_on": []string{"alpha"}})
	})
	server := newServer(t, board, boardPath, time.Second)
	recorder := post(t, server, writeRequest{Op: opEdit, Slug: "gamma", Revision: revisionOf(t, board, "gamma"),
		Fields: map[string]any{"depends_on": []string{}}})
	answer := decodeAnswer(t, recorder)
	if recorder.Code != http.StatusOK || answer.Entry == nil {
		t.Fatalf("status = %d, error %q; want 200 with an entry", recorder.Code, answer.Error)
	}
	if len(answer.Entry.DependsOn) != 0 {
		t.Errorf("depends_on = %v; want none", answer.Entry.DependsOn)
	}
}

// checksRefuseFailedRequests checks that each request failing a transport check is refused and changes nothing.
func checksRefuseFailedRequests(t *testing.T) {
	t.Helper()
	board, boardPath := seededBoard(t)
	server := newServer(t, board, boardPath, time.Second)
	before := readBoardFile(t, boardPath)
	validBody := `{"op":"draft","slug":"alpha","revision":"x","fields":{}}`
	tooLarge := strings.Repeat("a", maxBodyBytes+1)
	cases := []struct {
		name       string
		method     string
		target     string
		body       string
		mutate     func(*http.Request)
		wantStatus int
	}{
		{"wrong Host", http.MethodGet, routeBoard, "", func(r *http.Request) { r.Host = "evil.example:4321" }, http.StatusMisdirectedRequest},
		{"API without token", http.MethodGet, routeBoard, "", func(r *http.Request) { r.Header.Del("Authorization") }, http.StatusUnauthorized},
		{"API with wrong token", http.MethodGet, routeBoard, "", func(r *http.Request) { r.Header.Set("Authorization", "Bearer wrong") }, http.StatusUnauthorized},
		{"file without t", http.MethodGet, routeFile + "proposal-alpha.md", "", func(r *http.Request) { r.Header.Del("Authorization") }, http.StatusUnauthorized},
		{"file with wrong t", http.MethodGet, routeFile + "proposal-alpha.md?t=wrong", "", nil, http.StatusUnauthorized},
		{"write without JSON content type", http.MethodPost, routeWrite, validBody, nil, http.StatusUnsupportedMediaType},
		{"write with foreign origin", http.MethodPost, routeWrite, validBody, func(r *http.Request) {
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Origin", "http://evil.example")
		}, http.StatusForbidden},
		{"write above the body cap", http.MethodPost, routeWrite, tooLarge, func(r *http.Request) {
			r.Header.Set("Content-Type", "application/json")
		}, http.StatusRequestEntityTooLarge},
		{"write with GET", http.MethodGet, routeWrite, "", nil, http.StatusMethodNotAllowed},
		{"write that is not JSON", http.MethodPost, routeWrite, "not json", func(r *http.Request) {
			r.Header.Set("Content-Type", "application/json")
		}, http.StatusBadRequest},
		{"write with an unknown top-level key", http.MethodPost, routeWrite, `{"op":"draft","slug":"alpha","revison":"x"}`, func(r *http.Request) {
			r.Header.Set("Content-Type", "application/json")
		}, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := newRequest(tc.method, tc.target, tc.body)
			if tc.mutate != nil {
				tc.mutate(request)
			}
			recorder := serve(server, request)
			if recorder.Code != tc.wantStatus {
				t.Errorf("status = %d; want %d: %s", recorder.Code, tc.wantStatus, recorder.Body.String())
			}
			if !bytes.Equal(readBoardFile(t, boardPath), before) {
				t.Errorf("board.json changed by a refused request")
			}
		})
	}
}

// everyAnswerCarriesTheHeaders checks that every answer carries no-store and nosniff and no CORS header.
// Refusals and 404s are included.
func everyAnswerCarriesTheHeaders(t *testing.T) {
	t.Helper()
	board, boardPath := seededBoard(t)
	server := newServer(t, board, boardPath, time.Second)
	requests := []*http.Request{
		newRequest(http.MethodGet, routePage, ""),
		newRequest(http.MethodGet, routeBoard, ""),
		newRequest(http.MethodGet, "/api/none", ""),
		newRequest(http.MethodGet, routePage, ""),
	}
	requests[3].Host = "evil.example:4321"
	for _, request := range requests {
		recorder := serve(server, request)
		header := recorder.Header()
		if got := header.Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s %s: Cache-Control = %q; want no-store", request.Method, request.URL.Path, got)
		}
		if got := header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s %s: X-Content-Type-Options = %q; want nosniff", request.Method, request.URL.Path, got)
		}
		if got := header.Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("%s %s: Access-Control-Allow-Origin = %q; want none", request.Method, request.URL.Path, got)
		}
	}
}

// servesThePage checks that GET / answers the embedded page without a token.
// Its policy must allow the page's inline script and style by hash, and the page must hold each route's path.
func servesThePage(t *testing.T) {
	t.Helper()
	board, boardPath := seededBoard(t)
	server := newServer(t, board, boardPath, time.Second)
	request := httptest.NewRequest(http.MethodGet, "http://"+testHost+routePage, nil)
	recorder := serve(server, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET / status = %d; want 200", recorder.Code)
	}
	page := boardengine.ViewerPage()
	if recorder.Body.String() != page {
		t.Errorf("GET / body differs from ViewerPage()")
	}
	policy := recorder.Header().Get("Content-Security-Policy")
	if strings.Contains(policy, "'unsafe-inline'") {
		t.Errorf("policy %q allows 'unsafe-inline'", policy)
	}
	inline := regexp.MustCompile(`(?is)<(script|style)(\s[^>]*)?>(.*?)</(?:script|style)>`)
	found := 0
	for _, match := range inline.FindAllStringSubmatch(page, -1) {
		if strings.Contains(strings.ToLower(match[2]), "src=") {
			continue
		}
		found++
		digest := sha256.Sum256([]byte(match[3]))
		source := "'sha256-" + base64.StdEncoding.EncodeToString(digest[:]) + "'"
		if !strings.Contains(policy, source) {
			t.Errorf("policy %q lacks the hash of an inline %s element", policy, match[1])
		}
	}
	if found == 0 {
		t.Fatalf("the page holds no inline script or style to pin")
	}
	for _, directive := range []string{"default-src 'none';", "connect-src 'self';", "base-uri 'none';", "form-action 'none';", "frame-ancestors 'none'"} {
		if !strings.Contains(policy, directive) {
			t.Errorf("policy %q lacks %s", policy, directive)
		}
	}
	for _, route := range []string{routeBoard, routeWrite, routeFile} {
		if !strings.Contains(page, route) {
			t.Errorf("the page holds no %s route", route)
		}
	}
}

// servesTheProjection checks that GET /api/board returns, render time aside, the projection Board.View builds.
func servesTheProjection(t *testing.T) {
	t.Helper()
	board, boardPath := seededBoard(t)
	server := newServer(t, board, boardPath, time.Second)
	recorder := send(server, http.MethodGet, routeBoard, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /api/board status = %d; want 200: %s", recorder.Code, recorder.Body.String())
	}
	var answer struct {
		OK       bool                  `json:"ok"`
		Revision string                `json:"revision"`
		Board    boardengine.BoardView `json:"board"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatalf("decode the projection: %v", err)
	}
	want, err := board.View()
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	want.Rendered = ""
	answer.Board.Rendered = ""
	gotJSON, err := json.Marshal(answer.Board)
	if err != nil {
		t.Fatalf("encode the answer's projection: %v", err)
	}
	wantJSON, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("encode the view: %v", err)
	}
	if !bytes.Equal(gotJSON, wantJSON) {
		t.Errorf("projection differs from Board.View():\n got %s\nwant %s", gotJSON, wantJSON)
	}
	revision, err := boardengine.BoardRevision(boardPath)
	if err != nil {
		t.Fatalf("BoardRevision: %v", err)
	}
	if answer.Revision != revision {
		t.Errorf("revision = %q; want the board's %q", answer.Revision, revision)
	}
}

// writesMatchTheCLI checks that each page operation leaves board.json as the CLI's boardengine call leaves a twin.
func writesMatchTheCLI(t *testing.T) {
	t.Helper()
	cases := []struct {
		name    string
		request writeRequest
		direct  func(board *boardengine.Board) error
	}{
		{
			name:    "create",
			request: writeRequest{Op: opCreate, Slug: "delta", Fields: map[string]any{"kind": boardengine.KindTask, "title": "Delta", "labels": []string{"bug"}}},
			direct: func(board *boardengine.Board) error {
				_, err := board.UpsertTaskReporting(map[string]any{"slug": "delta", "kind": boardengine.KindTask, "title": "Delta", "labels": []string{"bug"}})
				return err
			},
		},
		{
			name:    "edit",
			request: writeRequest{Op: opEdit, Slug: "alpha", Revision: testCurrent, Fields: map[string]any{"title": "Alpha renamed"}},
			direct: func(board *boardengine.Board) error {
				_, err := board.UpsertTaskReporting(map[string]any{"slug": "alpha", "title": "Alpha renamed"})
				return err
			},
		},
		{
			name:    "release",
			request: writeRequest{Op: opRelease, Slug: "gamma", Revision: testCurrent},
			direct: func(board *boardengine.Board) error {
				_, err := board.SetStatusReleasingProject("gamma", nil)
				return err
			},
		},
		{
			name:    "promote",
			request: writeRequest{Op: opPromote, Slug: "beta", Revision: testCurrent},
			direct: func(board *boardengine.Board) error {
				_, err := board.PromoteTo("beta", "", nil)
				return err
			},
		},
		{
			name:    "draft",
			request: writeRequest{Op: opDraft, Slug: "alpha", Revision: testCurrent},
			direct: func(board *boardengine.Board) error {
				draft := boardengine.StatusDraft
				_, err := board.SetStatusReleasingProject("alpha", &draft)
				return err
			},
		},
		{
			name:    "undraft",
			request: writeRequest{Op: opUndraft, Slug: "gamma", Revision: testCurrent},
			direct: func(board *boardengine.Board) error {
				_, err := board.SetStatusReleasingProject("gamma", nil)
				return err
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			served, servedPath := seededBoard(t)
			twin, twinPath := seededBoard(t)
			server := newServer(t, served, servedPath, time.Second)
			request := tc.request
			if request.Revision == testCurrent {
				request.Revision = revisionOf(t, served, request.Slug)
			}
			recorder := post(t, server, request)
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d; want 200: %s", recorder.Code, recorder.Body.String())
			}
			if err := tc.direct(twin); err != nil {
				t.Fatalf("the CLI's write: %v", err)
			}
			if !bytes.Equal(readBoardFile(t, servedPath), readBoardFile(t, twinPath)) {
				t.Errorf("board.json differs from the CLI's write")
			}
		})
	}
}

// refusesWritesAndChangesNothing checks that each refused write answers its status and message.
// A stale refusal names the fresh entry where there is one, and every refusal leaves board.json as it was.
func refusesWritesAndChangesNothing(t *testing.T) {
	t.Helper()
	cases := []struct {
		name       string
		setups     []func(*testing.T, *boardengine.Board)
		request    writeRequest
		wantStatus int
		wantError  string
		wantEntry  bool
	}{
		{name: "draft of a task with a status", request: writeRequest{Op: opDraft, Slug: "gamma", Revision: testCurrent},
			wantStatus: http.StatusUnprocessableEntity, wantError: "draft takes a task with no status"},
		{name: "undraft of a task with no status", request: writeRequest{Op: opUndraft, Slug: "alpha", Revision: testCurrent},
			wantStatus: http.StatusUnprocessableEntity, wantError: "has no status"},
		{name: "undraft of a task in a run status", setups: []func(*testing.T, *boardengine.Board){setStatus("alpha", runStatus)},
			request: writeRequest{Op: opUndraft, Slug: "alpha", Revision: testCurrent}, wantStatus: http.StatusUnprocessableEntity,
			wantError: "held by a run"},
		{name: "undraft of a task in another status", setups: []func(*testing.T, *boardengine.Board){setStatus("alpha", "paused")},
			request: writeRequest{Op: opUndraft, Slug: "alpha", Revision: testCurrent}, wantStatus: http.StatusUnprocessableEntity,
			wantError: "undraft takes a draft task"},
		{name: "draft of a note", request: writeRequest{Op: opDraft, Slug: "beta", Revision: testCurrent},
			wantStatus: http.StatusUnprocessableEntity, wantError: "is a note"},
		{name: "undraft of a note", request: writeRequest{Op: opUndraft, Slug: "beta", Revision: testCurrent},
			wantStatus: http.StatusUnprocessableEntity, wantError: "is a note"},
		{name: "release of a task in a run status", setups: []func(*testing.T, *boardengine.Board){setStatus("alpha", runStatus)},
			request: writeRequest{Op: opRelease, Slug: "alpha", Revision: testCurrent}, wantStatus: http.StatusUnprocessableEntity,
			wantError: "lym board set-status"},
		{name: "release of a note", request: writeRequest{Op: opRelease, Slug: "beta", Revision: testCurrent},
			wantStatus: http.StatusUnprocessableEntity, wantError: "is a note"},
		{name: "promote of a task", request: writeRequest{Op: opPromote, Slug: "alpha", Revision: testCurrent},
			wantStatus: http.StatusUnprocessableEntity, wantError: "is a task already"},
		{name: "edit with an empty revision of an absent slug", request: writeRequest{Op: opEdit, Slug: "ghost"},
			wantStatus: http.StatusUnprocessableEntity, wantError: "carries no revision"},
		{name: "unknown op", request: writeRequest{Op: "remove", Slug: "alpha", Revision: testCurrent},
			wantStatus: http.StatusUnprocessableEntity, wantError: "unknown op"},
		{name: "unknown field", request: writeRequest{Op: opCreate, Slug: "delta", Fields: map[string]any{"priority": "high"}},
			wantStatus: http.StatusUnprocessableEntity, wantError: "is not one create takes"},
		{name: "edit with an older revision", request: writeRequest{Op: opEdit, Slug: "alpha", Revision: "0000", Fields: map[string]any{"title": "Late"}},
			wantStatus: http.StatusConflict, wantError: "changed since the page read it", wantEntry: true},
		{name: "release with an older revision", request: writeRequest{Op: opRelease, Slug: "gamma", Revision: "0000"},
			wantStatus: http.StatusConflict, wantError: "changed since the page read it", wantEntry: true},
		{name: "release of a removed entry", request: writeRequest{Op: opRelease, Slug: "ghost", Revision: "0000"},
			wantStatus: http.StatusConflict, wantError: "was removed since the page read it"},
		{name: "edit of a removed entry", request: writeRequest{Op: opEdit, Slug: "ghost", Revision: "0000", Fields: map[string]any{"title": "Late"}},
			wantStatus: http.StatusConflict, wantError: "was removed since the page read it"},
		{name: "create of an existing slug", request: writeRequest{Op: opCreate, Slug: "alpha", Fields: map[string]any{"kind": boardengine.KindTask, "title": "Again"}},
			wantStatus: http.StatusConflict, wantError: "already exists", wantEntry: true},
		{name: "promote with an older revision", request: writeRequest{Op: opPromote, Slug: "beta", Revision: "0000"},
			wantStatus: http.StatusConflict, wantError: "changed since the page read it", wantEntry: true},
		{name: "edit carrying status", request: writeRequest{Op: opEdit, Slug: "alpha", Revision: testCurrent, Fields: map[string]any{"status": "done"}},
			wantStatus: http.StatusUnprocessableEntity, wantError: "is not one edit takes"},
		{name: "release carrying a field", request: writeRequest{Op: opRelease, Slug: "gamma", Revision: testCurrent, Fields: map[string]any{"title": "Late"}},
			wantStatus: http.StatusUnprocessableEntity, wantError: "is not one release takes"},
		{name: "create of a project", request: writeRequest{Op: opCreate, Slug: "delta", Fields: map[string]any{"kind": boardengine.KindProject, "title": "Delta", "labels": []string{"bug"}}},
			wantStatus: http.StatusUnprocessableEntity, wantError: "lym board upsert"},
		{name: "edit of a project", setups: []func(*testing.T, *boardengine.Board){addProject},
			request: writeRequest{Op: opEdit, Slug: "lane", Revision: "0000", Fields: map[string]any{"title": "Late"}}, wantStatus: http.StatusUnprocessableEntity,
			wantError: "is a project"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			board, boardPath := seededBoard(t, tc.setups...)
			server := newServer(t, board, boardPath, time.Second)
			before := readBoardFile(t, boardPath)
			request := tc.request
			if request.Revision == testCurrent {
				request.Revision = revisionOf(t, board, request.Slug)
			}
			recorder := post(t, server, request)
			answer := decodeAnswer(t, recorder)
			if recorder.Code != tc.wantStatus {
				t.Errorf("status = %d; want %d: %s", recorder.Code, tc.wantStatus, recorder.Body.String())
			}
			if !strings.Contains(answer.Error, tc.wantError) {
				t.Errorf("error = %q; want it to contain %q", answer.Error, tc.wantError)
			}
			if (answer.Entry != nil) != tc.wantEntry {
				t.Errorf("entry present = %t; want %t", answer.Entry != nil, tc.wantEntry)
			}
			if !bytes.Equal(readBoardFile(t, boardPath), before) {
				t.Errorf("board.json changed by a refused write")
			}
		})
	}
}

// editOfARunningTaskMatchesTheCLI checks that an edit of a running task is refused with the CLI write's message.
func editOfARunningTaskMatchesTheCLI(t *testing.T) {
	t.Helper()
	board, boardPath := seededBoard(t, setStatus("alpha", runStatus))
	twin, _ := seededBoard(t, setStatus("alpha", runStatus))
	server := newServer(t, board, boardPath, time.Second)
	_, err := twin.UpsertTaskReporting(map[string]any{"slug": "alpha", "title": "Alpha renamed"})
	if err == nil {
		t.Fatalf("the CLI's write of a running task's title was not refused")
	}
	request := writeRequest{Op: opEdit, Slug: "alpha", Revision: revisionOf(t, board, "alpha"), Fields: map[string]any{"title": "Alpha renamed"}}
	answer := decodeAnswer(t, post(t, server, request))
	if answer.Error != err.Error() {
		t.Errorf("error = %q; want the CLI's %q", answer.Error, err.Error())
	}
}

// editSavesTheRevisionTheCreateAnswered checks that an edit carrying the revision a create answered is saved.
func editSavesTheRevisionTheCreateAnswered(t *testing.T) {
	t.Helper()
	board, boardPath := seededBoard(t)
	server := newServer(t, board, boardPath, time.Second)
	created := decodeAnswer(t, post(t, server, writeRequest{Op: opCreate, Slug: "epsilon", Fields: map[string]any{
		"kind": boardengine.KindTask, "title": "Epsilon", "labels": []string{"bug"},
	}}))
	if created.Entry == nil {
		t.Fatalf("create answered no entry: %q", created.Error)
	}
	recorder := post(t, server, writeRequest{Op: opEdit, Slug: "epsilon", Revision: created.Entry.Revision, Fields: map[string]any{"title": "Epsilon renamed"}})
	edited := decodeAnswer(t, recorder)
	if recorder.Code != http.StatusOK || edited.Entry == nil {
		t.Fatalf("edit status = %d, error %q; want 200 with an entry", recorder.Code, edited.Error)
	}
	if edited.Entry.Title != "Epsilon renamed" {
		t.Errorf("title = %q; want %q", edited.Entry.Title, "Epsilon renamed")
	}
}

// longPollAnswersAsSpecified checks that a long poll answers unchanged at its bound.
// A change during the wait answers the projection, and a drain answers a waiter unchanged at once.
func longPollAnswersAsSpecified(t *testing.T) {
	t.Helper()
	board, boardPath := seededBoard(t)

	quiet := newServer(t, board, boardPath, 20*time.Millisecond)
	recorder := send(quiet, http.MethodGet, routeBoard+"?after="+quiet.currentRevision(), "")
	if answer := decodeProjection(t, recorder); !answer.Unchanged {
		t.Errorf("a poll past its bound answered %s; want unchanged", recorder.Body.String())
	}

	emptyPath := t.TempDir()
	empty := newServer(t, newBoard(emptyPath), emptyPath, 20*time.Millisecond)
	recorder = send(empty, http.MethodGet, routeBoard+"?after=", "")
	if answer := decodeProjection(t, recorder); !answer.Unchanged {
		t.Errorf("a poll over a board with no board.json answered %s; want it held to its bound", recorder.Body.String())
	}

	waiting := newServer(t, board, boardPath, 10*time.Second)
	after := waiting.currentRevision()
	answers := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		answers <- send(waiting, http.MethodGet, routeBoard+"?after="+after, "")
	}()
	mustUpsert(t, board, map[string]any{"slug": "zeta", "kind": boardengine.KindTask, "title": "Zeta", "labels": []string{"bug"}})
	if err := waiting.BoardChanged(); err != nil {
		t.Fatalf("BoardChanged: %v", err)
	}
	changed := decodeProjection(t, receive(t, answers))
	if changed.Unchanged || changed.Revision == after || findEntry(changed.Board, "zeta") == nil {
		t.Errorf("a change during the wait answered %+v; want the new projection holding zeta", changed)
	}

	draining := newServer(t, board, boardPath, 10*time.Second)
	drained := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		drained <- send(draining, http.MethodGet, routeBoard+"?after="+draining.currentRevision(), "")
	}()
	draining.beginDrain()
	if answer := decodeProjection(t, receive(t, drained)); !answer.Unchanged {
		t.Errorf("a waiter reached by a drain answered %+v; want unchanged", answer)
	}
}

// servesListedFilesOnly checks that the file route serves each listed design and decision file,
// and answers not found for any other name.
func servesListedFilesOnly(t *testing.T) {
	t.Helper()
	board, boardPath := seededBoard(t, addProject, func(t *testing.T, board *boardengine.Board) {
		if err := board.StoreDecisionRecord("alpha", []byte("Alpha record.\n")); err != nil {
			t.Fatalf("StoreDecisionRecord: %v", err)
		}
	})
	server := newServer(t, board, boardPath, time.Second)
	for _, listed := range []string{"proposal-alpha.md", "proposal-lane.md", boardengine.DecisionFileName("alpha")} {
		want, err := os.ReadFile(filepath.Join(boardPath, listed))
		if err != nil {
			t.Fatalf("read %s: %v", listed, err)
		}
		recorder := send(server, http.MethodGet, routeFile+listed+"?t="+testToken, "")
		if recorder.Code != http.StatusOK {
			t.Errorf("GET %s status = %d; want 200", listed, recorder.Code)
		}
		if !bytes.Equal(recorder.Body.Bytes(), want) {
			t.Errorf("the file route served different bytes for %s", listed)
		}
	}
	for _, name := range []string{"nope.md", "a/b.md"} {
		recorder := send(server, http.MethodGet, routeFile+name+"?t="+testToken, "")
		if recorder.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d; want 404", name, recorder.Code)
		}
	}
}

// seededBoard returns a board over a new temp directory, with each setup applied after the seed.
// The seed is alpha, a released task with a body; beta, a note; and gamma, a draft task.
func seededBoard(t *testing.T, setups ...func(*testing.T, *boardengine.Board)) (*boardengine.Board, string) {
	t.Helper()
	boardPath := t.TempDir()
	board := newBoard(boardPath)
	mustUpsert(t, board, map[string]any{"slug": "alpha", "kind": boardengine.KindTask, "title": "Alpha", "labels": []string{"bug"}, "body": "Alpha body."})
	mustUpsert(t, board, map[string]any{"slug": "beta", "kind": boardengine.KindNote, "title": "Beta", "labels": []string{"enhancement"}})
	mustUpsert(t, board, map[string]any{"slug": "gamma", "kind": boardengine.KindTask, "title": "Gamma", "labels": []string{"bug"}})
	// A new task is created in draft, so alpha is released here and gamma keeps that status.
	if _, err := board.SetStatusReleasingProject("alpha", nil); err != nil {
		t.Fatalf("release alpha: %v", err)
	}
	for _, setup := range setups {
		setup(t, board)
	}
	return board, boardPath
}

// addProject is a setup that adds the project lane, which has a body and so a design file.
func addProject(t *testing.T, board *boardengine.Board) {
	t.Helper()
	mustUpsert(t, board, map[string]any{"slug": "lane", "kind": boardengine.KindProject, "title": "Lane", "labels": []string{"bug"}, "body": "Lane design."})
}

// setStatus returns a setup that gives the task slug the status.
func setStatus(slug, status string) func(*testing.T, *boardengine.Board) {
	return func(t *testing.T, board *boardengine.Board) {
		t.Helper()
		if _, err := board.SetStatusReleasingProject(slug, &status); err != nil {
			t.Fatalf("set %s's status to %q: %v", slug, status, err)
		}
	}
}

// newBoard returns a board over boardPath with git skipped and a fixed clock.
func newBoard(boardPath string) *boardengine.Board {
	return boardengine.New(boardengine.Config{
		Path:         boardPath,
		Readme:       "Home.md",
		DesignPrefix: "proposal-",
		Types:        testTypes,
		Labels:       testLabels,
		SkipGit:      true,
		Clock:        func() time.Time { return testClock },
	})
}

// newServer returns a server over board, with the test token and port and the given long poll bound.
func newServer(t *testing.T, board *boardengine.Board, boardPath string, bound time.Duration) *Server {
	t.Helper()
	server, err := NewServer(ServerConfig{
		Board:         board,
		BoardPath:     boardPath,
		Token:         testToken,
		Port:          testPort,
		LongPollBound: bound,
		Now:           func() time.Time { return testClock },
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return server
}

// newRequest builds a request for target on the test host, carrying the test token.
func newRequest(method, target, body string) *http.Request {
	request := httptest.NewRequest(method, "http://"+testHost+target, strings.NewReader(body))
	request.Header.Set("Authorization", testAuth)
	return request
}

// serve runs request through server and returns what it answered.
func serve(server *Server, request *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	return recorder
}

// send runs one request with the test host and token through server.
func send(server *Server, method, target, body string) *httptest.ResponseRecorder {
	return serve(server, newRequest(method, target, body))
}

// post sends a write as JSON, with the content type a page sends.
func post(t *testing.T, server *Server, write writeRequest) *httptest.ResponseRecorder {
	t.Helper()
	data, err := json.Marshal(write)
	if err != nil {
		t.Fatalf("encode the write: %v", err)
	}
	request := newRequest(http.MethodPost, routeWrite, string(data))
	request.Header.Set("Content-Type", "application/json")
	return serve(server, request)
}

// decodeAnswer decodes a write's answer.
func decodeAnswer(t *testing.T, recorder *httptest.ResponseRecorder) writeAnswer {
	t.Helper()
	var answer writeAnswer
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatalf("decode the answer %q: %v", recorder.Body.String(), err)
	}
	return answer
}

// projectionAnswer is the envelope a projection poll answers with.
type projectionAnswer struct {
	Unchanged bool                  `json:"unchanged"`
	Revision  string                `json:"revision"`
	Board     boardengine.BoardView `json:"board"`
}

// decodeProjection decodes a projection poll's answer.
func decodeProjection(t *testing.T, recorder *httptest.ResponseRecorder) projectionAnswer {
	t.Helper()
	var answer projectionAnswer
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatalf("decode the projection %q: %v", recorder.Body.String(), err)
	}
	return answer
}

// receive returns the next answer from answers, failing the test if none comes within waitLimit.
func receive(t *testing.T, answers <-chan *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	t.Helper()
	select {
	case recorder := <-answers:
		return recorder
	case <-time.After(waitLimit):
		t.Fatalf("no answer within %s", waitLimit)
		return nil
	}
}

// mustUpsert writes fields through the board's upsert and fails the test on a refusal.
func mustUpsert(t *testing.T, board *boardengine.Board, fields map[string]any) {
	t.Helper()
	if _, err := board.UpsertTaskReporting(fields); err != nil {
		t.Fatalf("upsert %v: %v", fields["slug"], err)
	}
}

// revisionOf returns the revision the board's view holds for slug.
func revisionOf(t *testing.T, board *boardengine.Board, slug string) string {
	t.Helper()
	view, err := board.View()
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	entry := findEntry(view, slug)
	if entry == nil {
		t.Fatalf("entry %q is not on the board", slug)
	}
	return entry.Revision
}

// readBoardFile returns the bytes of board.json under boardPath.
func readBoardFile(t *testing.T, boardPath string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(boardPath, "board.json"))
	if err != nil {
		t.Fatalf("read board.json: %v", err)
	}
	return data
}
