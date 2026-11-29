// viewer.go embeds the board's viewer page, the self-contained HTML file written beside the board files.

package boardengine

import (
	"bytes"
	_ "embed"
)

// BoardPageFile is the name of the rendered file that holds the viewer page.
const BoardPageFile = "board.html"

//go:embed board.html
var viewerPage []byte

// ViewerPage returns the viewer page, byte for byte as a render writes it.
// The caller owns the returned copy.
func ViewerPage() []byte {
	return bytes.Clone(viewerPage)
}
