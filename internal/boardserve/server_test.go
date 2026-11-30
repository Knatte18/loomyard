// server_test.go covers the HTTP handler: its transport checks, its routes and the page's writes.

package boardserve

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	testToken = "secret-token"
	testPort  = 4711
)

// runningStatus is the run status of the seeded entry "running".
const runningStatus = "running · Webster"

// newTestBoard returns an empty board over a temp directory, on a fixed clock and with git skipped.
func newTestBoard(t *testing.T) (*boardengine.Board, string) {
	t.Helper()
	dir := t.TempDir()
	return boardengine.New(boardengine.Config{
		Path:         dir,
		Readme:       "README.md",
		DesignPrefix: "design-",
		Types:        []boardengine.Label{{Name: "bug"}, {Name: "enhancement"}},
		SkipGit:      true,
		Clock:        func() time.Time { return time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC) },
	}), dir
}

// seedBoard writes the tasks idle (no status, with a body), drafted, running and parked, and the note idea.
func seedBoard(t *testing.T, b *boardengine.Board) {
	t.Helper()
	for _, slug := range []string{"idle", "drafted", "running", "parked", "idea"} {
		fields := map[string]any{"slug": slug, "title": slug, "kind": boardengine.KindTask, "labels": []string{"bug"}}
		if slug == "idle" {
			fields["body"] = "Idle body."
		}
		if slug == "idea" {
			fields["kind"] = boardengine.KindNote
		}
		if _, err := b.UpsertTask(fields); err != nil {
			t.Fatalf("seed %q: %v", slug, err)
		}
	}
	running, parked := runningStatus, "parked"
	for slug, status := range map[string]*string{"idle": nil, "running": &running, "parked": &parked} {
		if err := b.SetStatus(slug, status); err != nil {
			t.Fatalf("seed status of %q: %v", slug, err)
		}
	}
}

// served is a server over a seeded board.
type served struct {
	server *Server
	board  *boardengine.Board
	dir    string
}

func newServed(t *testing.T, pollBound time.Duration) served {
	t.Helper()
	b, dir := newTestBoard(t)
	seedBoard(t, b)
	server, err := NewServer(ServerConfig{
		Board:     b,
		BoardPath: dir,
		Token:     testToken,
		Port:      testPort,
		PollBound: pollBound,
		Now:       func() time.Time { return time.Date(2026, 10, 2, 8, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("NewServer() error = %v; want nil", err)
	}
	return served{server: server, board: b, dir: dir}
}

// newRequest returns an authorized request for target, a write carrying body when body is not empty.
func newRequest(target, body string) *http.Request {
	method, reader := http.MethodGet, io.Reader(nil)
	if body != "" {
		method, reader = http.MethodPost, strings.NewReader(body)
	}
	r := httptest.NewRequest(method, "http://"+hostAddress(testPort)+target, reader)
	r.Header.Set("Authorization", "Bearer "+testToken)
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	return r
}

// serve runs r through the handler and checks the headers every response carries.
func (s served) serve(t *testing.T, r *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	s.server.ServeHTTP(w, r)
	for header, want := range map[string]string{
		"Cache-Control":               "no-store",
		"X-Content-Type-Options":      "nosniff",
		"Access-Control-Allow-Origin": "",
	} {
		if got := w.Header().Get(header); got != want {
			t.Errorf("%s %s: header %s = %q; want %q", r.Method, r.URL.Path, header, got, want)
		}
	}
	return w
}

// reply is a decoded JSON answer.
type reply struct {
	OK        bool                   `json:"ok"`
	Error     string                 `json:"error"`
	Entry     *boardengine.ViewEntry `json:"entry"`
	Unchanged bool                   `json:"unchanged"`
	Revision  string                 `json:"revision"`
	Board     json.RawMessage        `json:"board"`
}

func decodeReply(t *testing.T, w *httptest.ResponseRecorder) reply {
	t.Helper()
	var decoded reply
	if err := json.Unmarshal(w.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode answer %q: %v", w.Body.String(), err)
	}
	return decoded
}

func (s served) write(t *testing.T, request writeRequest) (int, reply) {
	t.Helper()
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("encode request: %v", err)
	}
	w := s.serve(t, newRequest(routeWrite, string(body)))
	return w.Code, decodeReply(t, w)
}

func (s served) entry(t *testing.T, slug string) *boardengine.ViewEntry {
	t.Helper()
	view, err := s.board.View()
	if err != nil {
		t.Fatalf("View() error = %v; want nil", err)
	}
	return findEntry(view, slug)
}

func (s served) boardJSON(t *testing.T) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(s.dir, boardengine.BoardFileRel()))
	if err != nil {
		t.Fatalf("read board.json: %v", err)
	}
	return string(content)
}

