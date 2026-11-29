// server_test.go pins the board server's refusals, routes, writes, long poll and file route, driven in process.

package boardserve

import (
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

// The test server's address and token.
const (
	testPort  = 4321
	testHost  = "127.0.0.1:4321"
	testToken = "test-token-0123456789abcdef"
)

// testClock stamps every entry the tests write, so two boards written the same way hold the same bytes.
var testClock = func() time.Time { return time.Date(2026, time.November, 1, 9, 0, 0, 0, time.UTC) }

// testInlineScript and testInlineStyle find the page's inline elements, which carry no src attribute.
var (
	testInlineScript = regexp.MustCompile(`(?s)<script>(.*?)</script>`)
	testInlineStyle  = regexp.MustCompile(`(?s)<style>(.*?)</style>`)
)

// answer is the envelope the server answers with.
type answer struct {
	OK    bool                   `json:"ok"`
	Error string                 `json:"error"`
	Entry *boardengine.ViewEntry `json:"entry"`
}

// opCase is one write the server runs, with the CLI verb's call that must leave the same board.
type opCase struct {
	name    string
	op      string
	slug    string
	fields  map[string]any
	prepare func(t *testing.T, board *boardengine.Board)
	cli     func(board *boardengine.Board) error
}

// refusedWrite is one write the server refuses, with the status and the words its answer holds.
type refusedWrite struct {
	name       string
	prepare    func(t *testing.T, board *boardengine.Board)
	body       string
	op         string
	slug       string
	fields     map[string]any
	noRevision bool
	status     int
	phrase     string
}

// TestServer drives the board server in process through ServeHTTP.
func TestServer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("RefusalsChangeNothing", refusalsChangeNothing)
	t.Run("PageServesTheEmbeddedPage", pageServesTheEmbeddedPage)
	t.Run("BoardMatchesView", boardMatchesView)
	t.Run("OpsMatchTheCLIVerbs", opsMatchTheCLIVerbs)
	t.Run("SameOriginWriteIsAccepted", sameOriginWriteIsAccepted)
	t.Run("RefusedWritesChangeNothing", refusedWritesChangeNothing)
	t.Run("CreateOfExistingSlugIsConflict", createOfExistingSlugIsConflict)
	t.Run("OlderRevisionIsConflict", olderRevisionIsConflict)
	t.Run("ReleaseOfRemovedEntryIsConflictWithNullEntry", releaseOfRemovedEntryIsConflictWithNullEntry)
	t.Run("AnsweredRevisionIsAccepted", answeredRevisionIsAccepted)
	t.Run("UnchangedAtBound", unchangedAtBound)
	t.Run("ChangeWakesWaiter", changeWakesWaiter)
	t.Run("DrainAnswersAtOnce", drainAnswersAtOnce)
	t.Run("FileRoute", fileRoute)
}

