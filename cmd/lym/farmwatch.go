// farmwatch.go runs `lym farm watch`, the terminal view of this machine's farm:
// whether it runs, which peers are connected and what it runs for them.

package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Knatte18/loomyard/internal/desktoplauncher"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/statuspane"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
)

// showCursor brings back a hidden cursor.
const showCursor = "\x1b[?25h"

// farmWatchCommand draws the farm server's status record until a signal ends it, and returns the exit code.
// While the farm does not run the view also names the setup step this machine lacks.
// On a WSL machine with the farm user it also shows the farm's share of the machine's threads.
// window says the view stands in the farm window, whose first line also says what closing it does.
// That window also takes the keys that change the share.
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
	var share *farmShare
	if peerservice.InWSL() && peerengine.HasFarmUser() {
		var restore func()
		if share, restore, err = startFarmShare(ctx, dirs, window); err != nil {
			fmt.Fprintln(os.Stderr, "lym farm:", err)
			return 1
		}
		defer restore()
		pane.Wake = share.wake
		if share.keys != nil {
			// An exec runs no deferred call, and the new process would take the single-key mode for the terminal's own.
			binary := selfexec.New()
			pane.Check = func() {
				binary.CheckWith(restore, func(error) { readKeysSingly(os.Stdin) })
			}
		}
	}
	pane.Run(ctx, func() statuspane.Frame {
		status, err := farmserve.ReadPeerStatus(statusDirs...)
		now := time.Now()
		missing := ""
		if !status.Serving {
			var stepErr error
			missing, stepErr = peerengine.MissingFarmStep(dirs, peerengine.HasFarmUser(), distro)
			if stepErr != nil {
				missing = "The step this machine lacks cannot be read: " + stepErr.Error()
			}
		}
		lines := farmserve.WatchLines(status, err, missing, window, now)
		if share != nil {
			lines = append(append(lines, ""), share.lines(status, now)...)
		}
		return statuspane.Frame{Lines: lines}
	})
	fmt.Println(showCursor)
	return 0
}
