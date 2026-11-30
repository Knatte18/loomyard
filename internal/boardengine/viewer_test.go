// viewer_test.go covers the rendered viewer page (viewer.go).

package boardengine_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestViewerPage(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	out := boardengine.Outputs{Readme: "README.md", DesignPrefix: "design-"}
	page := string(boardengine.ViewerPage())

	task := boardengine.Task{Slug: "a", Title: "A", Kind: boardengine.KindTask}
	for _, title := range []string{"A", "A changed"} {
		task.Title = title
		files, err := boardengine.Render([]boardengine.Task{task}, "", out, renderTime)
		if err != nil {
			t.Fatalf("Render() error = %v; want nil", err)
		}
		if files["board.html"] != page {
			t.Errorf("Render() board.html for title %q differs from ViewerPage()", title)
		}
	}

	if !strings.Contains(page, `<script src="board-data.js"></script>`) {
		t.Errorf("page does not load board-data.js through a script tag")
	}
	for _, scheme := range []string{"http://", "https://"} {
		if strings.Contains(page, scheme) {
			t.Errorf("page holds %q; want nothing loaded beyond its own origin", scheme)
		}
	}
}