// refusalsChangeNothing checks that each transport refusal and unknown route answers its status with the headers,
// and that none of them touches board.json.
func refusalsChangeNothing(t *testing.T) {
	t.Parallel()
	board, dir := newBoard(t)
	server := newServer(t, board, dir, time.Second)
	before := boardJSON(t, dir)
	const edit = `{"op":"edit","slug":"alpha","revision":"x","fields":{"title":"Changed"}}`
	oversized := `{"op":"edit","slug":"alpha","revision":"x","fields":{"title":"` + strings.Repeat("a", maxBodyBytes) + `"}}`
	refusals := []struct {
		name    string
		host    string
		method  string
		target  string
		body    string
		headers map[string]string
		status  int
	}{
		{name: "WrongHost", host: "evil.example:4321", method: http.MethodGet, target: "/api/board", headers: bearer(),
			status: http.StatusMisdirectedRequest},
		{name: "APIWithoutToken", method: http.MethodGet, target: "/api/board", status: http.StatusUnauthorized},
		{name: "APIWithWrongToken", method: http.MethodGet, target: "/api/board",
			headers: map[string]string{"Authorization": "Bearer wrong"}, status: http.StatusUnauthorized},
		{name: "FileWithoutToken", method: http.MethodGet, target: "/file/proposal-alpha.md", status: http.StatusUnauthorized},
		{name: "FileWithWrongToken", method: http.MethodGet, target: "/file/proposal-alpha.md?t=wrong",
			status: http.StatusUnauthorized},
		{name: "WriteWithoutJSONContentType", method: http.MethodPost, target: "/api/write", body: edit, headers: bearer(),
			status: http.StatusUnsupportedMediaType},
		{name: "WriteWithForeignOrigin", method: http.MethodPost, target: "/api/write", body: edit,
			headers: withHeader(jsonWrite(), "Origin", "http://evil.example"), status: http.StatusForbidden},
		{name: "WriteAboveTheCap", method: http.MethodPost, target: "/api/write", body: oversized, headers: jsonWrite(),
			status: http.StatusRequestEntityTooLarge},
		{name: "UnknownRoute", method: http.MethodGet, target: "/nowhere", status: http.StatusNotFound},
	}
	for _, refusal := range refusals {
		t.Run(refusal.name, func(t *testing.T) {
			recorder := serve(server, refusal.host, refusal.method, refusal.target, refusal.body, refusal.headers)
			if recorder.Code != refusal.status {
				t.Errorf("status = %d; want %d: %s", recorder.Code, refusal.status, recorder.Body.String())
			}
			assertHeaders(t, recorder)
			if got := boardJSON(t, dir); got != before {
				t.Errorf("board.json changed under a refused request")
			}
		})
	}
}

// pageServesTheEmbeddedPage checks GET / needs no token and returns the embedded page.
// The policy denies by default, connects only to itself and hashes the page's inline elements,
// and the page holds each API and file route path.
func pageServesTheEmbeddedPage(t *testing.T) {
	t.Parallel()
	board, dir := newBoard(t)
	server := newServer(t, board, dir, time.Second)
	recorder := serve(server, "", http.MethodGet, "/", "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET / status = %d; want 200", recorder.Code)
	}
	assertHeaders(t, recorder)
	page := recorder.Body.String()
	if page != boardengine.ViewerPage() {
		t.Errorf("GET / body differs from boardengine.ViewerPage()")
	}
	policy := recorder.Header().Get("Content-Security-Policy")
	if strings.Contains(policy, "unsafe-inline") {
		t.Errorf("policy %q allows unsafe-inline", policy)
	}
	for name, want := range map[string]string{"default-src": "'none'", "connect-src": "'self'"} {
		if got := policyDirective(policy, name); got != want {
			t.Errorf("%s = %q; want %q", name, got, want)
		}
	}
	if got, want := policyDirective(policy, "script-src"), sourceList(page, testInlineScript); got != want {
		t.Errorf("script-src = %q; want %q", got, want)
	}
	if got, want := policyDirective(policy, "style-src"), sourceList(page, testInlineStyle); got != want {
		t.Errorf("style-src = %q; want %q", got, want)
	}
	for _, path := range []string{routeBoard, routeWrite, routeFile} {
		if !strings.Contains(page, path) {
			t.Errorf("the page does not hold the route path %q", path)
		}
	}
}

