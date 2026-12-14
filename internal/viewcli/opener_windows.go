// opener_windows.go builds the default-browser opener on Windows.

package viewcli

import (
	"os/exec"

	"github.com/Knatte18/loomyard/internal/logger"
)

// openerName is the command that opens a file in the default browser.
const openerName = "rundll32"

// openerCommand returns the command that opens path in the default browser, and logs that it is to be started.
func openerCommand(path string) *exec.Cmd {
	logger.Info("view open: starting browser opener", "opener", openerName, "path", path)
	return exec.Command(openerName, "url.dll,FileProtocolHandler", path)
}
