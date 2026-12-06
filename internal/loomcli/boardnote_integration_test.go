// boardnote_integration_test.go drives the arbiter's board note filer against the board of a real hub.

package loomcli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestBoardNoteFiler pins that a note is filed as a board entry of kind note,
// and that filing its slug again rewrites that entry.
// A note filed in the task's project lands in the project of the run's own entry.
func TestBoardNoteFiler(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	board, err := boardengine.OpenHub(h.Location.HubPath)
	if err != nil {
		t.Fatalf("OpenHub() = %v; want nil", err)
	}
	for _, entry := range []map[string]any{
		{"slug": "owning-project", "title": "Owning project", "kind": boardengine.KindProject, "labels": []string{"enhancement"}},
		{"slug": "owner-task", "title": "Owner task", "kind": boardengine.KindTask, "labels": []string{"bug"}, "project": "owning-project"},
	} {
		if _, err := board.UpsertTask(entry); err != nil {
			t.Fatalf("UpsertTask(%v) = %v; want nil", entry["slug"], err)
		}
	}
	file := boardNoteFiler(h.Location.HubPath, "owner-task")
	// The slug has the shape and the full length of a derived deferred-findings slug.
	note := sheddriver.ArbiterNote{Slug: "a-very-long-task-deferred-0a1b2c", Title: "Deferred findings", Body: "first body"}
	for _, body := range []string{"first body", "second body"} {
		note.Body = body
		if err := file(note); err != nil {
			t.Fatalf("file(%q) = %v; want nil", body, err)
		}
	}
	followUp := sheddriver.ArbiterNote{Slug: "owner-task-followup-0a1b2c", Title: "Set the hub key", Body: "work", Label: "enhancement", InTaskProject: true}
	if err := file(followUp); err != nil {
		t.Fatalf("file(follow-up) = %v; want nil", err)
	}

	reread, err := boardengine.OpenHub(h.Location.HubPath)
	if err != nil {
		t.Fatalf("OpenHub() = %v; want nil", err)
	}
	entries, err := reread.ListTasksFull()
	if err != nil {
		t.Fatalf("ListTasksFull() = %v; want nil", err)
	}
	var filed []boardengine.Task
	for _, entry := range entries {
		if entry.Slug == note.Slug {
			filed = append(filed, entry)
		}
	}
	if len(filed) != 1 || filed[0].Kind != boardengine.KindNote || filed[0].Body != "second body" || filed[0].Project != "" {
		t.Errorf("entries of slug %q = %+v; want one note with the second body in no project", note.Slug, filed)
	}
	got, found, err := reread.GetTask(followUp.Slug)
	if err != nil || !found || got.Kind != boardengine.KindNote || got.Project != "owning-project" {
		t.Errorf("GetTask(%q) = %+v, %v, %v; want a note in project owning-project", followUp.Slug, got, found, err)
	}
}
