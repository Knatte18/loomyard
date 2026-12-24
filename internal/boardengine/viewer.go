// viewer.go embeds the board's static viewer page into the package.

package boardengine

import (
	_ "embed"
	"slices"
)

// BoardPageFile is the file name of the board's viewer page.
const BoardPageFile = "board.html"

// viewerPage holds the viewer page's bytes, fixed at build time.
//
//go:embed board.html
var viewerPage []byte

// ViewerPage returns a copy of the viewer page's exact bytes, the content of BoardPageFile.
func ViewerPage() []byte {
	return slices.Clone(viewerPage)
}
