// serve.go wires the run behind `lym board serve` and holds the refusal of the viewer's verbs to a run's agent.

package boardcli

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/boardserve"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fswatch"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

const (
	// serverLockWait outlasts another process's momentary reading of whether a server runs.
	serverLockWait = 5 * time.Second
	// serverIdleBound is how long a server stays up with no request from a page.
	serverIdleBound = 30 * time.Minute
	// serverPollBound is the longest a page's request waits for the board to change.
	serverPollBound = 50 * time.Second
)

// refuseRunAgent refuses verb when strand names a session of a run's agent.
func refuseRunAgent(verb, strand string) error {
	if !boardengine.IsRunAgentSession(strand) {
		return nil
	}
	return fmt.Errorf("the run session %s cannot run lym board %s: the board viewer and its server are the operator's tools, and a server an agent started would carry its session into the operator's page: way forward: ask your orch or the operator to run lym board open", strand, verb)
}

// serveBoard runs the hub's board server until it exits, logging to log.
// Every write it makes is the operator's, whichever session started it.
func serveBoard(ctx context.Context, location *lymcwd.Location, config boardengine.Config, log io.Writer) error {
	config.StrandName = ""
	hub := location.HubPath
	binary := selfexec.New()
	return boardserve.Run(ctx, boardserve.Options{
		Paths:     boardserve.Paths(fabricengine.HubScratchDir(hub)),
		Board:     boardengine.New(config),
		BoardPath: config.Path,
		LockWait:  serverLockWait,
		IdleBound: serverIdleBound,
		PollBound: serverPollBound,
		Log:       log,
		Register: func() error {
			return runproc.Register(fabricengine.RunProcDir(hub), runproc.HubOwner, runproc.SelfRecord(runproc.RoleBoardServer))
		},
		Replaced: binary.Replaced,
		Watch:    fswatch.Watch,
		Now:      time.Now,
		After:    time.After,
	})
}
