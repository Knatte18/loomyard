// viewer_test.go — tests for the viewer page that a render writes (viewer.go).
//
// They pin that a render writes the embedded page byte for byte, that a changed board leaves its bytes unchanged,
// and that the page reads its data through a board-data.js script tag and names no external resource.

package boardengine_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestViewerPage pins the viewer page's render output and the script tag it reads its data through.
func TestViewerPage(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	out := boardengine.Outputs{Readme: "README.md", DesignPrefix: "design-"}
	task := boardengine.Task{ID: 1, Handle: "T1", Slug: "a", Title: "A", Kind: boardengine.KindTask, Labels: []string{"enhancement"}}

	t.Run("RenderWritesThePageVerbatim", func(t *testing.T) {
		t.Parallel()
		files, err := boardengine.Render([]boardengine.Task{task}, "", out, renderTime)
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		if got := files[boardengine.BoardPageFile]; got != boardengine.ViewerPage() {
			t.Errorf("Render()[%q] differs from ViewerPage(); want the embedded page byte for byte", boardengine.BoardPageFile)
		}
	})

	t.Run("ChangedBoardKeepsThePageBytes", func(t *testing.T) {
		t.Parallel()
		changed := task
		changed.Title = "B"
		files, err := boardengine.Render([]boardengine.Task{changed}, "", out, renderTime)
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		if got := files[boardengine.BoardPageFile]; got != boardengine.ViewerPage() {
			t.Errorf("Render() of a changed board gave %q bytes; want ViewerPage() unchanged", boardengine.BoardPageFile)
		}
	})

	t.Run("ReadsItsDataThroughTheBoardDataScriptTag", func(t *testing.T) {
		t.Parallel()
		want := `<script src="` + boardengine.BoardDataFile + `">`
		if !strings.Contains(boardengine.ViewerPage(), want) {
			t.Errorf("ViewerPage() does not hold %q", want)
		}
	})

	t.Run("HoldsNoExternalResource", func(t *testing.T) {
		t.Parallel()
		page := boardengine.ViewerPage()
		for _, prefix := range []string{"http://", "https://"} {
			if strings.Contains(page, prefix) {
				t.Errorf("ViewerPage() holds %q; want no external resource URL", prefix)
			}
		}
	})
}
