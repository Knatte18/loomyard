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

	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/internal/statuspane"
	"github.com/Knatte18/lymnet/farmserve"
)

// showCursor brings back the cursor the pane hides.
const showCursor = "\x1b[?25h"

// farmWatchCommand draws the farm server's status record until a signal ends it, and returns the exit code.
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
	pane.Run(ctx, func() statuspane.Frame {
		status, err := farmserve.ReadPeerStatus(statusDirs...)
		return statuspane.Frame{Lines: farmserve.WatchLines(status, err, window, time.Now())}
	})
	fmt.Println(showCursor)
	return 0
}
