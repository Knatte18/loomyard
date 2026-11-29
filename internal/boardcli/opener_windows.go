// opener_windows.go starts the program that opens a file in the default browser on Windows.

package boardcli

import (
	"os/exec"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// openerName is the program that opens a file with the shell's handler.
const openerName = "rundll32"

// startOpener starts the opener on path, detached, and returns the channel that receives its exit.
func startOpener(path string) (<-chan error, error) {
	cmd := exec.Command(openerName, "url.dll,FileProtocolHandler", path)
	proc.Detach(cmd)
	logger.Info("boardcli: spawning the opener", "opener", openerName, "path", path)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		logger.Info("boardcli: the opener exited", "opener", openerName, "error", err)
		exited <- err
	}()
	return exited, nil
}
