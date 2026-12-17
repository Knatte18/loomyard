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

	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/internal/statuspane"
	"github.com/Knatte18/lymnet/farmserve"
)

// showCursor brings back the cursor the pane hides.
const showCursor = "\x1b[?25h"

// farmWatchCommand draws the farm server's status record until a signal ends it, and returns the exit code.
func farmWatchCommand() int {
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
	return 0
}
