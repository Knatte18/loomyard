// rerender.go runs the verb that rebuilds the board's rendered files.

package boardcli

import (
	"io"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/logger"
)

// runRerender rebuilds the rendered files of b, writes the outcome to out and returns the exit code.
// A failure is also logged.
func runRerender(out io.Writer, b *boardengine.Board) int {
	if err := b.Rerender(); err != nil {
		// Stdout may be discarded, so the log also keeps the cause.
		logger.Warn("boardcli: the board files were not rendered", "error", err)
		return outputError(out, err.Error())
	}
	return outputSuccess(out)
}
