// socket.go serves the unix socket that gate calls reach the farm through:
// each connection carries one lease and the runs under it, one after another.

package farmlisten

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
)

// listenSocket listens on the unix socket at path, which only its owner may connect to.
// The caller holds the listener lock, so a file already at path is a dead listener's and is removed.
func listenSocket(path string) (net.Listener, error) {
	refuse := func(err error) error {
		return fmt.Errorf("farmlisten: cannot listen on the socket %s: %w; "+
			"way forward: use a hub path short enough that the socket path stays within 108 bytes", path, err)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, refuse(err)
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, refuse(err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		listener.Close()
		return nil, refuse(err)
	}
	return listener, nil
}

// serveSocket serves every gate call listener accepts until ctx ends, and returns once they have all ended.
// It blocks on accept with no timed wake and spawns nothing.
func (h *hub) serveSocket(ctx context.Context, listener net.Listener) error {
	var serving sync.WaitGroup
	defer serving.Wait()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { listener.Close() })
	defer stop()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("farmlisten: accept a gate call: %w", err)
		}
		serving.Go(func() { h.serveClient(ctx, conn) })
	}
}

// socketClient is the gate call at the other end of one socket connection.
type socketClient struct {
	// writing guards encoder.
	writing sync.Mutex
	encoder *json.Encoder
	// refusing sends at most one refusal, and holds a second caller until it is sent.
	refusing sync.Once
}

// send sends the client message under this build's protocol version.
func (c *socketClient) send(message farmwire.SocketMessage) error {
	c.writing.Lock()
	defer c.writing.Unlock()
	message.Protocol = farmwire.ProtocolVersion
	return c.encoder.Encode(message)
}

// Write implements io.Writer by sending p as a piece of the run's output.
func (c *socketClient) Write(p []byte) (int, error) {
	if err := c.send(farmwire.SocketMessage{Kind: farmwire.FrameRunData, Data: p}); err != nil {
		return 0, err
	}
	return len(p), nil
}

// sendResultsChunk sends the client the results chunk that body encodes, in order with the run's output.
// A body that does not decode is dropped with a log line, and the client then reads the file as missing.
func (c *socketClient) sendResultsChunk(body []byte) error {
	var chunk farmwire.ResultsChunk
	if err := json.Unmarshal(body, &chunk); err != nil {
		netlog.Warn("farmlisten: a results chunk does not decode and is dropped", "err", err)
		return nil
	}
	return c.send(farmwire.SocketMessage{Kind: farmwire.FrameResultsChunk, ResultsChunk: &chunk})
}

// sendWrittenChunk sends the client the written chunk that body encodes, in order with the run's output.
// A body that does not decode is dropped with a log line, and the client then reads its file as dropped.
func (c *socketClient) sendWrittenChunk(body []byte) error {
	var chunk farmwire.WrittenChunk
	if err := json.Unmarshal(body, &chunk); err != nil {
		netlog.Warn("farmlisten: a written chunk does not decode and is dropped", "err", err)
		return nil
	}
	return c.send(farmwire.SocketMessage{Kind: farmwire.FrameWrittenChunk, WrittenChunk: &chunk})
}

// answer sends the client the answer to its lease request.
func (c *socketClient) answer(answer farmwire.LeaseAnswer) error {
	return c.send(farmwire.SocketMessage{Kind: farmwire.FrameLeaseAnswer, LeaseAnswer: &answer})
}

// refuse turns the client's lease down for reason; later calls send nothing.
func (c *socketClient) refuse(reason string) {
	c.refusing.Do(func() {
		if err := c.answer(farmwire.LeaseAnswer{Refusal: reason}); err != nil {
			netlog.Debug("farmlisten: a gate call's refusal was not sent", "reason", reason, "err", err)
		}
	})
}

// finish tells the client how its run ended: with result, or with no result when it is nil.
func (c *socketClient) finish(result *farmwire.RunResult) {
	message := farmwire.SocketMessage{Kind: farmwire.FrameRunEnd, RunResult: result}
	if result == nil {
		message.Kind = farmwire.FrameRunCancel
	}
	if err := c.send(message); err != nil {
		netlog.Debug("farmlisten: a run's end was not sent to its gate call", "err", err)
	}
}