// boardMatchesView checks GET /api/board carries the projection Board.View builds over the same board.
func boardMatchesView(t *testing.T) {
	t.Parallel()
	board, dir := newBoard(t)
	server := newServer(t, board, dir, time.Second)
	recorder := serve(server, "", http.MethodGet, "/api/board", "", bearer())
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /api/board status = %d; want 200: %s", recorder.Code, recorder.Body.String())
	}
	assertHeaders(t, recorder)
	var body struct {
		Board json.RawMessage `json:"board"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode the answer: %v", err)
	}
	view, err := board.View()
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	want, err := json.Marshal(view)
	if err != nil {
		t.Fatalf("encode the view: %v", err)
	}
	if string(body.Board) != string(want) {
		t.Errorf("board = %s; want the projection Board.View builds: %s", body.Board, want)
	}
}

// opsMatchTheCLIVerbs checks each operation leaves board.json as the CLI verb's call leaves a twin board.
// Each operation also answers the entry's fresh projection.
func opsMatchTheCLIVerbs(t *testing.T) {
	t.Parallel()
	cases := []opCase{
		{
			name:   "Create",
			op:     opCreate,
			slug:   "gamma",
			fields: map[string]any{"title": "Gamma", "labels": []string{"bug"}},
			cli: func(board *boardengine.Board) error {
				_, err := board.UpsertTaskReporting(map[string]any{"slug": "gamma", "title": "Gamma", "labels": []string{"bug"}})
				return err
			},
		},
		{
			name:   "Edit",
			op:     opEdit,
			slug:   "alpha",
			fields: map[string]any{"title": "Alpha edited"},
			cli: func(board *boardengine.Board) error {
				_, err := board.UpsertTaskReporting(map[string]any{"slug": "alpha", "title": "Alpha edited"})
				return err
			},
		},
		{
			name: "Release",
			op:   opRelease,
			slug: "alpha",
			cli: func(board *boardengine.Board) error {
				_, err := board.SetStatusReleasingProject("alpha", nil)
				return err
			},
		},
		{
			name: "Promote",
			op:   opPromote,
			slug: "beta",
			cli: func(board *boardengine.Board) error {
				_, err := board.PromoteTo("beta", "", nil)
				return err
			},
		},
		{
			name:    "Draft",
			op:      opDraft,
			slug:    "alpha",
			prepare: releaseAlpha,
			cli: func(board *boardengine.Board) error {
				draft := boardengine.StatusDraft
				_, err := board.SetStatusReleasingProject("alpha", &draft)
				return err
			},
		},
		{
			name: "Undraft",
			op:   opUndraft,
			slug: "alpha",
			cli: func(board *boardengine.Board) error {
				_, err := board.SetStatusReleasingProject("alpha", nil)
				return err
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			served, servedDir := newBoard(t)
			cliBoard, cliDir := newBoard(t)
			if c.prepare != nil {
				c.prepare(t, served)
				c.prepare(t, cliBoard)
			}
			server := newServer(t, served, servedDir, time.Second)
			body := writeBody(t, c.op, c.slug, c.fields, currentRevision(t, served, c.slug))
			recorder := serve(server, "", http.MethodPost, "/api/write", body, jsonWrite())
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d; want 200: %s", recorder.Code, recorder.Body.String())
			}
			assertHeaders(t, recorder)
			if entry := decodeAnswer(t, recorder).Entry; entry == nil || entry.Slug != c.slug {
				t.Errorf("answer entry = %+v; want the fresh entry %q", entry, c.slug)
			}
			if err := c.cli(cliBoard); err != nil {
				t.Fatalf("the CLI's call: %v", err)
			}
			if got, want := boardJSON(t, servedDir), boardJSON(t, cliDir); got != want {
				t.Errorf("board.json after the write:\n%s\nwant the CLI's board:\n%s", got, want)
			}
		})
	}
}

// sameOriginWriteIsAccepted checks a write that names the server's own origin is saved.
func sameOriginWriteIsAccepted(t *testing.T) {
	t.Parallel()
	board, dir := newBoard(t)
	server := newServer(t, board, dir, time.Second)
	body := writeBody(t, opEdit, "alpha", map[string]any{"title": "Edited"}, currentRevision(t, board, "alpha"))
	recorder := serve(server, "", http.MethodPost, "/api/write", body, withHeader(jsonWrite(), "Origin", "http://127.0.0.1:4321"))
	if recorder.Code != http.StatusOK {
		t.Errorf("status = %d; want 200: %s", recorder.Code, recorder.Body.String())
	}
}

// refusedWritesChangeNothing checks each refused write answers its status with its words and writes nothing.
func refusedWritesChangeNothing(t *testing.T) {
	t.Parallel()
	rows := []refusedWrite{
		{name: "DraftOfTaskWithStatus", op: opDraft, slug: "alpha", status: http.StatusUnprocessableEntity,
			phrase: "draft takes a task with no status"},
		{name: "UndraftOfTaskWithNoStatus", prepare: releaseAlpha, op: opUndraft, slug: "alpha",
			status: http.StatusUnprocessableEntity, phrase: "has no status, so it is released already"},
		{name: "UndraftOfRunHeldTask", prepare: holdAlphaByRun, op: opUndraft, slug: "alpha",
			status: http.StatusUnprocessableEntity, phrase: "is held by a run"},
		{name: "UndraftOfOtherStatus", prepare: setAlphaActive, op: opUndraft, slug: "alpha",
			status: http.StatusUnprocessableEntity, phrase: "undraft takes a draft task"},
		{name: "DraftOfNote", op: opDraft, slug: "beta", status: http.StatusUnprocessableEntity, phrase: "takes a task"},
		{name: "ReleaseOfNote", op: opRelease, slug: "beta", status: http.StatusUnprocessableEntity, phrase: "takes a task"},
		{name: "ReleaseOfRunHeldTask", prepare: holdAlphaByRun, op: opRelease, slug: "alpha",
			status: http.StatusUnprocessableEntity, phrase: "lym board set-status"},
		{name: "PromoteOfTask", op: opPromote, slug: "alpha", status: http.StatusUnprocessableEntity,
			phrase: "is a task already"},
		{name: "EditOfRunHeldTask", prepare: holdAlphaByRun, op: opEdit, slug: "alpha",
			fields: map[string]any{"title": "Renamed"}, status: http.StatusUnprocessableEntity, phrase: "is held by a run"},
		{name: "EditWithoutRevisionOfAbsentSlug", op: opEdit, slug: "zeta", noRevision: true,
			fields: map[string]any{"title": "Zeta"}, status: http.StatusUnprocessableEntity, phrase: "carries no revision"},
		{name: "UnknownOp", op: "remove", slug: "alpha", status: http.StatusUnprocessableEntity, phrase: "unknown op"},
		{name: "UnknownField", op: opCreate, slug: "delta", fields: map[string]any{"status": "done"},
			status: http.StatusUnprocessableEntity, phrase: "is not one of the create fields"},
		{name: "UnknownRequestKey", body: `{"op":"edit","slug":"alpha","revision":"x","extra":1}`,
			status: http.StatusBadRequest, phrase: "unknown key"},
		{name: "CreateOfProject", op: opCreate, slug: "delta", fields: map[string]any{"kind": "project", "title": "Delta"},
			status: http.StatusUnprocessableEntity, phrase: "creates a task or a note"},
		{name: "EditOfProject", prepare: addProject, body: `{"op":"edit","slug":"gamma","revision":"x","fields":{"title":"Renamed"}}`,
			status: http.StatusUnprocessableEntity, phrase: "is a project"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			board, dir := newBoard(t)
			if row.prepare != nil {
				row.prepare(t, board)
			}
			before := boardJSON(t, dir)
			body := row.body
			if body == "" {
				revision := ""
				if !row.noRevision {
					revision = currentRevision(t, board, row.slug)
				}
				body = writeBody(t, row.op, row.slug, row.fields, revision)
			}
			server := newServer(t, board, dir, time.Second)
			recorder := serve(server, "", http.MethodPost, "/api/write", body, jsonWrite())
			checkRefusal(t, recorder, row.status, row.phrase)
			assertHeaders(t, recorder)
			if got := boardJSON(t, dir); got != before {
				t.Errorf("board.json changed under a refused write")
			}
		})
	}
}

// createOfExistingSlugIsConflict checks a create of a held slug answers 409 with the existing entry.
func createOfExistingSlugIsConflict(t *testing.T) {
	t.Parallel()
	board, dir := newBoard(t)
	server := newServer(t, board, dir, time.Second)
	before := boardJSON(t, dir)
	recorder := serve(server, "", http.MethodPost, "/api/write",
		writeBody(t, opCreate, "alpha", map[string]any{"title": "Again"}, ""), jsonWrite())
	answered := checkRefusal(t, recorder, http.StatusConflict, "already exists")
	if answered.Entry == nil || answered.Entry.Slug != "alpha" {
		t.Errorf("entry = %+v; want the existing alpha", answered.Entry)
	}
	if got := boardJSON(t, dir); got != before {
		t.Errorf("board.json changed under a refused create")
	}
}

// olderRevisionIsConflict checks a write at a replaced revision answers 409 with the fresh entry and writes nothing.
func olderRevisionIsConflict(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name   string
		op     string
		slug   string
		fields map[string]any
	}{
		{"Edit", opEdit, "alpha", map[string]any{"title": "Stale"}},
		{"Release", opRelease, "alpha", nil},
		{"Promote", opPromote, "beta", nil},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			board, dir := newBoard(t)
			server := newServer(t, board, dir, time.Second)
			older := currentRevision(t, board, row.slug)
			if _, err := board.UpsertTaskReporting(map[string]any{"slug": row.slug, "title": "Second"}); err != nil {
				t.Fatalf("edit %s: %v", row.slug, err)
			}
			before := boardJSON(t, dir)
			recorder := serve(server, "", http.MethodPost, "/api/write", writeBody(t, row.op, row.slug, row.fields, older), jsonWrite())
			answered := checkRefusal(t, recorder, http.StatusConflict, "changed since the page read it")
			if fresh := currentRevision(t, board, row.slug); answered.Entry == nil || answered.Entry.Revision != fresh {
				t.Errorf("entry = %+v; want the fresh %s at revision %s", answered.Entry, row.slug, fresh)
			}
			if got := boardJSON(t, dir); got != before {
				t.Errorf("board.json changed under a stale %s", row.op)
			}
		})
	}
}

// releaseOfRemovedEntryIsConflictWithNullEntry checks a release of a removed entry answers 409 with no entry.
func releaseOfRemovedEntryIsConflictWithNullEntry(t *testing.T) {
	t.Parallel()
	board, dir := newBoard(t)
	server := newServer(t, board, dir, time.Second)
	older := currentRevision(t, board, "alpha")
	if err := board.RemoveTask("alpha"); err != nil {
		t.Fatalf("RemoveTask: %v", err)
	}
	recorder := serve(server, "", http.MethodPost, "/api/write", writeBody(t, opRelease, "alpha", nil, older), jsonWrite())
	answered := checkRefusal(t, recorder, http.StatusConflict, "was removed since the page read it")
	if answered.Entry != nil {
		t.Errorf("entry = %+v; want null for a removed entry", answered.Entry)
	}
}

// answeredRevisionIsAccepted checks an edit carrying the revision the previous write answered is saved.
func answeredRevisionIsAccepted(t *testing.T) {
	t.Parallel()
	board, dir := newBoard(t)
	server := newServer(t, board, dir, time.Second)
	first := serve(server, "", http.MethodPost, "/api/write",
		writeBody(t, opEdit, "alpha", map[string]any{"title": "First"}, currentRevision(t, board, "alpha")), jsonWrite())
	if first.Code != http.StatusOK {
		t.Fatalf("first edit status = %d; want 200: %s", first.Code, first.Body.String())
	}
	entry := decodeAnswer(t, first).Entry
	if entry == nil {
		t.Fatalf("first edit answered no entry")
	}
	second := serve(server, "", http.MethodPost, "/api/write",
		writeBody(t, opEdit, "alpha", map[string]any{"title": "Second"}, entry.Revision), jsonWrite())
	if second.Code != http.StatusOK {
		t.Errorf("second edit status = %d; want 200: %s", second.Code, second.Body.String())
	}
}

// unchangedAtBound checks a long poll at the current revision answers "unchanged" once its bound passes.
func unchangedAtBound(t *testing.T) {
	t.Parallel()
	board, dir := newBoard(t)
	server := newServer(t, board, dir, 10*time.Millisecond)
	revision := boardRevision(t, dir)
	recorder := serve(server, "", http.MethodGet, "/api/board?after="+revision, "", bearer())
	var body struct {
		Unchanged bool   `json:"unchanged"`
		Revision  string `json:"revision"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode the answer: %v", err)
	}
	if recorder.Code != http.StatusOK || !body.Unchanged || body.Revision != revision {
		t.Errorf("answer = %d %s; want unchanged at revision %s", recorder.Code, recorder.Body.String(), revision)
	}
}

