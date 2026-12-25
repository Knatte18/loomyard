// farmwatch.go runs `lym farm watch`, the terminal view of this machine's farm:
// whether it runs, which peers are connected and what it runs for them.

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Knatte18/loomyard/internal/desktoplauncher"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/internal/statuspane"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
)

// showCursor brings back a hidden cursor.
const showCursor = "\x1b[?25h"

// farmWatchCommand draws the farm server's status record until a signal ends it, and returns the exit code.
// While the farm does not run the view also names the setup step this machine lacks.
// While gaming mode is on it names the program that has it on.
// window says the view stands in the farm window, whose first line also says what closing it does.
func farmWatchCommand(window bool) int {
	dirs, err := netstate.PeerDirs()
	if err != nil {
		fmt.Fprintln(os.Stderr, "lym farm:", err)
		return 1
	}
	statusDirs := farmserve.StatusDirs(dirs.State)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	pane := statuspane.Pane{Out: os.Stdout, Size: statuspane.TerminalSize(os.Stdout), Resized: statuspane.NotifyResize(ctx)}
	distro := os.Getenv(desktoplauncher.WSLDistroEnv)
	if distro == "" && peerservice.InWSL() {
		// An sshd login sets no name, and the view only prints the script's path, so a placeholder stands for it.
		distro = "<distro>"
	}
	pane.Run(ctx, func() statuspane.Frame {
		status, err := farmserve.ReadPeerStatus(statusDirs...)
		now := time.Now()
		missing := ""
		if status.Serving {
			policy, policyErr := peerengine.ReadRecordPolicy(dirs.RecordPath())
			status.Gaming = policy.GamingProgram(now)
			err = errors.Join(err, policyErr)
		} else {
			var stepErr error
			missing, stepErr = peerengine.MissingFarmStep(dirs, peerengine.HasFarmUser(), distro)
			if stepErr != nil {
				missing = "The step this machine lacks cannot be read: " + stepErr.Error()
			}
		}
		return statuspane.Frame{Lines: farmserve.WatchLines(status, err, missing, window, now)}
	})
	fmt.Println(showCursor)
	return 0
}