// serveClient leases slots for the gate call on conn, relays each run the call sends under the lease, and closes conn.
// A call that closes its end cancels its lease or run.
// A connection that opens with a repin request is answered and closed instead.
func (h *hub) serveClient(ctx context.Context, conn net.Conn) {
	var reading sync.WaitGroup
	defer reading.Wait()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer conn.Close()
	// Closing conn frees a write blocked on a call that takes nothing.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	// The peer is read before anything it sends, so the caller sets no delay between its connect and this read.
	peer, err := readPeer(conn)
	if err != nil {
		netlog.Warn("farmlisten: a gate call's peer cannot be read, so it counts as tented", "err", err)
		peer.tented = true
	}
	defer peer.close()

	// The socket is read all along, so a call that closes it is noticed whatever its lease waits for.
	messages := make(chan farmwire.SocketMessage)
	reading.Go(func() {
		defer cancel()
		decoder := json.NewDecoder(conn)
		for {
			var message farmwire.SocketMessage
			if err := decoder.Decode(&message); err != nil {
				return
			}
			select {
			case messages <- message:
			case <-ctx.Done():
				return
			}
		}
	})

	var first farmwire.SocketMessage
	select {
	case first = <-messages:
	case <-ctx.Done():
		return
	}
	client := &socketClient{encoder: json.NewEncoder(conn)}
	if first.Kind == farmwire.FrameRepin {
		h.answerRepin(client, peer, first.Protocol)
		return
	}
	if first.Kind != farmwire.FrameLeaseRequest || first.LeaseRequest == nil {
		netlog.Warn("farmlisten: a gate call's first message is no lease request", "kind", first.Kind)
		return
	}
	if first.Protocol != farmwire.ProtocolVersion {
		client.refuse(fmt.Sprintf("the gate call speaks protocol %d and the farm listener protocol %d",
			first.Protocol, farmwire.ProtocolVersion))
		return
	}
	if refusal := h.peerRefusal(ctx, peer, first.LeaseRequest.Worktree); refusal != "" {
		client.refuse(refusal)
		return
	}
	if !h.admit(client) {
		client.refuse(h.drainRefusal())
		return
	}
	defer h.leave(client)

	leasing, stopLeasing := context.WithCancel(ctx)
	defer stopLeasing()
	stopOnDrain := context.AfterFunc(h.draining, stopLeasing)
	defer stopOnDrain()
	relay, answer, err := h.lease(leasing, *first.LeaseRequest, client)
	if relay != nil {
		defer relay.cancel()
		// The run stops counting before its cancel, which may block on a farm that reads nothing.
		defer h.leave(client)
	}
	switch {
	case h.draining.Err() != nil:
		client.refuse(h.drainRefusal())
		return
	case ctx.Err() != nil:
		return
	case err != nil:
		client.refuse(err.Error())
		return
	}
	if err := client.answer(answer); err != nil || relay == nil {
		return
	}

	// A run that ends with a result leaves the lease held, and the call may send a follow-up run under it.
	for followUp := false; ; followUp = true {
		var start farmwire.SocketMessage
		select {
		case start = <-messages:
		case <-h.draining.Done():
			client.refuse(h.drainRefusal())
			return
		case <-relay.farm.lost:
			// Nothing of the next run has run, so a farm lost here refuses the lease.
			client.refuse(fmt.Sprintf("the connection to the farm on %s was lost before the run started", relay.farm.farm.Machine))
			return
		case <-ctx.Done():
			return
		}
		if start.Kind != farmwire.FrameRunStart || start.RunRequest == nil {
			netlog.Warn("farmlisten: a gate call's message after its grant is no run request", "kind", start.Kind)
			return
		}
		// The run uses the toolchain the farm was provisioned with, or another the Hello of the lease's farm reports holding.
		// A run that names a version of neither is refused.
		provisioned := h.opts.Toolchain
		named := start.RunRequest.Toolchain
		h.mu.Lock()
		held := named.Version != "" && slices.Contains(relay.farm.link.record.Held, named)
		h.mu.Unlock()
		if named.Version != "" && provisioned.Version != "" && named != provisioned && !held {
			client.refuse(fmt.Sprintf("the run's %s toolchain %s is not the %s this listener provisioned the farm with; "+
				"way forward: restart the listener from a worktree that uses %s, or keep the tier local",
				named.Language, named.Version, provisioned.Version, named.Version))
			return
		}
		if h.draining.Err() != nil || !h.startRelaying(client) {
			client.refuse(h.drainRefusal())
			return
		}
		if followUp {
			relay.rerun()
		}
		if !held {
			start.RunRequest.Toolchain = provisioned
		}
		start.RunRequest.ExtraToolchains = h.opts.ExtraToolchains
		err = relay.start(*start.RunRequest, func(tree io.Writer) error {
			return h.relayTree(ctx, client, messages, tree)
		})
		if err != nil {
			netlog.Debug("farmlisten: a run did not start", "run", relay.id, "err", err)
			if h.draining.Err() != nil {
				client.refuse(h.drainRefusal())
				return
			}
			// The farm starts nothing before the tree ends, so a farm lost until then refuses the lease.
			if errors.Is(err, errFarmSend) || relay.farmLost() {
				client.refuse(fmt.Sprintf("the connection to the farm on %s was lost before the run started: %v",
					relay.farm.farm.Machine, err))
				return
			}
			client.finish(nil)
			return
		}
		select {
		case <-relay.done():
		case <-ctx.Done():
			return
		}
		client.finish(relay.result)
		if relay.result == nil {
			return
		}
		h.runEnded(client)
	}
}

