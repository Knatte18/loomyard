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
func TestBoardNoteFiler(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	file := boardNoteFiler(h.Location.HubPath)
	// The slug has the shape and the full length of a derived deferred-findings slug.
	note := sheddriver.ArbiterNote{Slug: "a-very-long-task-deferred-0a1b2c", Title: "Deferred findings", Body: "first body"}
	for _, body := range []string{"first body", "second body"} {
		note.Body = body
		if err := file(note); err != nil {
			t.Fatalf("file(%q) = %v; want nil", body, err)
		}
	}

	board, err := boardengine.OpenHub(h.Location.HubPath)
	if err != nil {
		t.Fatalf("OpenHub() = %v; want nil", err)
	}
	entries, err := board.ListTasksFull()
	if err != nil {
		t.Fatalf("ListTasksFull() = %v; want nil", err)
	}
	var filed []boardengine.Task
	for _, entry := range entries {
		if entry.Slug == note.Slug {
			filed = append(filed, entry)
		}
	}
	if len(filed) != 1 || filed[0].Kind != boardengine.KindNote || filed[0].Body != "second body" {
		t.Errorf("entries of slug %q = %+v; want one note with the second body", note.Slug, filed)
	}
}
