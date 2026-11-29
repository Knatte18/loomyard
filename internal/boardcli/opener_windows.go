// opener_windows.go starts the page's opener on Windows.
// The opener is rundll32, which hands the launcher's path to its default handler.

package boardcli

import (
	"os/exec"

	"github.com/Knatte18/loomyard/internal/logger"
)

// openerName is the opener command the Windows build runs.
const openerName = "rundll32"

// startOpener starts the opener on the launcher at path and returns the channel of its exit status.
func startOpener(path string) (<-chan error, error) {
	cmd := exec.Command(openerName, "url.dll,FileProtocolHandler", path)
	logger.Info("boardcli: spawn the opener", "command", cmd.String())
	return launchOpener(cmd)
}
