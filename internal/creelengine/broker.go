// broker.go carries the strand broker's verbs from the socket to the Broker seam, with the connecting peer.

package creelengine

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
)

// Broker serves the strand broker's requests, which the daemon hands it without reading them.
// The engine learns nothing of a request's or an answer's shape, so it reaches no strand, run or pane.
type Broker interface {
	// Serve answers one broker verb of the peer.
	// ctx ends when the daemon stops, and the daemon waits for Serve to return before it exits,
	// so a child process Serve runs and waits on is ended at the stop and waited on.
	// request is the bytes the client sent as Request.Broker, unchanged, and the answer returns as Response.Broker.
	// An error is the refusal the client is told.
	Serve(ctx context.Context, verb string, peer BrokerPeer, request json.RawMessage) (json.RawMessage, error)
}

// BrokerPeer is the process that sent a broker verb, as the daemon read it from the connection.
type BrokerPeer struct {
	// PID is the connecting process, 0 when the platform cannot tell.
	PID int
	// Program is the program claim of the request, validated against the hub's shortname; empty when it claims none.
	Program string
	// GOOS is the platform the daemon runs on.
	GOOS string
	// Gone reports whether the peer's process has exited, polled from the pidfd the daemon holds for the call.
	// It is valid only until Serve returns.
	Gone func() (bool, error)
}

// IsBrokerVerb reports whether verb is one of the strand broker's verbs.
func IsBrokerVerb(verb string) bool {
	switch verb {
	case VerbBrokerStart, VerbBrokerList, VerbBrokerEnd, VerbBrokerRelaunch, VerbBrokerGit, VerbBrokerSandbox:
		return true
	}
	return false
}

// serveBroker hands a broker verb to the daemon's Broker with the peer read from conn, and writes the answer.
// It resolves no sender and lists no strands, so no worktree's unreadable state can block a broker request.
// The peer's pidfd stays open until the broker returns, so the broker can poll the peer while it places the caller.
func (d *daemon) serveBroker(conn *net.UnixConn, req Request) error {
	if d.opts.Broker == nil {
		return fmt.Errorf("creel: this daemon carries no strand broker, so it cannot take a %s; its wiring lacks the broker", req.Verb)
	}
	peer, err := readPeer(conn)
	if err != nil {
		return err
	}
	defer peer.close()
	program, err := checkProgramClaim(req.Claim, d.opts.Geometry.Shortname)
	if err != nil {
		return err
	}
	d.recordHub()
	answer, err := d.opts.Broker.Serve(d.ctx, req.Verb, BrokerPeer{PID: peer.pid, Program: program, GOOS: d.opts.GOOS, Gone: peer.gone}, req.Broker)
	if err != nil {
		return err
	}
	return d.write(conn, Response{OK: true, Broker: answer})
}