// changeWakesWaiter checks a long poll waiting at the current revision answers the new projection once the board changes.
func changeWakesWaiter(t *testing.T) {
	t.Parallel()
	board, dir := newBoard(t)
	server := newServer(t, board, dir, 30*time.Second)
	before := boardRevision(t, dir)
	answered := make(chan *httptest.ResponseRecorder)
	go func() {
		answered <- serve(server, "", http.MethodGet, "/api/board?after="+before, "", bearer())
	}()
	if _, err := board.UpsertTaskReporting(map[string]any{"slug": "gamma", "title": "Gamma", "labels": []string{"bug"}}); err != nil {
		t.Fatalf("create gamma: %v", err)
	}
	after := boardRevision(t, dir)
	if _, err := server.refreshRevision(); err != nil {
		t.Fatalf("refreshRevision: %v", err)
	}
	recorder := <-answered
	var body struct {
		Unchanged bool                  `json:"unchanged"`
		Revision  string                `json:"revision"`
		Board     boardengine.BoardView `json:"board"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode the answer: %v", err)
	}
	if body.Unchanged || body.Revision != after {
		t.Errorf("answer unchanged %v at revision %q; want the projection at revision %q", body.Unchanged, body.Revision, after)
	}
	if !hasEntry(body.Board, "gamma") {
		t.Errorf("the projection holds no entry gamma")
	}
}

// drainAnswersAtOnce checks a long poll answers "unchanged" at once while the server drains.
func drainAnswersAtOnce(t *testing.T) {
	t.Parallel()
	board, dir := newBoard(t)
	server := newServer(t, board, dir, 30*time.Second)
	revision := boardRevision(t, dir)
	server.beginDrain()
	recorder := serve(server, "", http.MethodGet, "/api/board?after="+revision, "", bearer())
	var body struct {
		Unchanged bool `json:"unchanged"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode the answer: %v", err)
	}
	if recorder.Code != http.StatusOK || !body.Unchanged {
		t.Errorf("answer = %d %s; want unchanged at once", recorder.Code, recorder.Body.String())
	}
}