func (s served) revision(t *testing.T) string {
	t.Helper()
	revision, err := boardengine.BoardRevision(s.dir)
	if err != nil {
		t.Fatalf("BoardRevision() error = %v; want nil", err)
	}
	return revision
}

func TestServer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("TransportRefusals", testTransportRefusals)
	t.Run("PageAndPolicy", testPageAndPolicy)
	t.Run("BoardView", testBoardView)
	t.Run("Writes", testWrites)
	t.Run("RefusedWrites", testRefusedWrites)
	t.Run("StaleWrites", testStaleWrites)
	t.Run("LongPoll", testLongPoll)
	t.Run("Files", testFiles)
}

func testTransportRefusals(t *testing.T) {
	t.Parallel()
	const create = `{"op":"create","slug":"new","fields":{"kind":"note","title":"New","labels":["bug"]}}`
	oversized := `{"op":"create","slug":"new","fields":{"body":"` + strings.Repeat("a", maxBodyBytes) + `"}}`
	header := func(name, value string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(name, value) }
	}
	tests := []struct {
		name   string
		target string
		body   string
		change func(*http.Request)
		want   int
	}{
		{"WrongHost", routeWrite, create, func(r *http.Request) { r.Host = "evil.example:4711" }, http.StatusMisdirectedRequest},
		{"NoToken", routeBoard, "", func(r *http.Request) { r.Header.Del("Authorization") }, http.StatusUnauthorized},
		{"WrongToken", routeWrite, create, header("Authorization", "Bearer wrong"), http.StatusUnauthorized},
		{"FileWithoutToken", routeFile + "design-idle.md", "", nil, http.StatusUnauthorized},
		{"FileWithWrongToken", routeFile + "design-idle.md?t=wrong", "", nil, http.StatusUnauthorized},
		{"NotJSON", routeWrite, create, header("Content-Type", "text/plain"), http.StatusUnsupportedMediaType},
		{"ForeignOrigin", routeWrite, create, header("Origin", "http://evil.example"), http.StatusForbidden},
		{"BodyAboveCap", routeWrite, oversized, nil, http.StatusRequestEntityTooLarge},
		{"UnknownRequestKey", routeWrite, `{"op":"create","slug":"new","extra":1}`, nil, http.StatusBadRequest},
		{"UnknownRoute", "/nowhere", "", nil, http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := newServed(t, time.Minute)
			before := s.boardJSON(t)
			r := newRequest(tt.target, tt.body)
			if tt.change != nil {
				tt.change(r)
			}
			w := s.serve(t, r)
			if w.Code != tt.want {
				t.Errorf("status = %d; want %d", w.Code, tt.want)
			}
			if got := decodeReply(t, w); got.OK || got.Error == "" || strings.Contains(w.Body.String(), `"entry"`) {
				t.Errorf("answer = %s; want a refusal with a message and no entry", w.Body)
			}
			if s.boardJSON(t) != before {
				t.Errorf("a refused request changed board.json")
			}
		})
	}
}

func testPageAndPolicy(t *testing.T) {
	t.Parallel()
	s := newServed(t, time.Minute)
	r := newRequest(routePage, "")
	r.Header.Del("Authorization")
	w := s.serve(t, r)

	page := string(boardengine.ViewerPage())
	if w.Code != http.StatusOK || w.Body.String() != page {
		t.Errorf("GET / status = %d with %d bytes; want 200 with the viewer page", w.Code, w.Body.Len())
	}
	if got := w.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
		t.Errorf("Content-Type = %q; want text/html", got)
	}
	hash := func(element string) string {
		_, rest, _ := strings.Cut(page, "<"+element+">")
		content, _, found := strings.Cut(rest, "</"+element+">")
		if !found {
			t.Fatalf("the page holds no inline %s element", element)
		}
		sum := sha256.Sum256([]byte(content))
		return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	}
	want := "default-src 'none'; script-src " + hash("script") + "; style-src " + hash("style") +
		"; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
	if got := w.Header().Get("Content-Security-Policy"); got != want {
		t.Errorf("Content-Security-Policy = %q; want %q", got, want)
	}
	for _, route := range []string{routePage, routeBoard, routeWrite, routeFile} {
		if !strings.Contains(page, route) {
			t.Errorf("the page does not hold the route %q", route)
		}
	}
}