// socketPeer is the process at the other end of a gate call's connection, as it was when it connected.
type socketPeer struct {
	pid int
	// pidfd keeps naming the process that connected once pid may name another; nil when the kernel handed out none.
	pidfd *os.File
	// reaped reports that the process was reaped before the kernel could hand out a pidfd for it.
	reaped bool
	// tented reports that the process lives in another network namespace than the listener, as a tented session does.
	tented bool
}

// close releases the peer's pidfd.
func (p socketPeer) close() {
	if p.pidfd != nil {
		p.pidfd.Close()
	}
}

// peerRefusal returns why peer may not lease under the worktree its gate call names, or "" when it may.
// A peer whose process has exited is refused, since its pid may since name another process.
// Only a tented peer's worktree is checked, since any other process of the user can already do whatever a lease does.
// A tented peer must place in a strand whose worktree is the one it names.
// The call is refused when ctx ends before the peer is placed.
func (h *hub) peerRefusal(ctx context.Context, peer socketPeer, worktree string) string {
	if refusal := exitedPeerRefusal(peer); refusal != "" {
		return refusal
	}
	if !peer.tented {
		return ""
	}
	if h.opts.PeerWorktree == nil {
		return "the gate call runs inside a tent, and this listener places no tented caller; " +
			"way forward: run the gate call outside the tent"
	}

	type placement struct {
		own string
		err error
	}
	placed := make(chan placement, 1)
	// The placement takes no context and may never return, so it runs aside and nothing waits for it to end.
	go func() {
		own, err := h.opts.PeerWorktree(peer.pid)
		placed <- placement{own, err}
	}()
	var found placement
	select {
	case found = <-placed:
	case <-ctx.Done():
		return "the gate call ended before its worktree was placed"
	}

	// The placement reads the process by its pid, so a process that exited meanwhile voids it.
	if refusal := exitedPeerRefusal(peer); refusal != "" {
		return refusal
	}
	if found.err == nil && found.own == "" {
		found.err = errors.New("the placement names an empty worktree")
	}
	if found.err != nil {
		return fmt.Sprintf("the gate call runs inside a tent, and its worktree cannot be placed: %v; "+
			"way forward: run the gate call from its strand's own pane, or outside the tent", found.err)
	}
	if filepath.Clean(found.own) != filepath.Clean(worktree) {
		return fmt.Sprintf("the gate call runs inside a tent of the worktree %s, and its lease names the worktree %q; "+
			"way forward: run the gate call in its own worktree", found.own, worktree)
	}
	return ""
}

// exitedPeerRefusal returns the refusal of a peer whose process has exited, or cannot be told to run, and "" otherwise.
func exitedPeerRefusal(peer socketPeer) string {
	gone, err := peer.gone()
	switch {
	case err != nil:
		return fmt.Sprintf("the listener cannot tell whether the gate call's process still runs: %v; "+
			"way forward: re-run the gate call", err)
	case gone:
		return "the gate call's process exited before the listener read it; way forward: re-run the gate call"
	}
	return ""
}

// relayTree writes to tree the pieces the client sends, until the client ends its tree.
// It fails when the client leaves, or when the listener drains before the tree has ended.
func (h *hub) relayTree(ctx context.Context, client *socketClient, messages <-chan farmwire.SocketMessage, tree io.Writer) error {
	cut := errors.New("farmlisten: the listener drains before the tree has ended")
	for {
		select {
		case message := <-messages:
			switch message.Kind {
			case farmwire.FrameRunData:
				if _, err := tree.Write(message.Data); err != nil {
					return err
				}
			case farmwire.FrameRunEnd:
				if !h.uploaded(client) {
					return cut
				}
				return nil
			default:
				return fmt.Errorf("farmlisten: a message of kind %d within a tree", message.Kind)
			}
		case <-h.draining.Done():
			return cut
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