// fileRoute checks GET /file/<name> serves each listed design and decision file and answers 404 for any other name.
func fileRoute(t *testing.T) {
	t.Parallel()
	board, dir := newBoard(t)
	addProject(t, board)
	if err := board.StoreDecisionRecord("alpha", []byte("Alpha record.\n")); err != nil {
		t.Fatalf("StoreDecisionRecord: %v", err)
	}
	server := newServer(t, board, dir, time.Second)
	view, err := board.View()
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	listed := map[string]string{"entry design": designFileOf(view, "alpha")}
	for _, entry := range view.Entries {
		if entry.Slug == "alpha" {
			listed["decision"] = entry.DecisionFile
		}
	}
	for _, project := range view.Projects {
		if project.Slug == "gamma" {
			listed["project design"] = project.DesignFile
		}
	}
	for _, kind := range []string{"entry design", "decision", "project design"} {
		name := listed[kind]
		if name == "" {
			t.Fatalf("the board lists no %s file", kind)
		}
		recorder := serve(server, "", http.MethodGet, "/file/"+name+"?t="+testToken, "", nil)
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET /file/%s status = %d; want 200", name, recorder.Code)
		}
		assertHeaders(t, recorder)
		want, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if recorder.Body.String() != string(want) {
			t.Errorf("GET /file/%s body differs from the file on disk", name)
		}
		if got := recorder.Header().Get("Content-Type"); got != "text/plain; charset=utf-8" {
			t.Errorf("Content-Type = %q; want text/plain; charset=utf-8", got)
		}
	}
	for _, target := range []string{"/file/unlisted.md?t=" + testToken, "/file/a/b.md?t=" + testToken} {
		refused := serve(server, "", http.MethodGet, target, "", nil)
		if refused.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d; want 404", target, refused.Code)
		}
		assertHeaders(t, refused)
	}
}