func testBoardView(t *testing.T) {
	t.Parallel()
	s := newServed(t, time.Minute)
	w := s.serve(t, newRequest(routeBoard, ""))

	view, err := s.board.View()
	if err != nil {
		t.Fatalf("View() error = %v; want nil", err)
	}
	want, err := json.Marshal(view)
	if err != nil {
		t.Fatalf("encode view: %v", err)
	}
	got := decodeReply(t, w)
	if w.Code != http.StatusOK || !got.OK || got.Revision != s.revision(t) {
		t.Errorf("status, ok, revision = %d, %t, %q; want 200, true and the board's revision", w.Code, got.OK, got.Revision)
	}
	if !bytes.Equal(got.Board, want) {
		t.Errorf("board = %s; want %s", got.Board, want)
	}
}

func testWrites(t *testing.T) {
	t.Parallel()
	newFields := func(kind string) map[string]any {
		fields := map[string]any{
			"kind": kind, "title": "New", "labels": []any{"bug"}, "brief": "Brief.", "body": "Body.", "project": "",
		}
		if kind == boardengine.KindTask {
			fields["depends_on"] = []any{"idle"}
		}
		return fields
	}
	upsert := func(slug string, fields map[string]any) func(*boardengine.Board) error {
		return func(b *boardengine.Board) error {
			payload := map[string]any{"slug": slug}
			for name, value := range fields {
				payload[name] = value
			}
			_, err := b.UpsertTaskReporting(payload)
			return err
		}
	}
	setStatus := func(slug string, status *string) func(*boardengine.Board) error {
		return func(b *boardengine.Board) error {
			_, err := b.SetStatusReleasingProject(slug, status)
			return err
		}
	}
	draft := boardengine.StatusDraft
	edit := map[string]any{"title": "Renamed", "body": "Edited."}
	tests := []struct {
		name   string
		op     string
		slug   string
		fields map[string]any
		// verb is the board call the matching command makes.
		verb func(*boardengine.Board) error
	}{
		{"CreateTask", opCreate, "new", newFields(boardengine.KindTask), upsert("new", newFields(boardengine.KindTask))},
		{"CreateNote", opCreate, "new", newFields(boardengine.KindNote), upsert("new", newFields(boardengine.KindNote))},
		{"Edit", opEdit, "drafted", edit, upsert("drafted", edit)},
		{"Release", opRelease, "drafted", nil, setStatus("drafted", nil)},
		{"Promote", opPromote, "idea", nil, func(b *boardengine.Board) error {
			_, err := b.PromoteTo("idea", "", nil)
			return err
		}},
		{"Draft", opDraft, "idle", nil, setStatus("idle", &draft)},
		{"Undraft", opUndraft, "drafted", nil, setStatus("drafted", nil)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := newServed(t, time.Minute)
			twin := newServed(t, time.Minute)
			request := writeRequest{Op: tt.op, Slug: tt.slug, Fields: tt.fields}
			if tt.op != opCreate {
				request.Revision = s.entry(t, tt.slug).Revision
			}

			code, got := s.write(t, request)

			if code != http.StatusOK || !got.OK {
				t.Fatalf("status = %d, error = %q; want 200", code, got.Error)
			}
			if err := tt.verb(twin.board); err != nil {
				t.Fatalf("twin write: %v", err)
			}
			if s.boardJSON(t) != twin.boardJSON(t) {
				t.Errorf("board.json = %s; want %s", s.boardJSON(t), twin.boardJSON(t))
			}
			if want := s.entry(t, tt.slug); got.Entry == nil || got.Entry.Slug != tt.slug || got.Entry.Revision != want.Revision {
				t.Errorf("entry = %+v; want the fresh %+v", got.Entry, want)
			}
		})
	}

	t.Run("EditFromAnsweredRevision", func(t *testing.T) {
		t.Parallel()
		s := newServed(t, time.Minute)
		revision := s.entry(t, "drafted").Revision
		for _, title := range []string{"First", "Second"} {
			code, got := s.write(t, writeRequest{
				Op: opEdit, Slug: "drafted", Revision: revision, Fields: map[string]any{"title": title},
			})
			if code != http.StatusOK {
				t.Fatalf("edit to %q: status = %d, error = %q; want 200", title, code, got.Error)
			}
			revision = got.Entry.Revision
		}
		if got := s.entry(t, "drafted").Title; got != "Second" {
			t.Errorf("title = %q; want Second", got)
		}
	})
}

