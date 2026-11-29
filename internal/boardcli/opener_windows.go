// opener_windows.go starts the program that opens a file in the operator's browser.

package boardcli

import (
	"os/exec"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// openerName is the program that opens a file with its default application.
const openerName = "rundll32"

// startOpener starts the opener on path, detached, and delivers its exit once.
func startOpener(path string) (<-chan error, error) {
	cmd := exec.Command(openerName, "url.dll,FileProtocolHandler", path)
	proc.Detach(cmd)
	logger.Info("boardcli: starting the opener", "opener", openerName, "path", path)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	// This wait is also the child's reap; the buffer lets it finish when the caller stopped waiting.
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	return exited, nil
}