// newBoard returns a board in its own directory, seeded with the task alpha, which has a body, and the note beta.
// Both carry the type label bug.
func newBoard(t *testing.T) (*boardengine.Board, string) {
	t.Helper()
	dir := t.TempDir()
	board := boardengine.New(boardengine.Config{
		Path:         dir,
		Readme:       "Home.md",
		DesignPrefix: "proposal-",
		Types:        []boardengine.Label{{Name: "bug"}},
		SkipGit:      true,
		Clock:        testClock,
	})
	seeds := []map[string]any{
		{"slug": "alpha", "kind": "task", "title": "Alpha", "labels": []string{"bug"}, "body": "Alpha body."},
		{"slug": "beta", "kind": "note", "title": "Beta", "labels": []string{"bug"}},
	}
	for _, fields := range seeds {
		if _, err := board.UpsertTaskReporting(fields); err != nil {
			t.Fatalf("seed %v: %v", fields["slug"], err)
		}
	}
	return board, dir
}

// newServer returns a server over board, with the test's address, token and clock and the poll bound given.
func newServer(t *testing.T, board *boardengine.Board, dir string, pollBound time.Duration) *Server {
	t.Helper()
	server, err := NewServer(ServerConfig{
		Board:     board,
		BoardPath: dir,
		Token:     testToken,
		Port:      testPort,
		PollBound: pollBound,
		Now:       testClock,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return server
}

// serve sends one request to server and returns the recorded response.
// Host is the server's address unless host is given, and headers are the request's headers beyond Host.
func serve(server *Server, host, method, target, body string, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	request.Host = testHost
	if host != "" {
		request.Host = host
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	return recorder
}

// bearer returns the headers of an API request that carries the token.
func bearer() map[string]string {
	return map[string]string{"Authorization": bearerScheme + testToken}
}

// jsonWrite returns the headers of a write request that carries the token and a JSON body.
func jsonWrite() map[string]string {
	headers := bearer()
	headers["Content-Type"] = "application/json"
	return headers
}

// withHeader returns headers with name set to value.
func withHeader(headers map[string]string, name, value string) map[string]string {
	headers[name] = value
	return headers
}

// writeBody encodes a write request for op on slug at revision.
func writeBody(t *testing.T, op, slug string, fields map[string]any, revision string) string {
	t.Helper()
	data, err := json.Marshal(map[string]any{"op": op, "slug": slug, "revision": revision, "fields": fields})
	if err != nil {
		t.Fatalf("encode the write: %v", err)
	}
	return string(data)
}

// decodeAnswer decodes the envelope recorder holds.
func decodeAnswer(t *testing.T, recorder *httptest.ResponseRecorder) answer {
	t.Helper()
	var decoded answer
	if err := json.Unmarshal(recorder.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode the answer %q: %v", recorder.Body.String(), err)
	}
	return decoded
}

// checkRefusal checks the answer's status and that its error holds phrase, and returns the decoded answer.
func checkRefusal(t *testing.T, recorder *httptest.ResponseRecorder, status int, phrase string) answer {
	t.Helper()
	if recorder.Code != status {
		t.Fatalf("status = %d; want %d: %s", recorder.Code, status, recorder.Body.String())
	}
	decoded := decodeAnswer(t, recorder)
	if decoded.OK || !strings.Contains(decoded.Error, phrase) {
		t.Errorf("error = %q; want it to hold %q", decoded.Error, phrase)
	}
	return decoded
}

// assertHeaders checks a response carries the no-store and nosniff headers and no CORS header.
func assertHeaders(t *testing.T, recorder *httptest.ResponseRecorder) {
	t.Helper()
	header := recorder.Header()
	if header.Get("Cache-Control") != "no-store" || header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("headers = %v; want Cache-Control no-store and X-Content-Type-Options nosniff", header)
	}
	if header.Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("a response carries a CORS header: %v", header)
	}
}

// boardJSON returns the bytes of board.json under dir.
func boardJSON(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "board.json"))
	if err != nil {
		t.Fatalf("read board.json: %v", err)
	}
	return string(data)
}