func testRefusedWrites(t *testing.T) {
	t.Parallel()
	const releaseFirst = ": way forward: release it first, or leave it"
	tests := []struct {
		name   string
		op     string
		slug   string
		fields map[string]any
		// noRevision sends the write without the entry's revision.
		noRevision bool
		want       string
	}{
		{name: "DraftWithStatus", op: opDraft, slug: "parked",
			want: `draft takes a task with no status; entry "parked" has status "parked"` + releaseFirst},
		{name: "UndraftWithoutStatus", op: opUndraft, slug: "idle",
			want: `entry "idle" has no status, so it is released already and nothing was written`},
		{name: "UndraftRunning", op: opUndraft, slug: "running",
			want: `entry "running" is held by a run (status "running · Webster"): way forward: clear it with lym board set-status`},
		{name: "UndraftOtherStatus", op: opUndraft, slug: "parked",
			want: `undraft takes a draft task; entry "parked" has status "parked": way forward: release it with the page's release`},
		{name: "DraftNote", op: opDraft, slug: "idea",
			want: `entry "idea" is a note, and the page's draft takes a task: way forward: set a note's or project's status with lym board set-status`},
		{name: "UndraftNote", op: opUndraft, slug: "idea",
			want: `entry "idea" is a note, and the page's undraft takes a task: way forward: set a note's or project's status with lym board set-status`},
		{name: "ReleaseNote", op: opRelease, slug: "idea",
			want: `entry "idea" is a note, and the page's release takes a task: way forward: set a note's or project's status with lym board set-status`},
		{name: "ReleaseRunning", op: opRelease, slug: "running",
			want: `entry "running" is held by a run (status "running · Webster"), and a release from the page would let its parent's dobby start it while the run holds its pair: way forward: release it with lym board set-status`},
		{name: "PromoteTask", op: opPromote, slug: "drafted",
			want: `entry "drafted" is a task already, and only a note is promoted: way forward: edit it, or promote a note`},
		{name: "EditAbsentWithoutRevision", op: opEdit, slug: "ghost", noRevision: true,
			want: `edit of entry "ghost" carries no revision, so nothing was written: way forward: reload the board and act on what it holds now`},
		{name: "UnknownOp", op: "remove", slug: "idle",
			want: `unknown op "remove": the ops are create, edit, promote, release, draft and undraft`},
		{name: "UnknownField", op: opEdit, slug: "idle", fields: map[string]any{"status": "done"},
			want: `edit takes no field "status": the fields it takes are: title, labels, brief, body, project, depends_on`},
		{name: "FieldOnStatusOp", op: opRelease, slug: "drafted", fields: map[string]any{"title": "x"},
			want: `release takes no field "title": the fields it takes are: none`},
		{name: "EditRunningTitle", op: opEdit, slug: "running", fields: map[string]any{"title": "Other"},
			want: (&boardengine.RunLockedError{Slug: "running", Status: runningStatus}).Error()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := newServed(t, time.Minute)
			request := writeRequest{Op: tt.op, Slug: tt.slug, Fields: tt.fields}
			if !tt.noRevision {
				request.Revision = s.entry(t, tt.slug).Revision
			}
			before := s.boardJSON(t)

			code, got := s.write(t, request)

			if code != http.StatusUnprocessableEntity || got.OK || got.Error != tt.want {
				t.Errorf("status = %d, error = %q; want 422, %q", code, got.Error, tt.want)
			}
			if s.boardJSON(t) != before {
				t.Errorf("a refused write changed board.json")
			}
		})
	}
}

