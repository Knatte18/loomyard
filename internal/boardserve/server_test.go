// server_test.go drives the board server's handler in process: its checks, its routes, its writes and its long poll.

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
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	testToken = "0123456789abcdef"
	testHost  = "127.0.0.1:4711"
)

// fixture is a server over a temporary board holding one entry of each state the writes care about.
type fixture struct {
	dir    string
	board  *boardengine.Board
	server *Server
}

// newFixture builds a board whose clock is fixed, so two fixtures given the same writes hold the same bytes.
func newFixture(t *testing.T, longPollBound time.Duration) fixture {
	t.Helper()
	dir := t.TempDir()
	clock := func() time.Time { return time.Date(2026, 10, 12, 9, 30, 0, 0, time.UTC) }
	board := boardengine.New(boardengine.Config{
		Path: dir, Readme: "README.md", DesignPrefix: "design-", SkipGit: true, Clock: clock,
		Types: []boardengine.Label{{Name: "bug"}}, Labels: []boardengine.Label{{Name: "ui"}},
	})
	for _, entry := range []struct {
		slug, kind, status, body string
	}{
		{slug: "draft", kind: boardengine.KindTask, status: boardengine.StatusDraft, body: "The design."},
		{slug: "free", kind: boardengine.KindTask},
		{slug: "waiting", kind: boardengine.KindTask, status: "blocked"},
		{slug: "held", kind: boardengine.KindTask, status: "running · Webster"},
		{slug: "idea", kind: boardengine.KindNote},
		{slug: "group", kind: boardengine.KindProject},
	} {
		if _, err := board.UpsertTask(map[string]any{"slug": entry.slug, "title": entry.slug, "kind": entry.kind, "labels": []string{"bug"}, "body": entry.body}); err != nil {
			t.Fatalf("UpsertTask(%q): %v", entry.slug, err)
		}
		if entry.kind != boardengine.KindTask || entry.status == boardengine.StatusDraft {
			continue
		}
		var status *string
		if entry.status != "" {
			status = &entry.status
		}
		if err := board.SetStatus(entry.slug, status); err != nil {
			t.Fatalf("SetStatus(%q): %v", entry.slug, err)
		}
	}
	server, err := NewServer(ServerConfig{Board: board, BoardPath: dir, Token: testToken, Port: 4711, LongPollBound: longPollBound, Now: clock})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return fixture{dir: dir, board: board, server: server}
}

// revision returns the revision of the entry slug as the board's view gives it.
func (f fixture) revision(t *testing.T, slug string) string {
	t.Helper()
	view, err := f.board.View()
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	entry := entryOf(view, slug)
	if entry == nil {
		t.Fatalf("view holds no entry %q", slug)
	}
	return entry.Revision
}

// boardJSON returns the bytes of the board's store file.
func (f fixture) boardJSON(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.dir, "board.json"))
	if err != nil {
		t.Fatalf("read board.json: %v", err)
	}
	return string(data)
}

// newRequest returns a request that passes every check, with body sent as a write's JSON.
func newRequest(method, target, body string) *http.Request {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.Host = testHost
	r.Header.Set("Authorization", "Bearer "+testToken)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "http://"+testHost)
	return r
}

// serve answers r and checks the headers every response carries.
func (f fixture) serve(t *testing.T, r *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	f.server.ServeHTTP(w, r)
	header := w.Result().Header
	if got := header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("%s %s: Cache-Control = %q; want no-store", r.Method, r.URL, got)
	}
	if got := header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("%s %s: X-Content-Type-Options = %q; want nosniff", r.Method, r.URL, got)
	}
	if got := header.Values("Access-Control-Allow-Origin"); len(got) != 0 {
		t.Errorf("%s %s: Access-Control-Allow-Origin = %q; want none", r.Method, r.URL, got)
	}
	return w
}

// reply is the JSON answer of an /api request.
type reply struct {
	OK        bool                   `json:"ok"`
	Error     string                 `json:"error"`
	Unchanged bool                   `json:"unchanged"`
	Revision  string                 `json:"revision"`
	Board     boardengine.BoardView  `json:"board"`
	Entry     *boardengine.ViewEntry `json:"entry"`
	Warning   string                 `json:"warning"`
	// hasEntry tells a stale refusal, which carries the entry key even when it is null, from any other.
	hasEntry bool
}