// boardRevision returns the revision of board.json under dir.
func boardRevision(t *testing.T, dir string) string {
	t.Helper()
	revision, err := boardengine.BoardRevision(dir)
	if err != nil {
		t.Fatalf("BoardRevision: %v", err)
	}
	return revision
}

// currentRevision returns the revision board's view gives the entry slug, or "" when the view holds no such entry.
func currentRevision(t *testing.T, board *boardengine.Board, slug string) string {
	t.Helper()
	view, err := board.View()
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	for _, entry := range view.Entries {
		if entry.Slug == slug {
			return entry.Revision
		}
	}
	return ""
}

// hasEntry reports whether view holds the entry slug.
func hasEntry(view boardengine.BoardView, slug string) bool {
	for _, entry := range view.Entries {
		if entry.Slug == slug {
			return true
		}
	}
	return false
}

// designFileOf returns the design file view names for the entry slug, or "" when it names none.
func designFileOf(view boardengine.BoardView, slug string) string {
	for _, entry := range view.Entries {
		if entry.Slug == slug {
			return entry.DesignFile
		}
	}
	return ""
}

// addProject adds the project gamma, which has a body.
func addProject(t *testing.T, board *boardengine.Board) {
	t.Helper()
	fields := map[string]any{"slug": "gamma", "kind": "project", "title": "Gamma", "labels": []string{"bug"}, "body": "Gamma body."}
	if _, err := board.UpsertTaskReporting(fields); err != nil {
		t.Fatalf("add the project gamma: %v", err)
	}
}