func testStaleWrites(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		op   string
		slug string
		// removed removes the entry after its revision is read; otherwise its title changes.
		removed bool
		// wantMessage is a part of the refusal that names what happened to the entry.
		wantMessage string
	}{
		{name: "CreateOfExistingSlug", op: opCreate, slug: "idle", wantMessage: "already exists"},
		{name: "EditOlderRevision", op: opEdit, slug: "drafted", wantMessage: "changed since"},
		{name: "ReleaseOlderRevision", op: opRelease, slug: "drafted", wantMessage: "changed since"},
		{name: "ReleaseRemoved", op: opRelease, slug: "drafted", removed: true, wantMessage: "was removed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := newServed(t, time.Minute)
			request := writeRequest{Op: tt.op, Slug: tt.slug}
			if tt.op != opCreate {
				request.Revision = s.entry(t, tt.slug).Revision
				var err error
				if tt.removed {
					err = s.board.RemoveTask(tt.slug)
				} else {
					_, err = s.board.UpsertTask(map[string]any{"slug": tt.slug, "title": "Elsewhere"})
				}
				if err != nil {
					t.Fatalf("change between read and write: %v", err)
				}
			}
			if tt.op != opRelease {
				request.Fields = map[string]any{"title": "Mine"}
			}
			before := s.boardJSON(t)

			code, got := s.write(t, request)

			if code != http.StatusConflict || got.OK || !strings.Contains(got.Error, tt.wantMessage) {
				t.Errorf("status = %d, error = %q; want 409 naming %q", code, got.Error, tt.wantMessage)
			}
			want := s.entry(t, tt.slug)
			switch {
			case want == nil:
				if got.Entry != nil {
					t.Errorf("entry = %+v; want null", got.Entry)
				}
			case got.Entry == nil || got.Entry.Revision != want.Revision:
				t.Errorf("entry = %+v; want the fresh %+v", got.Entry, want)
			}
			if s.boardJSON(t) != before {
				t.Errorf("a stale write changed board.json")
			}
		})
	}
}

// poll starts a long poll after revision and returns the channel its response arrives on.
func (s served) poll(revision string) <-chan *httptest.ResponseRecorder {
	done := make(chan *httptest.ResponseRecorder, 1)
	r := newRequest(routeBoard+"?after="+revision, "")
	go func() {
		w := httptest.NewRecorder()
		s.server.ServeHTTP(w, r)
		done <- w
	}()
	return done
}

func awaitReply(t *testing.T, done <-chan *httptest.ResponseRecorder) reply {
	t.Helper()
	select {
	case w := <-done:
		return decodeReply(t, w)
	case <-time.After(30 * time.Second):
		t.Fatal("the long poll did not answer")
		return reply{}
	}
}

func testLongPoll(t *testing.T) {
	t.Parallel()

	t.Run("BoundPasses", func(t *testing.T) {
		t.Parallel()
		s := newServed(t, 10*time.Millisecond)
		revision := s.revision(t)
		got := awaitReply(t, s.poll(revision))
		if !got.OK || !got.Unchanged || got.Revision != revision || got.Board != nil {
			t.Errorf("answer = %+v; want unchanged at %q", got, revision)
		}
	})

	t.Run("BoardChangedDuringTheWait", func(t *testing.T) {
		t.Parallel()
		s := newServed(t, time.Minute)
		before := s.revision(t)
		done := s.poll(before)
		if _, err := s.board.UpsertTask(map[string]any{"slug": "idle", "title": "Changed"}); err != nil {
			t.Fatalf("change the board: %v", err)
		}
		after := s.revision(t)
		s.server.BoardChanged(after)
		got := awaitReply(t, done)
		if got.Unchanged || got.Revision != after || !bytes.Contains(got.Board, []byte(`"title":"Changed"`)) {
			t.Errorf("answer = %+v; want the changed board at %q", got, after)
		}
	})

	t.Run("Drain", func(t *testing.T) {
		t.Parallel()
		s := newServed(t, time.Hour)
		revision := s.revision(t)
		done := s.poll(revision)
		s.server.beginDrain()
		for _, waiter := range []<-chan *httptest.ResponseRecorder{done, s.poll(revision)} {
			if got := awaitReply(t, waiter); !got.Unchanged {
				t.Errorf("answer = %+v; want unchanged", got)
			}
		}
	})
}

func testFiles(t *testing.T) {
	t.Parallel()
	s := newServed(t, time.Minute)
	design, err := os.ReadFile(filepath.Join(s.dir, "design-idle.md"))
	if err != nil {
		t.Fatalf("read the design file: %v", err)
	}

	w := s.serve(t, newRequest(routeFile+"design-idle.md?t="+testToken, ""))
	if w.Code != http.StatusOK || w.Body.String() != string(design) {
		t.Errorf("status = %d, body = %q; want 200 with the design file", w.Code, w.Body)
	}
	if got := w.Header().Get("Content-Type"); got != "text/plain; charset=utf-8" {
		t.Errorf("Content-Type = %q; want text/plain; charset=utf-8", got)
	}
	for _, name := range []string{"README.md", boardengine.BoardFileRel(), "a/b.md", "a%2Fb.md"} {
		if w := s.serve(t, newRequest(routeFile+name+"?t="+testToken, "")); w.Code != http.StatusNotFound {
			t.Errorf("GET %s%s status = %d; want 404", routeFile, name, w.Code)
		}
	}
}
