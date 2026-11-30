// viewer.go embeds the board viewer page, which every render writes beside the board files.

package boardengine

import (
	"bytes"
	_ "embed"
)

// BoardPageFile is the name of the rendered viewer page.
const BoardPageFile = "board.html"

// viewerPage is the self-contained viewer page, the same bytes for every board.
//
//go:embed board.html
var viewerPage []byte

// ViewerPage returns a copy of the viewer page.
func ViewerPage() []byte {
	return bytes.Clone(viewerPage)
}
