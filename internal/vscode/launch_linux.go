// launch_linux.go launches VS Code on Linux through the "code" command on PATH.

package vscode

import (
	"fmt"
	"os/exec"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// Launch opens target, a folder or a workspace file, in VS Code on Linux.
// Every file in files opens in an editor of that window.
//
// It does not wait for the editor to exit.
func Launch(target string, files ...string) error {
	cmd := exec.Command("code", launchArguments(target, files)...)

	logger.Info("vscode: spawning VS Code launch", "target", target, "files", files)
	if err := cmd.Start(); err != nil {
		logger.Warn("vscode: VS Code launch spawn failed", "target", target, "cause", err)
		return fmt.Errorf("launch code: %w", err)
	}
	proc.Reap(cmd)

	return nil
}
