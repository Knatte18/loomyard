// server_test.go drives Server in process over a temp board with git skipped.

package boardserve

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	testToken = "secret"
	testPort  = 4242
	testHost  = "127.0.0.1:4242"
	running   = "running · Webster"
)

// fixture is a server over a seeded board of its own.
type fixture struct {
	server *Server
	board  *boardengine.Board
	path   string
}

// newFixture seeds a board with a draft, a released, a running and a parked task,
// a note with a body and a project with a body.
func newFixture(t *testing.T, longPoll time.Duration) fixture {
	t.Helper()
	path := t.TempDir()
	clock := func() time.Time { return time.Date(2026, 10, 12, 9, 30, 0, 0, time.UTC) }
	board := boardengine.New(boardengine.Config{
		Path: path, Readme: "README.md", DesignPrefix: "design-", SkipGit: true, Clock: clock,
		Types: []boardengine.Label{{Name: "bug"}},
	})
	for _, slug := range []string{"plain", "released", "running", "parked"} {
		if _, err := board.UpsertTask(map[string]any{"slug": slug, "title": slug, "kind": "task", "labels": []string{"bug"}}); err != nil {
			t.Fatalf("seed %s: %v", slug, err)
		}
	}
	if _, err := board.UpsertTask(map[string]any{"slug": "idea", "title": "Idea", "labels": []string{"bug"}, "body": "The idea."}); err != nil {
		t.Fatalf("seed idea: %v", err)
	}
	if _, err := board.UpsertTask(map[string]any{"slug": "family", "title": "Family", "kind": "project", "labels": []string{"bug"}, "body": "The family."}); err != nil {
		t.Fatalf("seed family: %v", err)
	}
	if err := board.SetStatus("released", nil); err != nil {
		t.Fatalf("release: %v", err)
	}
	for slug, status := range map[string]string{"running": running, "parked": "parked"} {
		if err := board.SetStatus(slug, &status); err != nil {
			t.Fatalf("set status of %s: %v", slug, err)
		}
	}
	server, err := NewServer(ServerConfig{Board: board, BoardPath: path, Token: testToken, Port: testPort, LongPoll: longPoll, Now: clock})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return fixture{server: server, board: board, path: path}
}

// serve sends one request with the token and a JSON content type, as the page does, after change adjusts it.
func (f fixture) serve(method, target, body string, change func(*http.Request)) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	request := httptest.NewRequest(method, "http://"+testHost+target, reader)
	request.Header.Set("Authorization", "Bearer "+testToken)
	request.Header.Set("Content-Type", "application/json")
	if change != nil {
		change(request)
	}
	recorder := httptest.NewRecorder()
	f.server.ServeHTTP(recorder, request)
	return recorder
}

// answer is the JSON body of an /api response.
type answer struct {
	OK        bool                   `json:"ok"`
	Error     string                 `json:"error"`
	Unchanged bool                   `json:"unchanged"`
	Revision  string                 `json:"revision"`
	Entry     *boardengine.ViewEntry `json:"entry"`
	Board     boardengine.BoardView  `json:"board"`
	Warning   string                 `json:"warning"`
}

func decode(t *testing.T, recorder *httptest.ResponseRecorder) answer {
	t.Helper()
	var decoded answer
	if err := json.Unmarshal(recorder.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode %q: %v", recorder.Body.String(), err)
	}
	return decoded
}

func (f fixture) entry(t *testing.T, slug string) *boardengine.ViewEntry {
	t.Helper()
	view, err := f.board.View()
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	return findEntry(view, slug)
}

// write posts one op, at the entry's current revision unless revision overrides it.
func (f fixture) write(t *testing.T, op, slug string, revision *string, fields map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	request := writeRequest{Op: op, Slug: slug, Fields: fields}
	if revision != nil {
		request.Revision = *revision
	} else if entry := f.entry(t, slug); entry != nil && op != opCreate {
		request.Revision = entry.Revision
	}
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("encode write: %v", err)
	}
	return f.serve(http.MethodPost, routeWrite, string(body), nil)
}