// releaseAlpha releases the task alpha, so it carries no status.
func releaseAlpha(t *testing.T, board *boardengine.Board) {
	t.Helper()
	if _, err := board.SetStatusReleasingProject("alpha", nil); err != nil {
		t.Fatalf("release alpha: %v", err)
	}
}

// holdAlphaByRun gives the task alpha a run status, as a run holding it does.
func holdAlphaByRun(t *testing.T, board *boardengine.Board) {
	t.Helper()
	setStatus(t, board, "alpha", boardengine.RunStatus("building", "Preflight"))
}

// setAlphaActive gives the task alpha the hand-set status active.
func setAlphaActive(t *testing.T, board *boardengine.Board) {
	t.Helper()
	setStatus(t, board, "alpha", "active")
}

// setStatus sets the status of the entry slug on board.
func setStatus(t *testing.T, board *boardengine.Board, slug, status string) {
	t.Helper()
	if err := board.SetStatus(slug, &status); err != nil {
		t.Fatalf("set the status of %s: %v", slug, err)
	}
}

// sourceList returns the CSP source list of the inline elements pattern finds in page, one sha256 hash each.
func sourceList(page string, pattern *regexp.Regexp) string {
	var sources []string
	for _, match := range pattern.FindAllStringSubmatch(page, -1) {
		sum := sha256.Sum256([]byte(match[1]))
		sources = append(sources, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
	}
	return strings.Join(sources, " ")
}

// policyDirective returns the source list of the named directive of policy.
func policyDirective(policy, name string) string {
	for _, directive := range strings.Split(policy, ";") {
		fields := strings.Fields(directive)
		if len(fields) > 0 && fields[0] == name {
			return strings.Join(fields[1:], " ")
		}
	}
	return ""
}
