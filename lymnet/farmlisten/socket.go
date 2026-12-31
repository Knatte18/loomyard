// socket.go declares the unix socket farms connect on and serves the one that gate calls reach the farm through.
// Each gate call's connection carries one lease and the runs under it, one after another.
// A connection may carry a hold on the listener's runs instead.

package farmlisten

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
)

// FarmSocket is the path of the unix socket on which a hub's listener takes farms.
type FarmSocket string

// ConnectFarm connects to the listener on the socket, which serves one hub, so pairing goes unread.
func (s FarmSocket) ConnectFarm(ctx context.Context, _ farmwire.Pairing) (net.Conn, error) {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", string(s))
	if err != nil {
		return nil, fmt.Errorf("farmlisten: the hub's farm listener does not answer: %w", err)
	}
	return conn, nil
}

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

// The pause after a failed accept starts at acceptPauseBase.
// It doubles to acceptPauseCeiling while accepts go on failing.
const (
	acceptPauseBase    = time.Second
	acceptPauseCeiling = time.Minute
)

// serveSocket serves every gate call listener accepts until ctx ends, and returns once they have all ended.
// It tries again after a failed accept, such as one that met the limit on open files.
func (h *hub) serveSocket(ctx context.Context, listener net.Listener) {
	var serving sync.WaitGroup
	defer serving.Wait()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { listener.Close() })
	defer stop()
	pause := acceptPauseBase
	for {
		conn, err := listener.Accept()
		if err == nil {
			pause = acceptPauseBase
			serving.Go(func() { h.serveClient(ctx, conn) })
			continue
		}
		if ctx.Err() != nil {
			return
		}
		netlog.Warn("farmlisten: could not accept a gate call; trying again after a pause", "pause", pause, "err", err)
		select {
		case <-time.After(pause):
		case <-ctx.Done():
			return
		}
		pause = min(2*pause, acceptPauseCeiling)
	}
}

// socketClient is the gate call at the other end of one socket connection.
type socketClient struct {
	// writing guards encoder.
	writing sync.Mutex
	encoder *json.Encoder
	// refusing sends at most one refusal, and holds a second caller until it is sent.
	refusing sync.Once
	// link is the peer whose farm the call leases, nil for none the listener holds; the hub's mu guards it.
	link *peerLink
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
		netlog.Warn("farmlisten: a gate call's peer cannot be read", "err", err)
		peer.unreadable = err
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
	// A hold comes from a program of another build than this one, so its protocol version is not compared.
	if first.Kind == farmwire.FrameRunHold {
		h.serveHold(ctx, client)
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
	if refusal := exitedPeerRefusal(peer); refusal != "" {
		client.refuse(refusal)
		return
	}
	if refusal := h.admit(client, first.LeaseRequest.Peer); refusal != "" {
		client.refuse(refusal)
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
		// A held listener's farm connections end once its runs have, so the hold is the cause to name.
		client.refuse(cmp.Or(h.heldRefusal(), err.Error()))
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
			client.refuse(cmp.Or(h.heldRefusal(),
				fmt.Sprintf("the connection to the farm on %s was lost before the run started", relay.farm.farm.Machine)))
			return
		case <-ctx.Done():
			return
		}
		if start.Kind != farmwire.FrameRunStart || start.RunRequest == nil {
			netlog.Warn("farmlisten: a gate call's message after its grant is no run request", "kind", start.Kind)
			return
		}
		// The run uses the toolchain of its language the farm was provisioned with,
		// or another the Hello of the lease's farm reports holding.
		// A run that names a version of neither is refused.
		named := start.RunRequest.Toolchain
		provisioned, others := h.opts.provisionedFor(named.Language)
		h.mu.Lock()
		held := named.Version != "" && slices.Contains(relay.farm.link.record.Held, named)
		h.mu.Unlock()
		// The farm would refuse such a run only once the tree had reached it.
		if named.Language != "" && !relay.farm.hello.Serves(named.Language) {
			client.refuse(fmt.Sprintf("the farm on %s runs no %s, the run's language; "+
				"way forward: bring that farm to a build that runs it, or keep the tier local", relay.farm.farm.Machine, named.Language))
			return
		}
		if refusal := toolchainRefusal(named, provisioned, others); refusal != "" && !held {
			client.refuse(refusal)
			return
		}
		used := named
		if !held {
			used = provisioned
		}
		// The farm would run it with whatever other distribution of the version it holds.
		if relay.farm.handle.Withholds(used) {
			client.refuse(fmt.Sprintf("this machine's %s toolchain distribution cannot be read, so the farm on %s was not sent it; "+
				"way forward: make the distribution readable, which the farm's next connection reads, or keep the tier local",
				used.Language, relay.farm.farm.Machine))
			return
		}
		if refusal := h.startRelaying(client); refusal != "" {
			client.refuse(refusal)
			return
		}
		if followUp {
			relay.rerun()
		}
		start.RunRequest.Toolchain = used
		// A farm refuses a whole run for one extra toolchain of a language it does not run.
		start.RunRequest.ExtraToolchains = slices.DeleteFunc(others, func(toolchain farmwire.Toolchain) bool {
			return !relay.farm.hello.Serves(toolchain.Language) || relay.farm.handle.Withholds(toolchain)
		})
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
	// pidfd keeps naming the process that connected once its pid may name another; nil when the kernel handed out none.
	pidfd *os.File
	// reaped reports that the process was reaped before the kernel could hand out a pidfd for it.
	reaped bool
	// unreadable is why the peer could not be read, and nil when it was.
	unreadable error
}

// close releases the peer's pidfd.
func (p socketPeer) close() {
	if p.pidfd != nil {
		p.pidfd.Close()
	}
}

// exitedPeerRefusal returns the refusal of a peer whose process has exited, or cannot be told to run, and "" otherwise.
func exitedPeerRefusal(peer socketPeer) string {
	gone, err := false, peer.unreadable
	if err == nil {
		gone, err = peer.gone()
	}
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
