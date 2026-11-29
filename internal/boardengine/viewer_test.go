// viewer_test.go holds the tests of the viewer page asset (viewer.go).
// They pin that every render writes the embedded page unchanged.
// They also pin that the page loads the projection through its script tag.

package boardengine_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestViewerPage pins the viewer page Render writes as board.html and the references the page holds.
func TestViewerPage(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("RenderWritesTheEmbeddedPage", func(t *testing.T) {
		t.Parallel()
		files, err := boardengine.Render(viewTasks(), viewPrimeOwner, viewOutputs, renderTime)
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		if got := files[boardengine.BoardPageFile]; got != boardengine.ViewerPage() {
			t.Errorf("%s differs from ViewerPage(); want the embedded bytes", boardengine.BoardPageFile)
		}
	})

	t.Run("ChangedBoardKeepsThePageBytes", func(t *testing.T) {
		t.Parallel()
		changed := viewTasks()
		changed[len(changed)-1].Title = "Changed"
		files, err := boardengine.Render(changed, viewPrimeOwner, viewOutputs, renderTime.Add(time.Hour))
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		if got := files[boardengine.BoardPageFile]; got != boardengine.ViewerPage() {
			t.Errorf("%s of a changed board differs from ViewerPage(); want the same bytes", boardengine.BoardPageFile)
		}
	})

	t.Run("PageLoadsTheProjectionThroughAScriptTag", func(t *testing.T) {
		t.Parallel()
		page := boardengine.ViewerPage()
		if !strings.Contains(page, `<script src="`+boardengine.BoardDataFile+`"`) {
			t.Errorf("page holds no <script src=%q> tag; want one", boardengine.BoardDataFile)
		}
		for _, scheme := range []string{"http://", "https://"} {
			if strings.Contains(page, scheme) {
				t.Errorf("page holds a %s resource URL; want none", scheme)
			}
		}
	})
}
