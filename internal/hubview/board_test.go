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
// It holds a released action that a task waits on, a done action and a parked draft action.
// It holds a recurring note stored under another type label than chore.
// The rest are a draft, a parked task, a done task and a note.
func boardTestHub(t *testing.T) Hub {
	t.Helper()
	hubPath := boardkit.HubWithBoardConfig(t)
	boardDir := fabriclayout.BoardDir(hubPath)
	boardkit.WriteBoard(t, boardDir,
		`{"id":1,"handle":"P1","slug":"alpha","title":"Alpha","kind":"project","labels":["enhancement"],"beam":true,"brief":"Alpha brief."}`,
		`{"id":2,"handle":"P2","slug":"beta","title":"Beta","kind":"project","labels":["bug"],"project":"alpha",`+
			`"body":"## Goal\n\nWin **big**.\n\n## Checks\n\n- M1 must\n  - run: make\n  - expect: exit code 0\n",`+
			`"budget":{"hours":900,"runs":9,"evaluations":3},"goal_approved":"2029-12-30T12:00:00Z"}`,
		`{"id":3,"handle":"P3","slug":"gamma","title":"Gamma","kind":"project","labels":["bug"],"status":"done"}`,
		`{"id":4,"handle":"P4","slug":"hold","title":"Hold","kind":"project","labels":["bug"],"parked":"waits on review"}`,
		`{"id":5,"handle":"T1","slug":"wip","title":"Running thing","kind":"task","labels":["bug"],"project":"alpha","profile":"fast","status":"running · loom"}`,
		`{"id":6,"handle":"T2","slug":"ready1","title":"Ready one","kind":"task","labels":["bug"],"brief":"Ready brief.",`+
			`"body":"# Ready body\n\n<script>alert(1)</script>\n","discussed":true,"created":"2029-12-29T12:00:00Z"}`,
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
	}
	for name, content := range files {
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
	full := Size{Width: gridColumns, Height: 11}
	render := func(t *testing.T, hub Hub, size Size, query url.Values) string {
		t.Helper()
		var page strings.Builder
		err := boardPanel{}.Render(&page, PanelRequest{
			Hub: hub, Hubs: []Hub{hub}, Layout: boardPanelName, Size: size, Query: query, Now: inboxTestNow,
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

	t.Run("ProjectsComeInReadmeOrderWithTheRootLastAndDoneOnesAsRows", func(t *testing.T) {
		t.Parallel()
		page := render(t, hub, full, nil)
		previous := -1
		for _, heading := range []string{"<caption>Actions</caption>", "<td>Ship it</td><td>ship</td><td>deploy</td><td>T2</td><td>T7</td><td>released</td>", "P1</a> Alpha", "P2</a> Beta", "P4</a> Hold", "P0</a> Root: entries under no project"} {
			at := strings.Index(page, heading)
			if at < 0 || at < previous {
				t.Errorf("Render() = %s; want %q after the headings before it", page, heading)
			}
			previous = at
		}
		wantLacks(t, page, "P3</a> Gamma")
		wantHolds(t, page, "<td>gamma</td>", "parked: waits on review", "Alpha brief.", `<span class="tag">beam</span>`,
			`<td>done<div class="muted">commit 1a2b3c4d5e · settled 2029-12-30 10:20 UTC</div></td>`,
			`<span class="tag goal">GOAL: working towards it</span>`, "Win <strong>big</strong>.", "No check has been tried yet",
			"<li>M1, a must: not answered yet · make</li>", "of 900 hours, 0 of 9 runs and 0 of 3 evaluations.")
		if got := strings.Count(page, "GOAL: "); got != 1 {
			t.Errorf("Render() holds %d goal marks; want the one of the project with a goal", got)
		}
	})

	t.Run("EachSectionHasItsOwnColumns", func(t *testing.T) {
		t.Parallel()
		wantHolds(t, render(t, hub, full, nil),
			"<tr><th>Handle</th><th>Task</th><th>Labels</th><th>Slug</th><th>Recipe</th><th>At</th><th>Owner</th><th>Account</th><th>Age</th><th>Revised</th></tr>",
			"<tr><th>Handle</th><th>Task</th><th>Labels</th><th>Slug</th><th>Recipe</th><th>After</th><th>Queue</th><th>Age</th><th>Revised</th></tr>",
			"<tr><th>Handle</th><th>Priority</th><th>Note</th><th>Labels</th><th>Slug</th><th>After</th><th>Age</th><th>Revised</th></tr>",
			"<tr><th>Handle</th><th>Priority</th><th>Note</th><th>Files</th><th>Labels</th><th>Slug</th><th>After</th><th>Age</th><th>Revised</th></tr>",
			"<td>weekly, last 2026w51, next ",
			"<tr><th>Handle</th><th>Entry</th><th>Slug</th><th>Age</th><th>Revised</th></tr>",
			"<tr><th>Handle</th><th>Action</th><th>Slug</th><th>Script</th><th>After</th><th>Waited on by</th><th>Status</th><th>Age</th><th>Revised</th></tr>",
		)
	})

	t.Run("TagsParkReasonPriorityAndAgeShow", func(t *testing.T) {
		t.Parallel()
		wantHolds(t, render(t, hub, full, nil),
			`<span class="tag draft">draft</span> Drafty</td>`,
			`<span class="tag parked">parked</span> Parked task<div class="muted">needs a decision</div></td>`,
			`<span class="tag draft">draft</span> <span class="tag parked">parked</span> Ship later<div class="muted">after the review</div></td>`,
			`<tr class="parked">`,
			"<td>H</td>",
			`<ul class="brief"><li>A bug.</li></ul>`,
			"<td>3d</td>",
			`<a href="/h/aa/b/design-ready1.md" target="_blank" rel="noopener">ready1</a> <a href="/h/aa/b/decision-ready1.md" target="_blank" rel="noopener">Sketch</a>`,
		)
	})

	t.Run("RunningTaskLinksToItsRun", func(t *testing.T) {
		t.Parallel()
		wantHolds(t, render(t, hub, full, nil), `<a href="/h/aa/l/runs?run=wip">loom</a>`)
	})

	t.Run("CompactTileDropsLabelsRecipeOwnerAccountAgeAndBriefs", func(t *testing.T) {
		t.Parallel()
		page := render(t, hub, Size{Width: 8, Height: 4}, nil)
		wantHolds(t, page, "<th>Handle</th>", "<th>Revised</th>", "<th>At</th>")
		wantLacks(t, page, "<th>Labels</th>", "<th>Recipe</th>", "<th>Owner</th>", "<th>Account</th>", "<th>Age</th>", "A bug.", "Alpha brief.")
	})

	t.Run("FoldAndExpansionComeFromTheQueryAndLinkThePanelAlone", func(t *testing.T) {
		t.Parallel()
		page := render(t, hub, full, nil)
		wantHolds(t, page,
			`href="/h/aa/l/board?board-fold=alpha"`,
			`hx-get="/h/aa/p/board?h=11&l=board&w=12&board-fold=alpha"`,
			`hx-push-url="/h/aa/l/board?board-fold=alpha"`,
			`hx-target="closest .panel"`,
			`href="/h/aa/l/board?board-open=ready1"`,
		)
		wantLacks(t, page, `<tr class="detail">`)

		folded := render(t, hub, full, url.Values{boardFoldParam: {"alpha"}})
		wantHolds(t, folded, "P1</a> Alpha", `href="/h/aa/l/board"`)
		wantLacks(t, folded, "Running thing")

		expanded := render(t, hub, full, url.Values{boardOpenParam: {"ready1"}})
		wantHolds(t, expanded,
			`<tr class="detail">`, "<p>Ready brief.</p>", "<li>created: 2029-12-29T12:00:00Z</li>", "<h1>Ready body</h1>",
			`href="/h/aa/l/board"`,
		)
		wantLacks(t, expanded, "<script>", "alert(1)")
		if got := strings.Count(expanded, `<tr class="detail">`); got != 1 {
			t.Errorf("Render() holds %d expanded rows; want 1", got)
		}
	})

	t.Run("BoardThatIsNotReadShowsWhy", func(t *testing.T) {
		t.Parallel()
		page := render(t, Hub{Shortname: "aa"}, full, nil)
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
			{"/h/aa/b/board.json", http.StatusNotFound, "Board layout"},
		} {
			status, body := get(tt.target)
			if status != tt.status || !strings.Contains(body, tt.holds) {
				t.Errorf("GET %s = %d %q; want %d holding %q", tt.target, status, body, tt.status, tt.holds)
			}
		}
	})
}
