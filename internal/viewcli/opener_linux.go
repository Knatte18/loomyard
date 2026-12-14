// opener_linux.go builds the desktop's default-browser opener on Linux.

package viewcli

import (
	"os/exec"

	"github.com/Knatte18/loomyard/internal/logger"
)

// openerName is the command that opens a file in the default browser.
const openerName = "xdg-open"

// openerCommand returns the command that opens path in the default browser, and logs that it is to be started.
func openerCommand(path string) *exec.Cmd {
	logger.Info("view open: starting browser opener", "opener", openerName, "path", path)
	return exec.Command(openerName, path)
}
