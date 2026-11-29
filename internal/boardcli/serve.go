// serve.go holds the `serve` verb's run: it runs the hub's board server in this process until it exits.

package boardcli

import (
	"context"
	"errors"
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
	// serveLockWait is how long a server waits for a held lock, so an open's read of the lock never finds it held.
	serveLockWait = 3 * time.Second
	// serveIdleBound is how long a server serves without an /api request before it exits.
	serveIdleBound = 30 * time.Minute
	// servePollBound is how long a GET /api/board holds an unchanged board before it answers unchanged.
	servePollBound = 30 * time.Second
)

// serveVerb runs `lym board serve` for the hub at location, over the board config cfg.
// The server's board carries no strand name, so every page write is the operator's.
// A second server for the hub exits with success and writes {"ok":true,"running":true}.
func serveVerb(out io.Writer, location *lymcwd.Location, cfg boardengine.Config) int {
	if err := refuseRunAgent("serve", strandNameFromEnv()); err != nil {
		return outputError(out, err.Error())
	}
	if location == nil {
		return outputError(out, needsHubConfigRefusal("serve").Error())
	}
	cfg.StrandName = ""
	hub := location.HubPath
	err := boardserve.Run(context.Background(), boardserve.Options{
		Paths:     boardserve.Paths(fabricengine.HubScratchDir(hub)),
		Board:     boardengine.New(cfg),
		BoardPath: cfg.Path,
		LockWait:  serveLockWait,
		IdleBound: serveIdleBound,
		PollBound: servePollBound,
		Log:       os.Stderr,
		Register: func() error {
			return runproc.Register(fabricengine.RunProcDir(hub), runproc.HubOwner, runproc.SelfRecord(runproc.RoleBoardServer))
		},
		Replaced: selfexec.New().Replaced,
		Watch:    fswatch.Watch,
		Now:      time.Now,
		After:    time.After,
	})
	if errors.Is(err, boardserve.ErrRunning) {
		return output.Ok(out, map[string]any{"running": true})
	}
	if err != nil {
		return outputError(out, err.Error())
	}
	return outputSuccess(out)
}
