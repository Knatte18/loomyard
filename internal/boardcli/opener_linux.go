// opener_linux.go starts the page opener of Linux desktops, which runs xdg-open on the launcher.

package boardcli

import (
	"os/exec"

	"github.com/Knatte18/loomyard/internal/logger"
)

// openerName is the command that opens the launcher page.
const openerName = "xdg-open"

// startOpener starts openerName on the launcher at path and returns the channel its exit reports to.
func startOpener(path string) (<-chan error, error) {
	logger.Info("boardcli: spawning the page opener", "opener", openerName)
	return startDetached(exec.Command(openerName, path))
}
