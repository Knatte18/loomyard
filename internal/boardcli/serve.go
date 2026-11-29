// serve.go holds `lym board serve`: the hub's board server, which lym board open starts and reaches.
// It takes the server's lock, registers its process and serves until its watch loop ends.

package boardcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/boardserve"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fswatch"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

const (
	// serverLockWait is how long serve waits for a lock another server holds before it exits with success.
	serverLockWait = 3 * time.Second
	// serverIdleBound ends the server once no API request has come for this long.
	serverIdleBound = 30 * time.Minute
	// serverPollBound bounds each long poll of the board's revision.
	serverPollBound = 50 * time.Second
)

// serveVerb is `lym board serve`, over the resolved location and config.
// The location is nil under --board-path, where the config carries no hub.
func serveVerb(ctx context.Context, out io.Writer, location *lymcwd.Location, config boardengine.Config, strand string) int {
	if err := refuseRunAgent("serve", strand); err != nil {
		return outputError(out, err.Error())
	}
	if location == nil {
		return outputError(out, refuseBoardPath("serve").Error())
	}
	hub := location.HubPath
	paths := boardserve.Paths(fabricengine.HubScratchDir(hub))
	if err := os.MkdirAll(paths.Dir, 0o755); err != nil {
		return outputError(out, fmt.Sprintf("create the board server's state directory: %v", err))
	}
	replaced := selfexec.New()
	err := boardserve.Run(ctx, boardserve.Options{
		Paths:     paths,
		Board:     boardengine.New(serverBoardConfig(config)),
		BoardPath: config.Path,
		LockWait:  serverLockWait,
		IdleBound: serverIdleBound,
		PollBound: serverPollBound,
		Log:       os.Stderr,
		Register: func() error {
			return runproc.Register(fabricengine.RunProcDir(hub), runproc.HubOwner, runproc.SelfRecord(runproc.RoleBoardServer))
		},
		Replaced: replaced.Replaced,
		Watch:    watchBoardDir,
		Now:      time.Now,
		After:    time.After,
	})
	switch {
	case errors.Is(err, boardserve.ErrRunning):
		return output.Ok(out, map[string]any{"running": true})
	case err != nil:
		return outputError(out, err.Error())
	}
	return outputSuccess(out)
}

// serverBoardConfig returns the config of the board the server writes through.
// Every page write is the operator's, so it carries no strand name.
func serverBoardConfig(config boardengine.Config) boardengine.Config {
	config.StrandName = ""
	return config
}

// watchBoardDir opens the file events of the named files in dir for the board server's watch loop.
// On error it returns a nil source, so the loop reads the board on its timer alone.
func watchBoardDir(dir string, names ...string) (boardserve.EventSource, error) {
	watcher, err := fswatch.Watch(dir, names...)
	if err != nil {
		return nil, err
	}
	return watcher, nil
}