func (f fixture) boardJSON(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.path, "board.json"))
	if err != nil {
		t.Fatalf("read board.json: %v", err)
	}
	return string(data)
}

func TestServer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("TransportRefusalsChangeNothing", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, time.Minute)
		before := f.boardJSON(t)
		create := `{"op":"create","slug":"new"}`
		tests := []struct {
			name, method, target, body string
			change                     func(*http.Request)
			want                       int
		}{
			{"WrongHost", http.MethodGet, routePage, "", func(r *http.Request) { r.Host = "evil.example:4242" }, http.StatusMisdirectedRequest},
			{"NoToken", http.MethodGet, routeBoard, "", func(r *http.Request) { r.Header.Del("Authorization") }, http.StatusUnauthorized},
			{"WrongToken", http.MethodPost, routeWrite, create, func(r *http.Request) { r.Header.Set("Authorization", "Bearer nope") }, http.StatusUnauthorized},
			{"FileWithoutToken", http.MethodGet, routeFile + "design-idea.md", "", nil, http.StatusUnauthorized},
			{"FileWithWrongToken", http.MethodGet, routeFile + "design-idea.md?t=nope", "", nil, http.StatusUnauthorized},
			{"NotJSON", http.MethodPost, routeWrite, create, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }, http.StatusUnsupportedMediaType},
			{"ForeignOrigin", http.MethodPost, routeWrite, create, func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") }, http.StatusForbidden},
			{"BodyTooLarge", http.MethodPost, routeWrite, `{"op":"` + strings.Repeat("a", maxBodyBytes) + `"}`, nil, http.StatusRequestEntityTooLarge},
			{"WrongMethod", http.MethodGet, routeWrite, "", nil, http.StatusMethodNotAllowed},
			{"UnknownRoute", http.MethodGet, "/nope", "", nil, http.StatusNotFound},
			{"UnknownAPIRoute", http.MethodGet, apiPrefix + "nope", "", nil, http.StatusNotFound},
		}
		for _, tt := range tests {
			response := f.serve(tt.method, tt.target, tt.body, tt.change)
			if response.Code != tt.want || decode(t, response).OK {
				t.Errorf("%s: status %d, body %s; want %d and ok false", tt.name, response.Code, response.Body, tt.want)
			}
			header := response.Header()
			if header.Get("Cache-Control") != "no-store" || header.Get("X-Content-Type-Options") != "nosniff" || header.Get("Access-Control-Allow-Origin") != "" {
				t.Errorf("%s: headers = %v", tt.name, header)
			}
		}
		if after := f.boardJSON(t); after != before {
			t.Errorf("board.json changed:\n%s", after)
		}
	})

	t.Run("Page", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, time.Minute)
		response := f.serve(http.MethodGet, routePage, "", func(r *http.Request) { r.Header.Del("Authorization") })
		page := string(boardengine.ViewerPage())
		if response.Code != http.StatusOK || response.Body.String() != page {
			t.Fatalf("GET / = %d; want the viewer page", response.Code)
		}
		header := response.Header()
		if header.Get("Cache-Control") != "no-store" || header.Get("X-Content-Type-Options") != "nosniff" || header.Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("headers = %v", header)
		}
		hash := func(open, end string) string {
			_, rest, _ := strings.Cut(page, open)
			content, _, _ := strings.Cut(rest, end)
			sum := sha256.Sum256([]byte(content))
			return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
		}
		policy := header.Get("Content-Security-Policy")
		want := "default-src 'none'; script-src " + hash("<script>", "</script>") + "; style-src " + hash("<style>", "</style>") +
			"; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
		if policy != want {
			t.Errorf("policy = %q; want %q", policy, want)
		}
		for _, route := range []string{routePage, routeBoard, routeWrite, routeFile} {
			if !strings.Contains(page, route) {
				t.Errorf("the page does not hold the route %q", route)
			}
		}
		lf := contentSecurityPolicy([]byte("<style>\na\n</style>\n<script>\nb\n</script>\n"))
		if crlf := contentSecurityPolicy([]byte("<style>\r\na\r\n</style>\r\n<script>\r\nb\r\n</script>\r\n")); crlf != lf {
			t.Errorf("policy of a CRLF page = %q; want that of the LF page %q", crlf, lf)
		}
	})

	t.Run("Board", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, time.Minute)
		got := decode(t, f.serve(http.MethodGet, routeBoard, "", nil))
		want, err := f.board.View()
		if err != nil {
			t.Fatalf("View: %v", err)
		}
		revision, err := boardengine.BoardRevision(f.path)
		if err != nil {
			t.Fatalf("BoardRevision: %v", err)
		}
		got.Board.Rendered, want.Rendered = "", ""
		if !got.OK || got.Revision != revision || !reflect.DeepEqual(got.Board, want) {
			t.Errorf("GET /api/board = %+v; want revision %q and %+v", got, revision, want)
		}
	})

	t.Run("OpsWriteAsTheCLIDoes", func(t *testing.T) {
		t.Parallel()
		draft := boardengine.StatusDraft
		upsert := func(fields map[string]any) func(*boardengine.Board) error {
			return func(b *boardengine.Board) error { _, err := b.UpsertTaskReporting(fields); return err }
		}
		setStatus := func(slug string, status *string) func(*boardengine.Board) error {
			return func(b *boardengine.Board) error { _, err := b.SetStatusReleasingProject(slug, status); return err }
		}
		tests := []struct {
			op, slug string
			fields   map[string]any
			twin     func(*boardengine.Board) error
		}{
			{opCreate, "new", map[string]any{"kind": "task", "title": "New", "labels": []any{"bug"}}, upsert(map[string]any{"slug": "new", "kind": "task", "title": "New", "labels": []any{"bug"}})},
			{opEdit, "plain", map[string]any{"title": "Retitled"}, upsert(map[string]any{"slug": "plain", "title": "Retitled"})},
			{opRelease, "plain", nil, setStatus("plain", nil)},
			{opPromote, "idea", nil, func(b *boardengine.Board) error { _, err := b.PromoteTo("idea", "", nil); return err }},
			{opDraft, "released", nil, setStatus("released", &draft)},
			{opUndraft, "plain", nil, setStatus("plain", nil)},
		}
		for _, tt := range tests {
			f, twin := newFixture(t, time.Minute), newFixture(t, time.Minute)
			response := f.write(t, tt.op, tt.slug, nil, tt.fields)
			if err := tt.twin(twin.board); err != nil {
				t.Fatalf("%s: twin: %v", tt.op, err)
			}
			got := decode(t, response)
			if response.Code != http.StatusOK || !got.OK || !reflect.DeepEqual(got.Entry, f.entry(t, tt.slug)) {
				t.Errorf("%s: %d %s; want the fresh entry", tt.op, response.Code, response.Body)
				continue
			}
			if f.boardJSON(t) != twin.boardJSON(t) {
				t.Errorf("%s: board.json = %s; want %s", tt.op, f.boardJSON(t), twin.boardJSON(t))
			}
			next := f.write(t, opEdit, tt.slug, &got.Entry.Revision, map[string]any{"brief": "next"})
			if next.Code != http.StatusOK {
				t.Errorf("%s: an edit at the answered revision = %d %s; want it saved", tt.op, next.Code, next.Body)
			}
		}
	})

	t.Run("AWriteFromTheServersOwnOriginIsSaved", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, time.Minute)
		response := f.serve(http.MethodPost, routeWrite, `{"op":"create","slug":"fresh","fields":{"labels":["bug"]}}`,
			func(r *http.Request) { r.Header.Set("Origin", "http://127.0.0.1:4242") })
		if response.Code != http.StatusOK || f.entry(t, "fresh") == nil {
			t.Errorf("write = %d %s; want it saved", response.Code, response.Body)
		}
	})

	t.Run("ABodyEditOfARecordedEntryAnswersTheWarning", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, time.Minute)
		if err := f.board.StoreDecisionRecord("idea", []byte("# Record\n")); err != nil {
			t.Fatalf("StoreDecisionRecord: %v", err)
		}
		got := decode(t, f.write(t, opEdit, "idea", nil, map[string]any{"body": "Another idea."}))
		const want = `entry "idea" has a stored decision record, and its run reads that record, never the body`
		if !got.OK || !strings.HasPrefix(got.Warning, want) {
			t.Errorf("edit = %+v; want it saved with a warning opening %q", got, want)
		}
	})

	t.Run("WriteRefusalsChangeNothing", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, time.Minute)
		before := f.boardJSON(t)
		_, lockErr := newFixture(t, time.Minute).board.UpsertTaskReporting(map[string]any{"slug": "running", "title": "Other"})
		if lockErr == nil {
			t.Fatalf("the twin edit of a running task was saved")
		}
		empty, old := "", "older"
		const reload = ": way forward: reload the board and act on what it holds now"
		const noteRule = ` is a note, and the page's %s takes a task: way forward: set a note's or project's status with lym board set-status`
		tests := []struct {
			name, op, slug string
			revision       *string
			fields         map[string]any
			status         int
			want           string
		}{
			{"DraftWithStatus", opDraft, "parked", nil, nil, 422, `draft takes a task with no status; entry "parked" has status "parked": way forward: release it first, or leave it`},
			{"UndraftReleased", opUndraft, "released", nil, nil, 422, `entry "released" has no status, so it is released already and nothing was written`},
			{"UndraftRunning", opUndraft, "running", nil, nil, 422, `entry "running" is held by a run (status "running · Webster"): way forward: clear it with lym board set-status`},
			{"UndraftOtherStatus", opUndraft, "parked", nil, nil, 422, `undraft takes a draft task; entry "parked" has status "parked": way forward: release it with the page's release`},
			{"DraftNote", opDraft, "idea", nil, nil, 422, `entry "idea"` + strings.Replace(noteRule, "%s", opDraft, 1)},
			{"UndraftNote", opUndraft, "idea", nil, nil, 422, `entry "idea"` + strings.Replace(noteRule, "%s", opUndraft, 1)},
			{"ReleaseNote", opRelease, "idea", nil, nil, 422, `entry "idea"` + strings.Replace(noteRule, "%s", opRelease, 1)},
			{"ReleaseRunning", opRelease, "running", nil, nil, 422, `entry "running" is held by a run (status "running · Webster"), and a release from the page would let its parent's dobby start it while the run holds its pair: way forward: release it with lym board set-status`},
			{"PromoteTask", opPromote, "plain", nil, nil, 422, `entry "plain" is a task already, and only a note is promoted: way forward: edit it, or promote a note`},
			{"NoRevision", opEdit, "absent", &empty, nil, 422, `edit of entry "absent" carries no revision, so nothing was written` + reload},
			{"UnknownOp", "delete", "plain", nil, nil, 422, `unknown op "delete": the ops are create, edit, release, promote, draft and undraft`},
			{"UnknownField", opEdit, "plain", nil, map[string]any{"status": "done"}, 422, `the page's edit takes no field "status": it takes title, labels, brief, body, project, depends_on`},
			{"RunLocked", opEdit, "running", nil, map[string]any{"title": "Other"}, 422, lockErr.Error()},
			{"CreateExisting", opCreate, "plain", nil, nil, 409, `entry "plain" already exists, so nothing was written: way forward: pick another slug, or edit the existing entry`},
			{"StaleEdit", opEdit, "plain", &old, nil, 409, `entry "plain" changed since the page read it, so nothing was written: way forward: compare the fresh entry and send the edit again`},
			{"StaleRelease", opRelease, "plain", &old, nil, 409, `entry "plain" changed since the page read it, so nothing was written: way forward: compare the fresh entry and send the edit again`},
			{"ReleaseRemoved", opRelease, "absent", &old, nil, 409, `entry "absent" was removed since the page read it, so nothing was written` + reload},
			{"StalePromote", opPromote, "idea", &old, nil, 409, `entry "idea" changed since the page read it, so nothing was written: way forward: compare the fresh entry and send the edit again`},
			{"CreateProject", opCreate, "new", nil, map[string]any{"kind": "project"}, 422, `the page's create makes a task or a note, and the write carries kind "project": way forward: pick one of the two`},
			{"ReleaseProject", opRelease, "family", &old, nil, 422, `entry "family" is a project, and the page's release takes a task: way forward: set a note's or project's status with lym board set-status`},
			{"ReleaseWithAField", opRelease, "plain", nil, map[string]any{"title": "Other"}, 422, `the page's release takes no field, and the write carries "title"`},
		}
		for _, tt := range tests {
			response := f.write(t, tt.op, tt.slug, tt.revision, tt.fields)
			got := decode(t, response)
			if response.Code != tt.status || got.OK || got.Error != tt.want {
				t.Errorf("%s: %d %q; want %d %q", tt.name, response.Code, got.Error, tt.status, tt.want)
			}
			if tt.status == http.StatusConflict && !reflect.DeepEqual(got.Entry, f.entry(t, tt.slug)) {
				t.Errorf("%s: entry = %+v; want the current one", tt.name, got.Entry)
			}
		}
		extra := f.serve(http.MethodPost, routeWrite, `{"op":"create","slug":"new","force":true}`, nil)
		if got := decode(t, extra); extra.Code != http.StatusUnprocessableEntity || got.Error != `invalid write: unknown key "force"` {
			t.Errorf("unknown key: %d %q; want it refused", extra.Code, got.Error)
		}
		if after := f.boardJSON(t); after != before {
			t.Errorf("board.json changed:\n%s", after)
		}
	})

	t.Run("LongPoll", func(t *testing.T) {
		t.Parallel()
		current := func(f fixture) string {
			return routeBoard + "?after=" + decode(t, f.serve(http.MethodGet, routeBoard, "", nil)).Revision
		}

		short := newFixture(t, time.Millisecond)
		if got := decode(t, short.serve(http.MethodGet, current(short), "", nil)); !got.OK || !got.Unchanged {
			t.Errorf("a poll past its bound = %+v; want unchanged", got)
		}

		for _, tt := range []struct {
			name      string
			wake      func(f fixture)
			unchanged bool
		}{
			{"BoardChanged", func(f fixture) { f.server.BoardChanged("next") }, false},
			{"Drain", func(f fixture) { f.server.beginDrain() }, true},
		} {
			f := newFixture(t, time.Hour)
			target := current(f)
			done := make(chan *httptest.ResponseRecorder)
			go func() { done <- f.serve(http.MethodGet, target, "", nil) }()
			tt.wake(f)
			got := decode(t, <-done)
			if got.Unchanged != tt.unchanged || (!tt.unchanged && (got.Revision != "next" || len(got.Board.Entries) == 0)) {
				t.Errorf("%s: poll = %+v", tt.name, got)
			}
		}
	})

	t.Run("Files", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, time.Minute)
		response := f.serve(http.MethodGet, routeFile+"design-idea.md?t="+testToken, "", nil)
		if response.Code != http.StatusOK || !strings.HasSuffix(response.Body.String(), "The idea.") || response.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
			t.Errorf("listed design file = %d %q", response.Code, response.Body)
		}
		if err := f.board.StoreDecisionRecord("idea", []byte("# Record\n")); err != nil {
			t.Fatalf("StoreDecisionRecord: %v", err)
		}
		for name, want := range map[string]string{"decision-idea.md": "# Record\n", "design-family.md": "The family."} {
			response := f.serve(http.MethodGet, routeFile+name+"?t="+testToken, "", nil)
			if response.Code != http.StatusOK || !strings.HasSuffix(response.Body.String(), want) {
				t.Errorf("GET %s = %d %q; want 200 ending %q", name, response.Code, response.Body, want)
			}
		}
		for _, name := range []string{"board.json", "a/b.md"} {
			if response := f.serve(http.MethodGet, routeFile+name+"?t="+testToken, "", nil); response.Code != http.StatusNotFound {
				t.Errorf("GET %s = %d; want 404", name, response.Code)
			}
		}
	})
}
