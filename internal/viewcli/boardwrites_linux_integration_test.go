//go:build linux

// boardwrites_linux_integration_test.go drives the Board panel's writes of the built `lym view serve`.
// It runs them against a hubforge hub.

package viewcli

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubview"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/formkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestViewBoard_AppliesEachWriteKind posts each kind of write the Board panel offers, as the panel's own forms draw it.
// After each it reads the entry back from the hub's board, and last it posts an edit that the writes left stale.
func TestViewBoard_AppliesEachWriteKind(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	bin := lymbin.Build(t)
	hub := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	if err := fabricengine.WriteShortname(fabriclayout.BoltDir(hub.Path), "brd"); err != nil {
		t.Fatal(err)
	}
	boardkit.WriteBoard(t, hub.BoardDir(),
		`{"id":1,"handle":"P1","slug":"hold","title":"Hold","kind":"project","labels":["bug"],"parked":"waits on review"}`,
		`{"id":2,"handle":"T1","slug":"first","title":"First","kind":"task","labels":["bug"]}`,
		`{"id":3,"handle":"T2","slug":"second","title":"Second","kind":"task","labels":["bug"]}`,
	)
	st, _ := startBuiltServer(t, bin, t.TempDir(), nil)
	if status, body := postAction(t, st, hubview.HubsRoute, url.Values{hubview.HubsPathField: {hub.Path}}); status != http.StatusNoContent {
		t.Fatalf("hand the hub = %d, %s", status, body)
	}

	panel := func(query string) string {
		t.Helper()
		status, body := postAction(t, st, "/h/brd/p/board?l=board&w=12&h=11&"+query, nil)
		if status != http.StatusOK {
			t.Fatalf("GET the Board panel = %d, %s; want 200", status, body)
		}
		return body
	}
	open := func(name string) formkit.Form {
		t.Helper()
		return formkit.Find(t, panel("board-form="+url.QueryEscape(name)), func(form formkit.Form) bool {
			return form.Values.Get("board-form") == name
		})
	}
	button := func(op, slug, place string) formkit.Form {
		t.Helper()
		return formkit.Find(t, panel(""), func(form formkit.Form) bool {
			return strings.Contains(form.Action, "/board/"+op+"?") && form.Values.Get("slug") == slug &&
				form.Values.Get("place") == place && !form.Values.Has("board-form")
		})
	}
	send := func(form formkit.Form) (int, string) {
		t.Helper()
		return postAction(t, st, form.Action, form.Values)
	}
	write := func(form formkit.Form) {
		t.Helper()
		if status, body := send(form); status != http.StatusOK {
			t.Fatalf("POST %s = %d, %s; want 200", form.Action, status, body)
		}
	}
	entry := func(slug string) boardengine.ViewEntry {
		t.Helper()
		board, err := boardengine.OpenHub(hub.Path)
		if err != nil {
			t.Fatal(err)
		}
		view, err := board.View()
		if err != nil {
			t.Fatal(err)
		}
		for _, candidate := range view.Entries {
			if candidate.Slug == slug {
				return candidate
			}
		}
		t.Fatalf("the board holds no entry %q", slug)
		return boardengine.ViewEntry{}
	}
	create := func(kind, title, slug string) {
		t.Helper()
		form := open("new")
		form.Values.Set("kind", kind)
		form.Values.Set("title", title)
		form.Values.Set("slug", slug)
		write(form)
	}

	create("note", "A note", "a-note")
	create("note", "Prioritised", "b-note")
	create("task", "Third", "third")
	if got := entry("a-note"); got.Kind != boardengine.KindNote || got.Title != "A note" {
		t.Errorf("created note = %+v; want the note A note", got)
	}
	if got := entry("third"); got.Kind != boardengine.KindTask || got.Title != "Third" {
		t.Errorf("created task = %+v; want the task Third", got)
	}

	edit := open("edit:third")
	staleEdit := open("edit:third")
	edit.Values.Set("title", "Third edited")
	write(edit)
	if got := entry("third").Title; got != "Third edited" {
		t.Errorf("title after the edit = %q; want %q", got, "Third edited")
	}

	write(button("promote", "a-note", ""))
	if got := entry("a-note").Kind; got != boardengine.KindTask {
		t.Errorf("kind after the promote = %q; want a task", got)
	}

	write(button("draft", "first", ""))
	if got := entry("first").Status; got != boardengine.StatusDraft {
		t.Errorf("status after the draft = %q; want %q", got, boardengine.StatusDraft)
	}
	write(button("release", "first", ""))
	if got := entry("first").Status; got != "" {
		t.Errorf("status after the release = %q; want none", got)
	}

	write(button("queue", "second", "first"))
	if got := entry("second").Queue; got != 1 {
		t.Errorf("queue place of second after the move first = %d; want 1", got)
	}

	park := open("park:second")
	park.Values.Set("reason", "waits on a decision")
	write(park)
	if got := entry("second").Parked; got != "waits on a decision" {
		t.Errorf("park of second = %q; want its reason", got)
	}
	write(button("unpark", "second", ""))
	if got := entry("second").Parked; got != "" {
		t.Errorf("park of second after the unpark = %q; want none", got)
	}

	priority := open("priority:b-note")
	priority.Values.Set("priority", boardengine.PriorityHigh)
	write(priority)
	if got := entry("b-note").Priority; got != boardengine.PriorityHigh {
		t.Errorf("priority of b-note = %q; want high", got)
	}

	staleEdit.Values.Set("title", "Late title")
	status, body := send(staleEdit)
	if status != http.StatusConflict || !strings.Contains(body, "title: Third edited") {
		t.Errorf("edit on an old revision = %d, %s; want 409 holding the fresh title", status, body)
	}
	if got := entry("third").Title; got != "Third edited" {
		t.Errorf("title after the stale edit = %q; want it unchanged", got)
	}
}
