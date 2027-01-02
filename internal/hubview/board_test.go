// board_test.go covers the board panel and the route that serves the board's files.

package hubview

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// boardTestHub returns a hub over a real board in a temp hub directory.
// The board holds an open project with a nested one that has an approved goal, a held project and a done one.
// It also holds a running task and a task with a design file and a decision record.
// That task and the nested project came from a dossier whose report is stored.
// It holds a released action that a task waits on, a done action and a parked draft action.
// It holds a recurring note stored under another type label than chore.
// The rest are a draft, a parked task, a done task and a note.
func boardTestHub(t *testing.T) Hub {
	t.Helper()
	hubPath := boardkit.HubWithBoardConfig(t)
	boardDir := fabriclayout.BoardDir(hubPath)
	boardkit.WriteBoard(t, boardDir,
		`{"id":1,"handle":"P1","slug":"alpha","title":"Alpha","kind":"project","labels":["enhancement"],"beam":true,"brief":"Alpha brief."}`,
		`{"id":2,"handle":"P2","slug":"beta","title":"Beta","kind":"project","labels":["bug"],"project":"alpha","dossiers":["study"],`+
			`"body":"## Goal\n\nWin **big**.\n\n## Checks\n\n- M1 must\n  - run: make\n  - expect: exit code 0\n",`+
			`"budget":{"hours":900,"runs":9,"evaluations":3},"goal_approved":"2029-12-30T12:00:00Z"}`,
		`{"id":3,"handle":"P3","slug":"gamma","title":"Gamma","kind":"project","labels":["bug"],"status":"done"}`,
		`{"id":4,"handle":"P4","slug":"hold","title":"Hold","kind":"project","labels":["bug"],"parked":"waits on review"}`,
		`{"id":5,"handle":"T1","slug":"wip","title":"Running thing","kind":"task","labels":["bug"],"project":"alpha","profile":"fast","status":"running · loom"}`,
		`{"id":6,"handle":"T2","slug":"ready1","title":"Ready one","kind":"task","labels":["bug"],"brief":"Ready brief.",`+
			`"body":"# Ready body\n\n<script>alert(1)</script>\n","discussed":true,"dossiers":["study"],"created":"2029-12-29T12:00:00Z"}`,
		`{"id":7,"handle":"T3","slug":"later","title":"Later","kind":"task","labels":["bug"],"depends_on":["ready1"]}`,
		`{"id":8,"handle":"T4","slug":"drafty","title":"Drafty","kind":"task","labels":["bug"],"status":"draft"}`,
		`{"id":9,"handle":"T5","slug":"parkedtask","title":"Parked task","kind":"task","labels":["bug"],"parked":"needs a decision"}`,
		`{"id":10,"handle":"T6","slug":"finished","title":"Finished","kind":"task","labels":["bug"],"status":"done"}`,
		`{"id":11,"handle":"B1","slug":"bugnote","title":"Bug note","kind":"note","labels":["bug"],"priority":"high","brief":"A bug."}`,
		`{"id":12,"handle":"T7","slug":"betatask","title":"Beta task","kind":"task","labels":["bug"],"project":"beta","depends_on":["ship"]}`,
		`{"id":13,"handle":"A1","slug":"ship","title":"Ship it","kind":"action","labels":[],"script":"deploy","depends_on":["ready1"]}`,
		`{"id":14,"handle":"A2","slug":"shipped","title":"Shipped","kind":"action","labels":[],"script":"deploy","status":"done",`+
			`"action_commit":"1a2b3c4d5e6f","action_settled":"2029-12-30T10:20:00Z"}`,
		`{"id":15,"handle":"B2","slug":"upkeep","title":"Upkeep","kind":"note","labels":["bug"],"recur":"weekly","recur_filed":"2026w51"}`,
		`{"id":16,"handle":"A3","slug":"shiplater","title":"Ship later","kind":"action","labels":[],"script":"deploy","status":"draft","parked":"after the review"}`,
	)
	files := map[string]string{
		"design-ready1.md":   "# Ready body\n\n<script>alert(1)</script>\n",
		"decision-ready1.md": "# Sketch\n",
		"dossier/study.md":   "# Report\n",
	}
	for name, content := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(boardDir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(boardDir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return Hub{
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
}

func TestBoardPanel(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	hub := boardTestHub(t)
	render := func(t *testing.T, hub Hub, query url.Values) string {
		t.Helper()
		var page strings.Builder
		err := boardPanel{}.Render(&page, PanelRequest{
			Hub: hub, Hubs: []Hub{hub}, Layout: boardPanelName, Size: Size{Width: gridColumns, Height: 11}, Query: query, Now: inboxTestNow,
		})
		if err != nil {
			t.Fatalf("Render() error = %v", err)
		}
		return html.UnescapeString(page.String())
	}
	wantHolds := func(t *testing.T, page string, wants ...string) {
		t.Helper()
		for _, want := range wants {
			if !strings.Contains(page, want) {
				t.Errorf("Render() = %s; want it to hold %q", page, want)
			}
		}
	}
	wantLacks := func(t *testing.T, page string, absents ...string) {
		t.Helper()
		for _, absent := range absents {
			if strings.Contains(page, absent) {
				t.Errorf("Render() = %s; want no %q", page, absent)
			}
		}
	}

	t.Run("EveryEntryIsARowOfOneTableUnderItsProjectWithTheRootAndDoneOnesLast", func(t *testing.T) {
		t.Parallel()
		page := render(t, hub, url.Values{boardStateParam: {boardAllStates}})
		previous := -1
		for _, handle := range []string{"▾ P1", "T1", "▾ P2", "T7", "▾ P4", "▾ P0", "A1", "T2", "T3", "T4", "B1", "P3"} {
			at := strings.Index(page, ">"+handle+"</a>")
			if at < 0 || at < previous {
				t.Errorf("Render() = %s; want %q after the rows before it", page, handle)
			}
			previous = at
		}
		if got := strings.Count(page, "<table"); got != 1 {
			t.Errorf("Render() holds %d tables; want 1", got)
		}
		wantHolds(t, page,
			"<tr><th>Handle</th><th>Type</th><th>Title</th><th>State</th><th>Waits on</th><th>Recipe</th><th>Revised</th><th>Actions</th></tr>",
			`<span class="tag">beam</span>`, `<span class="tag" title="waits on review">parked</span>`,
			`<span class="tag goal">GOAL: working towards it</span>`)
		if got := strings.Count(page, "GOAL: "); got != 1 {
			t.Errorf("Render() holds %d goal marks; want the one of the project with a goal", got)
		}
	})

	t.Run("RowShowsTypeTitleStateAndWaits", func(t *testing.T) {
		t.Parallel()
		page := render(t, hub, url.Values{boardStateParam: {boardAllStates}})
		for _, tt := range []struct{ handle, holds string }{
			{"T1", `<td title="bug">bug</td><td title="Running thing">Running thing</td><td title="loom"><span class="state-running">running</span> ` +
				`<a href="/h/aa/l/runs?run=wip">loom</a></td><td></td><td title="darn (fast)">darn (fast)</td>`},
			{"T2", `<td><span class="state-ready">ready</span></td><td></td>`},
			{"T3", `<td><span class="state-waiting">waiting</span></td><td title="T2">T2</td>`},
			{"T4", `<span class="state-draft">draft</span>`},
			{"T5", `<td title="needs a decision"><span class="state-parked">parked</span></td>`},
			{"T6", `<span class="state-done">done</span>`},
			{"A1", `<td title="action">action</td><td title="Ship it">Ship it</td><td><span class="state-waiting">waiting</span></td><td title="T2">T2</td>`},
			{"A2", `<td title="commit 1a2b3c4d5e · settled 2029-12-30 10:20 UTC"><span class="state-done">done</span></td>`},
			{"A3", `<td title="after the review"><span class="state-parked">parked</span></td>`},
			{"C1", `<td title="task, weekly, last 2026w51, next `},
			{"C1", `<span class="state-scheduled">20`},
		} {
			_, rest, _ := strings.Cut(page, ">"+tt.handle+"</a>")
			row, _, _ := strings.Cut(rest, "</tr>")
			if !strings.Contains(row, tt.holds) {
				t.Errorf("row of %s = %s; want it to hold %q", tt.handle, row, tt.holds)
			}
		}
	})

	t.Run("FiltersPickEntriesByStateAndTypeAndHideDoneOnesByDefault", func(t *testing.T) {
		t.Parallel()
		page := render(t, hub, nil)
		wantHolds(t, page, `href="/h/aa/l/board?board-state=done"`, `href="/h/aa/l/board?board-type=action"`)
		for _, tt := range []struct {
			query  url.Values
			holds  []string
			hidden []string
		}{
			{nil, []string{"T1", "T2", "A1", "▾ P4"}, []string{"T6", "A2", "P3"}},
			{url.Values{boardStateParam: {"done"}}, []string{"T6", "A2", "P3"}, []string{"T1", "T2", "▾ P1"}},
			{url.Values{boardStateParam: {"parked"}, boardTypeParam: {"action"}}, []string{"A3"}, []string{"A1", "T5"}},
			{url.Values{boardStateParam: {"ready"}, boardFormParam: {"edit:drafty"}}, []string{"T2", "T4"}, []string{"T5"}},
		} {
			page := render(t, hub, tt.query)
			for _, handle := range tt.holds {
				wantHolds(t, page, ">"+handle+"</a>")
			}
			for _, handle := range tt.hidden {
				wantLacks(t, page, ">"+handle+"</a>")
			}
		}
	})

	t.Run("FoldAndExpansionComeFromTheQueryAndLinkThePanelAlone", func(t *testing.T) {
		t.Parallel()
		page := render(t, hub, nil)
		wantHolds(t, page,
			`href="/h/aa/l/board?board-fold=alpha"`,
			`hx-get="/h/aa/p/board?h=11&l=board&w=12&board-fold=alpha"`,
			`hx-push-url="/h/aa/l/board?board-fold=alpha"`,
			`hx-target="closest .panel"`,
			`href="/h/aa/l/board?board-open=ready1"`,
		)
		wantLacks(t, page, `<tr class="detail">`)

		folded := render(t, hub, url.Values{boardFoldParam: {"alpha"}})
		wantHolds(t, folded, "▸ P1</a>", `href="/h/aa/l/board"`)
		wantLacks(t, folded, "Running thing")

		wantHolds(t, render(t, hub, url.Values{boardOpenParam: {"beta,bugnote,alpha,ship"}}),
			"Win <strong>big</strong>.", "No check has been tried yet", "<li>M1, a must: not answered yet · make</li>",
			"of 900 hours, 0 of 9 runs and 0 of 3 evaluations.", "<p>Alpha brief.</p>", "<li>priority: high</li>",
			"<li>script: deploy</li>", "<li>waited on by: T7</li>", "<li>status: released</li>",
			`<a href="/h/aa/b/dossier%2Fstudy.md" target="_blank" rel="noopener">`)

		expanded := render(t, hub, url.Values{boardOpenParam: {"ready1"}})
		wantHolds(t, expanded,
			`<tr class="detail">`, "<p>Ready brief.</p>", "<li>slug: ready1</li>", "<li>age: 3d</li>",
			"<li>created: 2029-12-29T12:00:00Z</li>", "<h1>Ready body</h1>", "queue place: ",
			`<a href="/h/aa/b/design-ready1.md" target="_blank" rel="noopener">`,
			`<a href="/h/aa/b/decision-ready1.md" target="_blank" rel="noopener">`,
			`<a href="/h/aa/b/dossier%2Fstudy.md" target="_blank" rel="noopener">`,
			`href="/h/aa/l/board"`,
		)
		wantLacks(t, expanded, "<script>", "alert(1)")
		if got := strings.Count(expanded, `<tr class="detail">`); got != 1 {
			t.Errorf("Render() holds %d expanded rows; want 1", got)
		}
	})

	t.Run("BoardThatIsNotReadShowsWhy", func(t *testing.T) {
		t.Parallel()
		page := render(t, Hub{Shortname: "aa"}, nil)
		wantHolds(t, page, `<p class="cause">the board of this hub cannot be read: this hub's board is not read here</p>`)
	})

	t.Run("FileRouteServesListedFilesAndRefusesTheRest", func(t *testing.T) {
		t.Parallel()
		server := NewServer(ServerConfig{Token: "secret", Port: 4321, ListHubs: func([]string) []Hub { return []Hub{hub} }})
		get := func(target string) (int, string) {
			request := httptest.NewRequest(http.MethodGet, Origin(4321)+target, nil)
			request.AddCookie(&http.Cookie{Name: CookieName(4321), Value: "secret"})
			recorder := httptest.NewRecorder()
			server.ServeHTTP(recorder, request)
			return recorder.Code, recorder.Body.String()
		}
		for _, tt := range []struct {
			target string
			status int
			holds  string
		}{
			{"/h/aa/b/design-ready1.md", http.StatusOK, "<h1>Ready body</h1>"},
			{"/h/aa/b/decision-ready1.md", http.StatusOK, "<h1>Sketch</h1>"},
			{"/h/aa/b/dossier%2Fstudy.md", http.StatusOK, "<h1>Report</h1>"},
			{"/h/aa/b/board.json", http.StatusNotFound, "Board layout"},
			{"/h/aa/b/dossier%2Funnamed.md", http.StatusNotFound, "Board layout"},
		} {
			status, body := get(tt.target)
			if status != tt.status || !strings.Contains(body, tt.holds) {
				t.Errorf("GET %s = %d %q; want %d holding %q", tt.target, status, body, tt.status, tt.holds)
			}
		}
	})
}
