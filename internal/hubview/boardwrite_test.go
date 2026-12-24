// boardwrite_test.go covers the route that writes the board from the Board panel, in process over a real board.

package hubview

import (
	"bytes"
	"errors"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/formkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	writeTestToken = "secret"
	writeTestPort  = 4321
	// readyBody is the stored body of the entry the field rows edit.
	readyBody = "Body one.\nSecond line.\n"
)

// boardFixture is a server over a hub with a real board.
type boardFixture struct {
	hub       Hub
	server    *Server
	boardFile string
}

// newBoardFixture returns a fixture whose hub holds an area label, a parked project and the entries the rows read.
// wrap may replace the hub the server is handed.
func newBoardFixture(t *testing.T, wrap func(Hub) Hub) *boardFixture {
	t.Helper()
	hubPath := boardkit.HubWithBoardConfig(t)
	configFile := configengine.ConfigFile(fabriclayout.BoltDir(hubPath), "board")
	withArea := strings.Replace(boardengine.ConfigTemplate(), "labels: {}", "labels:\n  area: An area", 1)
	if err := os.WriteFile(configFile, []byte(withArea), 0o644); err != nil {
		t.Fatal(err)
	}
	boardDir := fabriclayout.BoardDir(hubPath)
	boardkit.WriteBoard(t, boardDir,
		`{"id":1,"handle":"P1","slug":"alpha","title":"Alpha","kind":"project","labels":["enhancement"]}`,
		`{"id":2,"handle":"P2","slug":"hold","title":"Hold","kind":"project","labels":["bug"],"parked":"waits on review"}`,
		`{"id":3,"handle":"T1","slug":"ready1","title":"Ready one","kind":"task","labels":["bug","area"],"brief":"Brief one.",`+
			`"body":"Body one.\nSecond line.\n"}`,
		`{"id":4,"handle":"T2","slug":"ready2","title":"Ready two","kind":"task","labels":["bug"]}`,
		`{"id":5,"handle":"T3","slug":"drafty","title":"Drafty","kind":"task","labels":["bug"],"status":"draft"}`,
		`{"id":6,"handle":"T4","slug":"waiting","title":"Waiting","kind":"task","labels":["bug"],"status":"waiting"}`,
		`{"id":7,"handle":"T5","slug":"running","title":"Running","kind":"task","labels":["bug"],"status":"running · loom"}`,
		`{"id":8,"handle":"B1","slug":"idea","title":"Idea","kind":"note","labels":["bug"],"brief":"An idea."}`,
		`{"id":9,"handle":"A1","slug":"ship","title":"Ship it","kind":"action","labels":[],"script":"deploy","status":"failed"}`,
	)
	hub := Hub{
		Shortname: "aa", Path: hubPath, ConfigDirs: configengine.Dirs{Board: t.TempDir()},
		OpenBoard: func() (*boardengine.Board, error) {
			cfg, err := boardengine.HubConfig(hubPath)
			if err != nil {
				return nil, err
			}
			cfg.SkipGit, cfg.SkipPush = true, true
			return boardengine.New(cfg), nil
		},
	}
	served := hub
	if wrap != nil {
		served = wrap(hub)
	}
	return &boardFixture{
		hub: hub, boardFile: filepath.Join(boardDir, boardengine.BoardFileRel()),
		server: NewServer(ServerConfig{Token: writeTestToken, Port: writeTestPort, ListHubs: func([]string) []Hub { return []Hub{served} }}),
	}
}

