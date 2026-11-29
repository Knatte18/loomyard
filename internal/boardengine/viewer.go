// viewer.go embeds the viewer page, board.html, which renders beside the README and which the board server serves.
// ViewerPage returns the embedded bytes, the same ones every render writes as BoardPageFile.

package boardengine

import _ "embed"

// BoardPageFile names the viewer page file, which renders beside the README.
const BoardPageFile = "board.html"

// viewerPage is the embedded content of the viewer page.
//
//go:embed board.html
var viewerPage string

// ViewerPage returns the viewer page's content.
func ViewerPage() string {
	return viewerPage
}
