// opener_linux.go starts the program that opens a file in the default browser on Linux.

package boardcli

import (
	"os/exec"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// openerName names the opener in its errors and logs.
const openerName = "xdg-open"

// startOpener starts the detached opener on launcher and delivers its exit on the returned channel.
func startOpener(launcher string) (<-chan error, error) {
	cmd := exec.Command(openerName, launcher)
	proc.Detach(cmd)
	logger.Info("boardcli: spawning the board page opener", "opener", openerName, "launcher", launcher)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan error, 1)
	// This wait is also the opener's reap.
	go func() { exited <- cmd.Wait() }()
	return exited, nil
}