// do sends one request as the server's own page would.
func (f *boardFixture) do(method, target string, form url.Values) *httptest.ResponseRecorder {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	request := httptest.NewRequest(method, Origin(writeTestPort)+target, body)
	request.AddCookie(&http.Cookie{Name: CookieName(writeTestPort), Value: writeTestToken})
	if form != nil {
		request.Header.Set("Origin", Origin(writeTestPort))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	recorder := httptest.NewRecorder()
	f.server.ServeHTTP(recorder, request)
	return recorder
}

// panel returns the Board panel's markup for the page query.
func (f *boardFixture) panel(t *testing.T, query url.Values) string {
	t.Helper()
	recorder := f.do(http.MethodGet, "/h/aa/p/board?l=board&w=12&h=11&"+query.Encode(), nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET the Board panel = %d, %s; want 200", recorder.Code, recorder.Body.String())
	}
	return recorder.Body.String()
}

// openForm returns the form the panel shows open under name.
func (f *boardFixture) openForm(t *testing.T, name string) formkit.Form {
	t.Helper()
	return formNamed(t, f.panel(t, url.Values{boardFormParam: {name}}), name)
}

// formNamed returns the form of markup that posts the board-form value name.
func formNamed(t *testing.T, markup, name string) formkit.Form {
	t.Helper()
	return formkit.Find(t, markup, func(form formkit.Form) bool { return form.Values.Get(boardFormParam) == name })
}

// button returns the one-click form of op on the entry slug.
func (f *boardFixture) button(t *testing.T, op, slug string) formkit.Form {
	t.Helper()
	return formkit.Find(t, f.panel(t, nil), func(form formkit.Form) bool {
		return strings.Contains(form.Action, "/board/"+op+"?") && form.Values.Get("slug") == slug && !form.Values.Has(boardFormParam)
	})
}

// post sends form to its own action URL, as the panel's page would.
func (f *boardFixture) post(form formkit.Form) *httptest.ResponseRecorder {
	return f.do(http.MethodPost, form.Action, form.Values)
}

// postOp posts values to the route of op with the tile's own query.
func (f *boardFixture) postOp(op string, values url.Values) *httptest.ResponseRecorder {
	return f.do(http.MethodPost, "/h/aa/board/"+op+"?l=board&w=12&h=11", values)
}

// board opens the hub's board, as a write by another session would.
func (f *boardFixture) board(t *testing.T) *boardengine.Board {
	t.Helper()
	board, _, err := f.hub.board()
	if err != nil {
		t.Fatal(err)
	}
	return board
}

// entry returns the entry slug of the board's current view.
func (f *boardFixture) entry(t *testing.T, slug string) boardengine.ViewEntry {
	t.Helper()
	view, err := f.board(t).View()
	if err != nil {
		t.Fatal(err)
	}
	entry, found := entryOf(view, slug)
	if !found {
		t.Fatalf("the board holds no entry %q", slug)
	}
	return entry
}

// stored returns the bytes of the board's store.
func (f *boardFixture) stored(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(f.boardFile)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestBoardWrites(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("RefusalsChangeNothing", func(t *testing.T) {
		t.Parallel()
		fx := newBoardFixture(t, nil)
		at := func(slug string) string { return fx.entry(t, slug).Revision }
		tests := []struct {
			name   string
			op     string
			values func() url.Values
			status int
			want   string
		}{
			{"DraftOfATaskWithAStatus", "draft", func() url.Values {
				return url.Values{"slug": {"waiting"}, "revision": {at("waiting")}}
			}, http.StatusUnprocessableEntity, `draft takes a task or an action with no status; entry "waiting" has status "waiting"`},
			{"ReleaseOfAReleasedTask", "release", func() url.Values {
				return url.Values{"slug": {"ready2"}, "revision": {at("ready2")}}
			}, http.StatusUnprocessableEntity, `entry "ready2" has no status, so it is released already`},
			{"ReleaseOfARunTask", "release", func() url.Values {
				return url.Values{"slug": {"running"}, "revision": {at("running")}}
			}, http.StatusUnprocessableEntity, `entry "running" is held by a run`},
			{"ReleaseOfANote", "release", func() url.Values {
				return url.Values{"slug": {"idea"}, "revision": {at("idea")}}
			}, http.StatusUnprocessableEntity, `entry "idea" is a note, and the panel's release takes a task`},
			{"DraftOfANote", "draft", func() url.Values {
				return url.Values{"slug": {"idea"}, "revision": {at("idea")}}
			}, http.StatusUnprocessableEntity, `entry "idea" is a note, and the panel's draft takes a task`},
			{"PromoteOfATask", "promote", func() url.Values {
				return url.Values{"slug": {"ready1"}, "revision": {at("ready1")}}
			}, http.StatusUnprocessableEntity, `entry "ready1" is a task already`},
			{"CreateWithARevision", "create", func() url.Values {
				return url.Values{"slug": {"fresh"}, "revision": {"x"}, "title": {"Fresh"}}
			}, http.StatusUnprocessableEntity, `create of entry "fresh" carries a revision`},
			{"EditWithNoRevision", "edit", func() url.Values {
				return url.Values{"slug": {"ghost"}, "title": {"T"}}
			}, http.StatusUnprocessableEntity, `edit of entry "ghost" carries no revision`},
			{"EditThatChangesNothing", "edit", func() url.Values {
				return url.Values{"slug": {"ready1"}, "revision": {at("ready1")}, "title": {"Ready one"}, "was-title": {openingDigest("Ready one")}}
			}, http.StatusUnprocessableEntity, `edit of entry "ready1" changes no field`},
			{"EditOfARunTask", "edit", func() url.Values {
				return url.Values{"slug": {"running"}, "revision": {at("running")}, "title": {"Other"}}
			}, http.StatusUnprocessableEntity, "running"},
			{"ParkWithNeitherField", "park", func() url.Values {
				return url.Values{"slug": {"ready1"}, "revision": {at("ready1")}, "reason": {""}, "parking": {""}}
			}, http.StatusUnprocessableEntity, "a reason or a parking project, and exactly one"},
			{"ParkWithBothFields", "park", func() url.Values {
				return url.Values{"slug": {"ready1"}, "revision": {at("ready1")}, "reason": {"why"}, "parking": {"hold"}}
			}, http.StatusUnprocessableEntity, "a reason or a parking project, and exactly one"},
			{"ParkUnderAProjectThatIsNotParked", "park", func() url.Values {
				return url.Values{"slug": {"ready1"}, "revision": {at("ready1")}, "parking": {"alpha"}}
			}, http.StatusUnprocessableEntity, `project "alpha" is not a parked project`},
			{"QueueBeforeWithNoAnchor", "queue", func() url.Values {
				return url.Values{"slug": {"ready1"}, "revision": {at("ready1")}, "place": {"before"}}
			}, http.StatusUnprocessableEntity, "names no anchor"},
			{"RemoveOfATask", "remove", func() url.Values {
				return url.Values{"slug": {"ready1"}, "revision": {at("ready1")}}
			}, http.StatusUnprocessableEntity, `entry "ready1" is a task, and the panel removes an action alone`},
			{"UnknownOp", "drop", func() url.Values {
				return url.Values{"slug": {"ready1"}, "revision": {"x"}}
			}, http.StatusNotFound, "use one of create, edit, release"},
		}
		for _, tt := range tests {
			before := fx.stored(t)
			recorder := fx.postOp(tt.op, tt.values())
			if body := html.UnescapeString(recorder.Body.String()); recorder.Code != tt.status || !strings.Contains(body, tt.want) {
				t.Errorf("%s: POST %s = %d, %s; want %d holding %q", tt.name, tt.op, recorder.Code, body, tt.status, tt.want)
			}
			if !bytes.Equal(fx.stored(t), before) {
				t.Errorf("%s: board.json changed through a refused write", tt.name)
			}
		}
	})

	t.Run("StaleWritesAnswerTheFreshEntryBesideTheEdit", func(t *testing.T) {
		t.Parallel()
		fx := newBoardFixture(t, nil)
		form := fx.openForm(t, "edit:ready1")
		drafty := fx.button(t, "release", "drafty")
		taking := fx.openForm(t, "new")

		if _, err := fx.board(t).UpsertTaskReporting(map[string]any{"slug": "ready1", "title": "Their title", "body": "Their body\n"}); err != nil {
			t.Fatal(err)
		}
		form.Values.Set("title", "My title")
		recorder := fx.post(form)
		if recorder.Code != http.StatusConflict {
			t.Fatalf("stale edit = %d, %s; want 409", recorder.Code, recorder.Body.String())
		}
		page := html.UnescapeString(recorder.Body.String())
		answered := formNamed(t, recorder.Body.String(), "edit:ready1")
		if answered.Values.Get("title") != "My title" || answered.Values.Get("body") != "Their body\n" ||
			answered.Values.Get("revision") != fx.entry(t, "ready1").Revision ||
			!strings.Contains(page, "title: Their title") || !strings.Contains(page, "save over it") {
			t.Errorf("stale answer = %v in %s; want my title, their body, the fresh revision and their title beside it", answered.Values, page)
		}
		if recorder := fx.post(answered); recorder.Code != http.StatusOK {
			t.Fatalf("save over it = %d, %s; want 200", recorder.Code, recorder.Body.String())
		}
		if entry := fx.entry(t, "ready1"); entry.Title != "My title" || entry.Body != "Their body\n" || entry.Brief != "Brief one." {
			t.Errorf("entry after save over it = %q, %q, %q; want my title, their body and the stored brief", entry.Title, entry.Body, entry.Brief)
		}

		before := fx.stored(t)
		if err := fx.board(t).RemoveTask("drafty"); err != nil {
			t.Fatal(err)
		}
		removed := fx.post(drafty)
		if body := html.UnescapeString(removed.Body.String()); removed.Code != http.StatusConflict || !strings.Contains(body, "was removed") {
			t.Errorf("release of a removed entry = %d, %s; want 409 saying it was removed", removed.Code, body)
		}
		if bytes.Equal(fx.stored(t), before) {
			t.Fatal("the removal changed nothing")
		}

		taking.Values.Set("kind", "task")
		taking.Values.Set("title", "Again")
		taking.Values.Set("slug", "ready1")
		taken := fx.post(taking)
		if taken.Code != http.StatusConflict {
			t.Fatalf("create on a taken slug = %d, %s; want 409", taken.Code, taken.Body.String())
		}
		again := formNamed(t, taken.Body.String(), "new")
		if again.Values.Get("title") != "Again" || again.Values.Get("slug") != "ready1" || again.Values.Has("revision") ||
			strings.Contains(taken.Body.String(), "save over it") || !strings.Contains(taken.Body.String(), "board-form=edit%3Aready1") {
			t.Errorf("taken answer = %v in %s; want my text, an editable slug, no revision, no save over it and the edit link",
				again.Values, taken.Body.String())
		}
		again.Values.Set("slug", "again-one")
		created := fx.post(again)
		if created.Code != http.StatusOK || !strings.Contains(created.Header().Get("HX-Push-Url"), "board-open=again-one") {
			t.Errorf("create on a free slug = %d, %s with push %q; want 200 and the entry expanded",
				created.Code, html.UnescapeString(created.Body.String()), created.Header().Get("HX-Push-Url"))
		}
		if entry := fx.entry(t, "again-one"); entry.Title != "Again" || entry.Kind != boardengine.KindTask {
			t.Errorf("created entry = %+v; want the task Again", entry)
		}
	})

	t.Run("ClosingServerKeepsTheTextInTheForm", func(t *testing.T) {
		t.Parallel()
		fx := newBoardFixture(t, nil)
		form := fx.openForm(t, "edit:ready1")
		fx.server.life.check(true, false, false)
		before := fx.stored(t)
		form.Values.Set("title", "Typed text")
		recorder := fx.post(form)
		if recorder.Code != http.StatusConflict {
			t.Fatalf("write on a closing server = %d, %s; want 409", recorder.Code, recorder.Body.String())
		}
		if answered := formNamed(t, recorder.Body.String(), "edit:ready1"); answered.Values.Get("title") != "Typed text" {
			t.Errorf("answered form = %v; want the typed title kept", answered.Values)
		}
		if !bytes.Equal(fx.stored(t), before) {
			t.Error("board.json changed on a closing server")
		}
	})

	t.Run("UnreadableBoardAfterTheWriteStillAnswersThatItLanded", func(t *testing.T) {
		t.Parallel()
		var opened atomic.Int32
		fx := newBoardFixture(t, func(hub Hub) Hub {
			open := hub.OpenBoard
			hub.OpenBoard = func() (*boardengine.Board, error) {
				if opened.Add(1) > 1 {
					return nil, errors.New("the board went away")
				}
				return open()
			}
			return hub
		})
		before := fx.stored(t)
		recorder := fx.postOp("edit", url.Values{"slug": {"ready1"}, "revision": {fx.entry(t, "ready1").Revision}, "title": {"Written"}})
		if body := recorder.Body.String(); recorder.Code != http.StatusOK || !strings.Contains(body, "landed") || !strings.Contains(body, "the board went away") {
			t.Errorf("write with an unreadable board after it = %d, %s; want 200 saying it landed and why the board does not show", recorder.Code, body)
		}
		if bytes.Equal(fx.stored(t), before) {
			t.Error("board.json did not change though the write landed")
		}
	})

	t.Run("UnreadableBoardBeforeTheWriteWritesNothingAndKeepsTheText", func(t *testing.T) {
		t.Parallel()
		fx := newBoardFixture(t, func(hub Hub) Hub {
			hub.OpenBoard = func() (*boardengine.Board, error) { return nil, errors.New("the board is gone") }
			return hub
		})
		before := fx.stored(t)
		recorder := fx.postOp("edit", url.Values{"slug": {"ready1"}, "revision": {"x"}, "title": {"Typed"}, "was-title": {"d"}})
		if body := recorder.Body.String(); recorder.Code != http.StatusUnprocessableEntity || !strings.Contains(body, "data-draft") ||
			!strings.Contains(body, "Typed") || !strings.Contains(body, "the board is gone") {
			t.Errorf("write with an unreadable board = %d, %s; want 422 with the cause and the typed text in a draft form", recorder.Code, body)
		}
		if !bytes.Equal(fx.stored(t), before) {
			t.Error("board.json changed though the board could not be read")
		}
	})

	t.Run("LandedWritesChangeWhatTheyAskForAndKeepTheRestAsStored", func(t *testing.T) {
		t.Parallel()
		fx := newBoardFixture(t, nil)
		typed := fx.openForm(t, "type:ready1")
		typed.Values.Set("type", "feature")
		if recorder := fx.post(typed); recorder.Code != http.StatusOK {
			t.Fatalf("type change = %d, %s; want 200", recorder.Code, recorder.Body.String())
		}
		entry := fx.entry(t, "ready1")
		if !slices.Equal(entry.Types, []string{"feature"}) || !slices.Equal(entry.Areas, []string{"area"}) ||
			entry.Brief != "Brief one." || entry.Body != readyBody {
			t.Errorf("entry after a type change = %v, %v, %q, %q; want the type swapped and the area, brief and body as stored",
				entry.Types, entry.Areas, entry.Brief, entry.Body)
		}

		edit := fx.openForm(t, "edit:ready1")
		edit.Values.Set("body", strings.ReplaceAll(readyBody, "\n", "\r\n"))
		edit.Values.Set("brief", "")
		if recorder := fx.post(edit); recorder.Code != http.StatusOK {
			t.Fatalf("edit with a posted line end = %d, %s; want 200", recorder.Code, recorder.Body.String())
		}
		if entry := fx.entry(t, "ready1"); entry.Body != readyBody || entry.Brief != "" {
			t.Errorf("entry after the edit = %q, %q; want the body as stored and the brief cleared", entry.Body, entry.Brief)
		}

		if recorder := fx.post(fx.button(t, "release", "ship")); recorder.Code != http.StatusOK {
			t.Fatalf("release of an action = %d, %s; want 200", recorder.Code, recorder.Body.String())
		}
		action, _, err := fx.board(t).GetTask("ship")
		if err != nil || action.Status != nil || action.OperatorRelease != "deploy" {
			t.Errorf("released action = status %v, stamp %q, %v; want no status and the stamp deploy", action.Status, action.OperatorRelease, err)
		}
		if recorder := fx.post(fx.button(t, "remove", "ship")); recorder.Code != http.StatusOK {
			t.Fatalf("remove of an action = %d, %s; want 200", recorder.Code, recorder.Body.String())
		}
		if _, found, err := fx.board(t).GetTask("ship"); found || err != nil {
			t.Errorf("GetTask(ship) after its removal = found %t, %v; want none", found, err)
		}
	})
}
