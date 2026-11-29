// viewer.go embeds the viewer page, board.html, which every render writes beside README.md.
// The file:// page and the board server serve the same embedded bytes.
// So a rendered copy never differs from the server's.

package boardengine

import _ "embed"

// BoardPageFile is the render output that holds the viewer page.
const BoardPageFile = "board.html"

// viewerPage is the viewer page as embedded from board.html beside this file.
//
//go:embed board.html
var viewerPage string

// ViewerPage returns the viewer page's bytes, the content every render gives BoardPageFile.
func ViewerPage() string {
	return viewerPage
}
