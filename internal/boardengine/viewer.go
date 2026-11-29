// viewer.go embeds the viewer page, a render output that is the same for every board.

package boardengine

import (
	_ "embed"
	"slices"
)

// BoardPageFile names the render output holding the viewer page.
const BoardPageFile = "board.html"

//go:embed board.html
var viewerPage []byte

// ViewerPage returns the viewer page, as a copy the caller may keep.
func ViewerPage() []byte {
	return slices.Clone(viewerPage)
}
