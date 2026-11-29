// viewer_test.go pins the viewer page a render writes.

package boardengine_test

import (
	"bytes"
	"regexp"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestViewerPage(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	page := boardengine.ViewerPage()
	boards := []struct {
		name  string
		title string
	}{
		{"FirstRender", "A"},
		{"ChangedBoard", "A, retitled"},
	}
	for _, board := range boards {
		tasks := []boardengine.Task{{ID: 0, Slug: "a", Title: board.title, Kind: boardengine.KindTask, Labels: []string{"enhancement"}}}
		files, err := boardengine.Render(tasks, "", boardengine.Outputs{Readme: "Home.md", DesignPrefix: "prop-"}, renderTime)
		if err != nil {
			t.Fatalf("%s: Render() error = %v; want nil", board.name, err)
		}
		if got := files["board.html"]; got != string(page) {
			t.Errorf("%s: Render() board.html holds %d bytes; want the %d bytes of ViewerPage()", board.name, len(got), len(page))
		}
	}

	if !regexp.MustCompile(`<script src="board-data\.js"></script>`).Match(page) {
		t.Error("ViewerPage() holds no script tag for board-data.js")
	}
	for _, scheme := range []string{"http://", "https://"} {
		if bytes.Contains(page, []byte(scheme)) {
			t.Errorf("ViewerPage() holds %q; want a page that loads nothing beyond its origin", scheme)
		}
	}
}
