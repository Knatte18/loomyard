// opener_linux.go starts the page's opener on Linux: xdg-open, handed the launcher's path.

package boardcli

import (
	"os/exec"

	"github.com/Knatte18/loomyard/internal/logger"
)

// openerName is the opener command the Linux build runs.
const openerName = "xdg-open"

// startOpener starts the opener on the launcher at path and returns the channel of its exit status.
func startOpener(path string) (<-chan error, error) {
	cmd := exec.Command(openerName, path)
	logger.Info("boardcli: spawn the opener", "command", cmd.String())
	return launchOpener(cmd)
}