func decodeReply(t *testing.T, w *httptest.ResponseRecorder) reply {
	t.Helper()
	var decoded reply
	var keys map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode answer %q: %v", w.Body, err)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &keys); err != nil {
		t.Fatalf("decode answer %q: %v", w.Body, err)
	}
	_, decoded.hasEntry = keys["entry"]
	return decoded
}

// write sends request to the write route and returns the status and the answer.
func (f fixture) write(t *testing.T, request writeRequest) (int, reply) {
	t.Helper()
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("encode request: %v", err)
	}
	w := f.serve(t, newRequest(http.MethodPost, routeWrite, string(body)))
	return w.Code, decodeReply(t, w)
}

func TestServer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("TransportRefusals", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, time.Minute)
		create := `{"op":"create","slug":"sent","fields":{"title":"Sent","labels":["bug"]}}`
		tests := []struct {
			name           string
			method, target string
			body           string
			alter          func(r *http.Request)
			want           int
		}{
			{name: "WrongHost", method: http.MethodGet, target: routePage, alter: func(r *http.Request) { r.Host = "localhost:4711" }, want: http.StatusMisdirectedRequest},
			{name: "NoToken", method: http.MethodGet, target: routeBoard, alter: func(r *http.Request) { r.Header.Del("Authorization") }, want: http.StatusUnauthorized},
			{name: "WrongToken", method: http.MethodPost, target: routeWrite, body: create, alter: func(r *http.Request) { r.Header.Set("Authorization", "Bearer wrong") }, want: http.StatusUnauthorized},
			{name: "FileNoToken", method: http.MethodGet, target: routeFile + "design-draft.md", want: http.StatusUnauthorized},
			{name: "FileWrongToken", method: http.MethodGet, target: routeFile + "design-draft.md?t=wrong", want: http.StatusUnauthorized},
			{name: "NotJSON", method: http.MethodPost, target: routeWrite, body: create, alter: func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }, want: http.StatusUnsupportedMediaType},
			{name: "ForeignOrigin", method: http.MethodPost, target: routeWrite, body: create, alter: func(r *http.Request) { r.Header.Set("Origin", "http://example.test") }, want: http.StatusForbidden},
			{name: "BodyAboveTheCap", method: http.MethodPost, target: routeWrite, body: create + strings.Repeat(" ", maxBodyBytes), want: http.StatusRequestEntityTooLarge},
			{name: "UnknownKey", method: http.MethodPost, target: routeWrite, body: `{"op":"create","slug":"sent","force":true}`, want: http.StatusBadRequest},
			{name: "UnknownPath", method: http.MethodGet, target: "/board.json", want: http.StatusNotFound},
		}
		before := f.boardJSON(t)
		for _, tt := range tests {
			r := newRequest(tt.method, tt.target, tt.body)
			if tt.alter != nil {
				tt.alter(r)
			}
			w := f.serve(t, r)
			if w.Code != tt.want {
				t.Errorf("%s: status = %d; want %d", tt.name, w.Code, tt.want)
			}
			if got := decodeReply(t, w); got.OK || got.Error == "" || got.hasEntry {
				t.Errorf("%s: answer = %s; want a refusal with a message and no entry", tt.name, w.Body)
			}
		}
		if after := f.boardJSON(t); after != before {
			t.Errorf("board.json changed by refused requests: %s", after)
		}
	})

	t.Run("Page", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, time.Minute)
		r := newRequest(http.MethodGet, routePage, "")
		r.Header.Del("Authorization")
		w := f.serve(t, r)
		page := boardengine.ViewerPage()
		if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), page) {
			t.Fatalf("GET / = %d with %d bytes; want the viewer page", w.Code, w.Body.Len())
		}
		hashOf := func(element string) string {
			_, rest, opened := strings.Cut(string(page), "<"+element+">")
			content, _, closed := strings.Cut(rest, "</"+element+">")
			if !opened || !closed {
				t.Fatalf("page holds no inline %s", element)
			}
			sum := sha256.Sum256([]byte(content))
			return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
		}
		want := "default-src 'none'; script-src " + hashOf("script") + "; style-src " + hashOf("style") +
			"; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
		if got := w.Result().Header.Get("Content-Security-Policy"); got != want {
			t.Errorf("Content-Security-Policy = %q; want %q", got, want)
		}
		if got := w.Result().Header.Get("Content-Type"); got != "text/html; charset=utf-8" {
			t.Errorf("Content-Type = %q; want text/html", got)
		}
		for _, route := range []string{routePage, routeBoard, routeWrite, routeFile} {
			if !bytes.Contains(page, []byte(route)) {
				t.Errorf("page does not hold the route %q", route)
			}
		}
	})

	t.Run("Board", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, time.Minute)
		got := decodeReply(t, f.serve(t, newRequest(http.MethodGet, routeBoard, "")))
		want, err := f.board.View()
		if err != nil {
			t.Fatalf("View: %v", err)
		}
		got.Board.Rendered, want.Rendered = "", ""
		if !got.OK || !reflect.DeepEqual(got.Board, want) {
			t.Errorf("GET /api/board = %+v; want %+v", got.Board, want)
		}
		revision, err := boardengine.BoardRevision(f.dir)
		if err != nil {
			t.Fatalf("BoardRevision: %v", err)
		}
		if got.Revision != revision {
			t.Errorf("revision = %q; want %q", got.Revision, revision)
		}
	})

	t.Run("Writes", func(t *testing.T) {
		t.Parallel()
		draft := boardengine.StatusDraft
		created := map[string]any{"kind": "task", "title": "New", "labels": []any{"bug"}, "brief": "b", "body": "text", "depends_on": []any{"free"}}
		edited := map[string]any{"title": "Renamed", "labels": []any{"bug", "ui"}, "project": "group"}
		tests := []struct {
			op, slug string
			fields   map[string]any
			// verb makes the board call the matching command line verb makes.
			verb func(board *boardengine.Board) error
		}{
			{op: opCreate, slug: "new", fields: created, verb: func(board *boardengine.Board) error {
				_, err := board.UpsertTaskReporting(map[string]any{"slug": "new", "kind": "task", "title": "New", "labels": []any{"bug"}, "brief": "b", "body": "text", "depends_on": []any{"free"}})
				return err
			}},
			{op: opEdit, slug: "free", fields: edited, verb: func(board *boardengine.Board) error {
				_, err := board.UpsertTaskReporting(map[string]any{"slug": "free", "title": "Renamed", "labels": []any{"bug", "ui"}, "project": "group"})
				return err
			}},
			{op: opRelease, slug: "waiting", verb: func(board *boardengine.Board) error {
				_, err := board.SetStatusReleasingProject("waiting", nil)
				return err
			}},
			{op: opPromote, slug: "idea", verb: func(board *boardengine.Board) error {
				_, err := board.PromoteTo("idea", "", nil)
				return err
			}},
			{op: opDraft, slug: "free", verb: func(board *boardengine.Board) error {
				_, err := board.SetStatusReleasingProject("free", &draft)
				return err
			}},
			{op: opUndraft, slug: "draft", verb: func(board *boardengine.Board) error {
				_, err := board.SetStatusReleasingProject("draft", nil)
				return err
			}},
		}
		for _, tt := range tests {
			t.Run(tt.op, func(t *testing.T) {
				t.Parallel()
				f, twin := newFixture(t, time.Minute), newFixture(t, time.Minute)
				request := writeRequest{Op: tt.op, Slug: tt.slug, Fields: tt.fields}
				if tt.op != opCreate {
					request.Revision = f.revision(t, tt.slug)
				}
				status, got := f.write(t, request)
				if status != http.StatusOK || !got.OK {
					t.Fatalf("write = %d, %q; want success", status, got.Error)
				}
				if err := tt.verb(twin.board); err != nil {
					t.Fatalf("verb: %v", err)
				}
				if page, verb := f.boardJSON(t), twin.boardJSON(t); page != verb {
					t.Errorf("board.json after the write = %s; want %s", page, verb)
				}
				if got.Entry == nil || got.Entry.Slug != tt.slug || got.Entry.Revision != f.revision(t, tt.slug) {
					t.Fatalf("entry = %+v; want the fresh %q", got.Entry, tt.slug)
				}
				// The revision a write answers is one the next write is accepted at.
				status, got = f.write(t, writeRequest{Op: opEdit, Slug: tt.slug, Revision: got.Entry.Revision, Fields: map[string]any{"brief": "again"}})
				if status != http.StatusOK {
					t.Errorf("edit at the answered revision = %d, %q; want success", status, got.Error)
				}
			})
		}
	})

	t.Run("Refusals", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, time.Minute)
		// The run lock's own words, as the command line's upsert reports them.
		_, lockErr := f.board.UpsertTaskReporting(map[string]any{"slug": "held", "title": "Sent"})
		if lockErr == nil {
			t.Fatal("UpsertTaskReporting of a held task = nil error; want the run lock")
		}
		const taskOnly = `: way forward: set a note's or project's status with lym board set-status`
		tests := []struct {
			name     string
			op, slug string
			// noRevision sends no revision rather than the entry's current one.
			noRevision bool
			fields     map[string]any
			want       string
		}{
			{name: "DraftWithAStatus", op: opDraft, slug: "waiting", want: `draft takes a task with no status; entry "waiting" has status "blocked": way forward: release it first, or leave it`},
			{name: "UndraftWithNoStatus", op: opUndraft, slug: "free", want: `entry "free" has no status, so it is released already and nothing was written`},
			{name: "UndraftOfAHeldTask", op: opUndraft, slug: "held", want: `entry "held" is held by a run (status "running · Webster"): way forward: clear it with lym board set-status`},
			{name: "UndraftOfAnotherStatus", op: opUndraft, slug: "waiting", want: `undraft takes a draft task; entry "waiting" has status "blocked": way forward: release it with the page's release`},
			{name: "DraftOfANote", op: opDraft, slug: "idea", want: `entry "idea" is a note, and the page's draft takes a task` + taskOnly},
			{name: "UndraftOfANote", op: opUndraft, slug: "idea", want: `entry "idea" is a note, and the page's undraft takes a task` + taskOnly},
			{name: "ReleaseOfANote", op: opRelease, slug: "idea", want: `entry "idea" is a note, and the page's release takes a task` + taskOnly},
			{name: "ReleaseOfAProject", op: opRelease, slug: "group", want: `entry "group" is a project, and the page's release takes a task` + taskOnly},
			{name: "ReleaseOfAHeldTask", op: opRelease, slug: "held", want: `entry "held" is held by a run (status "running · Webster"), and a release from the page would let its parent's dobby start it while the run holds its pair: way forward: release it with lym board set-status`},
			{name: "PromoteOfATask", op: opPromote, slug: "free", want: `entry "free" is a task already, and only a note is promoted: way forward: edit it, or promote a note`},
			{name: "EditWithNoRevision", op: opEdit, slug: "absent", noRevision: true, want: `edit of entry "absent" carries no revision, so nothing was written: way forward: reload the board and act on what it holds now`},
			{name: "UnknownOp", op: "remove", slug: "free", want: `unknown op "remove": way forward: send one of create, edit, release, promote, draft or undraft`},
			{name: "UnknownField", op: opEdit, slug: "free", fields: map[string]any{"status": "done"}, want: `edit takes no field "status": way forward: send the fields title, labels, brief, body, project, depends_on`},
			{name: "FieldOnAnOpWithNone", op: opDraft, slug: "free", fields: map[string]any{"title": "x"}, want: `draft takes no field "title": way forward: send no fields`},
			{name: "CreateOfAProject", op: opCreate, slug: "other", noRevision: true, fields: map[string]any{"kind": "project", "title": "Other"}, want: `the page creates a task or a note, not a project: way forward: create a project with lym board upsert`},
			{name: "EditOfAHeldTask", op: opEdit, slug: "held", fields: map[string]any{"title": "Sent"}, want: lockErr.Error()},
		}
		before := f.boardJSON(t)
		for _, tt := range tests {
			request := writeRequest{Op: tt.op, Slug: tt.slug, Fields: tt.fields}
			switch {
			case tt.noRevision:
			case tt.slug == "group":
				// The view lists no project among its entries, so no revision of one is on offer.
				request.Revision = "unread"
			default:
				request.Revision = f.revision(t, tt.slug)
			}
			status, got := f.write(t, request)
			if status != http.StatusUnprocessableEntity || got.OK || got.Error != tt.want || got.hasEntry {
				t.Errorf("%s: write = %d, %q (entry key %t); want 422, %q", tt.name, status, got.Error, got.hasEntry, tt.want)
			}
		}
		if after := f.boardJSON(t); after != before {
			t.Errorf("board.json changed by refused writes: %s", after)
		}
	})

	t.Run("Stale", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, time.Minute)
		old := f.revision(t, "waiting")
		if _, err := f.board.UpsertTaskReporting(map[string]any{"slug": "waiting", "title": "Elsewhere"}); err != nil {
			t.Fatalf("UpsertTaskReporting: %v", err)
		}
		removed := f.revision(t, "free")
		if err := f.board.RemoveTask("free"); err != nil {
			t.Fatalf("RemoveTask: %v", err)
		}
		oldNote := f.revision(t, "idea")
		if _, err := f.board.UpsertTaskReporting(map[string]any{"slug": "idea", "title": "Elsewhere"}); err != nil {
			t.Fatalf("UpsertTaskReporting: %v", err)
		}
		const changed = `entry "waiting" changed since the page read it, so nothing was written: way forward: compare the fresh entry and send the edit again`
		tests := []struct {
			name      string
			request   writeRequest
			want      string
			wantFresh bool
		}{
			{name: "Edit", request: writeRequest{Op: opEdit, Slug: "waiting", Revision: old, Fields: map[string]any{"title": "Sent"}}, want: changed, wantFresh: true},
			{name: "Release", request: writeRequest{Op: opRelease, Slug: "waiting", Revision: old}, want: changed, wantFresh: true},
			{
				name:      "Promote",
				request:   writeRequest{Op: opPromote, Slug: "idea", Revision: oldNote},
				want:      `entry "idea" changed since the page read it, so nothing was written: way forward: compare the fresh entry and send the edit again`,
				wantFresh: true,
			},
			{
				name:    "ReleaseOfARemovedEntry",
				request: writeRequest{Op: opRelease, Slug: "free", Revision: removed},
				want:    `entry "free" was removed since the page read it, so nothing was written: way forward: reload the board and act on what it holds now`,
			},
			{
				name:      "CreateOfAnExistingSlug",
				request:   writeRequest{Op: opCreate, Slug: "waiting", Fields: map[string]any{"title": "Sent"}},
				want:      `entry "waiting" already exists, so nothing was written: way forward: pick another slug, or edit the existing entry`,
				wantFresh: true,
			},
		}
		before := f.boardJSON(t)
		for _, tt := range tests {
			status, got := f.write(t, tt.request)
			if status != http.StatusConflict || got.OK || got.Error != tt.want || !got.hasEntry {
				t.Errorf("%s: write = %d, %q (entry key %t); want 409, %q", tt.name, status, got.Error, got.hasEntry, tt.want)
			}
			switch {
			case !tt.wantFresh:
				if got.Entry != nil {
					t.Errorf("%s: entry = %+v; want null", tt.name, got.Entry)
				}
			case got.Entry == nil || got.Entry.Revision != f.revision(t, tt.request.Slug):
				t.Errorf("%s: entry = %+v; want the current one", tt.name, got.Entry)
			}
		}
		if after := f.boardJSON(t); after != before {
			t.Errorf("board.json changed by stale writes: %s", after)
		}
	})

	t.Run("RecordWarning", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, time.Minute)
		if err := f.board.StoreDecisionRecord("free", []byte("record\n")); err != nil {
			t.Fatalf("StoreDecisionRecord: %v", err)
		}
		status, got := f.write(t, writeRequest{Op: opEdit, Slug: "free", Revision: f.revision(t, "free"), Fields: map[string]any{"body": "A later body."}})
		if status != http.StatusOK || !strings.Contains(got.Warning, `entry "free" has a stored decision record`) {
			t.Errorf("body edit = %d, warning %q; want 200 with the record warning", status, got.Warning)
		}
	})

	t.Run("File", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, time.Minute)
		if err := f.board.StoreDecisionRecord("free", []byte("record\n")); err != nil {
			t.Fatalf("StoreDecisionRecord: %v", err)
		}
		if _, err := f.board.UpsertTaskReporting(map[string]any{"slug": "group", "body": "The project."}); err != nil {
			t.Fatalf("UpsertTaskReporting: %v", err)
		}
		for _, name := range []string{"design-draft.md", "design-group.md", "decision-free.md"} {
			content, err := os.ReadFile(filepath.Join(f.dir, name))
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			w := f.serve(t, newRequest(http.MethodGet, routeFile+name+"?t="+testToken, ""))
			if w.Code != http.StatusOK || w.Body.String() != string(content) || w.Result().Header.Get("Content-Type") != "text/plain; charset=utf-8" {
				t.Errorf("GET of %q = %d %q %q; want its content as plain text", name, w.Code, w.Result().Header.Get("Content-Type"), w.Body)
			}
		}
		for _, name := range []string{"README.md", "a/b.md"} {
			if w := f.serve(t, newRequest(http.MethodGet, routeFile+name+"?t="+testToken, "")); w.Code != http.StatusNotFound {
				t.Errorf("GET of %q = %d; want 404", name, w.Code)
			}
		}
	})

	t.Run("LongPoll", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			// after is the revision the request sends; empty sends the current one.
			after string
			// wake acts once the request waits; nil does nothing.
			wake          func(t *testing.T, f fixture)
			wantUnchanged bool
			wantWaited    time.Duration
		}{
			{name: "BoundPasses", wantUnchanged: true, wantWaited: time.Minute},
			{name: "AlreadyStale", after: "stale"},
			{name: "BoardChanges", wake: func(t *testing.T, f fixture) {
				if _, err := f.board.UpsertTaskReporting(map[string]any{"slug": "free", "title": "Elsewhere"}); err != nil {
					t.Errorf("UpsertTaskReporting: %v", err)
				}
				revision, err := boardengine.BoardRevision(f.dir)
				if err != nil {
					t.Errorf("BoardRevision: %v", err)
				}
				f.server.BoardChanged(revision)
			}},
			{name: "Drain", wake: func(_ *testing.T, f fixture) { f.server.beginDrain() }, wantUnchanged: true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				// The bubble's clock is fake, so the bound passes without being waited out.
				synctest.Test(t, func(t *testing.T) {
					f := newFixture(t, time.Minute)
					before, err := boardengine.BoardRevision(f.dir)
					if err != nil {
						t.Fatalf("BoardRevision: %v", err)
					}
					after := before
					if tt.after != "" {
						after = tt.after
					}
					start := time.Now()
					done := make(chan *httptest.ResponseRecorder)
					go func() {
						done <- f.serve(t, newRequest(http.MethodGet, routeBoard+"?after="+after, ""))
					}()
					synctest.Wait()
					if tt.wake != nil {
						tt.wake(t, f)
					}
					got := decodeReply(t, <-done)
					if waited := time.Since(start); waited != tt.wantWaited {
						t.Errorf("waited %v; want %v", waited, tt.wantWaited)
					}
					if !got.OK || got.Unchanged != tt.wantUnchanged || (got.Revision == after) != tt.wantUnchanged {
						t.Fatalf("answer = ok %t, unchanged %t, revision %q; want unchanged %t", got.OK, got.Unchanged, got.Revision, tt.wantUnchanged)
					}
					if !tt.wantUnchanged {
						wantTitle := "free"
						if tt.wake != nil {
							wantTitle = "Elsewhere"
						}
						if entry := entryOf(got.Board, "free"); entry == nil || entry.Title != wantTitle {
							t.Errorf("entry free = %+v; want the title %q", entry, wantTitle)
						}
					}
				})
			})
		}
	})
}
