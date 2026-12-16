// farmwatch.go runs `lym farm watch`, the terminal view of what this machine's farm server runs for its peers.

package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Knatte18/loomyard/internal/farmserve"
	"github.com/Knatte18/loomyard/internal/peerengine"
	"github.com/Knatte18/loomyard/internal/statuspane"
)

// showCursor brings back the cursor the pane hides.
const showCursor = "\x1b[?25h"

// farmWatchCommand draws the farm server's status record until a signal ends it.
func farmWatchCommand() {
	dirs, err := peerengine.UserDirs()
	if err != nil {
		farmFail(farmExitFailure, err)
	}
	statusDirs := farmserve.StatusDirs(dirs.State)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	pane := statuspane.Pane{Out: os.Stdout, Size: statuspane.TerminalSize(os.Stdout), Resized: statuspane.NotifyResize(ctx)}
	pane.Run(ctx, func() statuspane.Frame {
		runs, serving, err := farmserve.ReadPeerRuns(statusDirs...)
		var lines []string
		if err != nil {
			lines = strings.Split(err.Error(), "\n")
		}
		// A record that does not read says nothing of whether a server runs.
		if serving || err == nil {
			lines = append(lines, farmserve.PeerRunLines(runs, serving, time.Now())...)
		}
		return statuspane.Frame{Lines: lines}
	})
	fmt.Println(showCursor)
}
