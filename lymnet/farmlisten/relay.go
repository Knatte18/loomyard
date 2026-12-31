// relay.go holds one lease's relay between a gate client and the held farm, from the lease to the end of its last run.

package farmlisten

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
)

// errFarmSend marks a failure to send a run to the farm, as opposed to a failure of the tree's own source.
var errFarmSend = errors.New("farmlisten: send to the farm")

// farmSendWriter marks every error of writer, which sends to the farm, as a failure to send to the farm.
type farmSendWriter struct{ writer io.Writer }

// Write implements io.Writer.
func (w farmSendWriter) Write(p []byte) (int, error) {
	n, err := w.writer.Write(p)
	if err != nil {
		err = fmt.Errorf("%w: %w", errFarmSend, err)
	}
	return n, err
}

// relayFrame is one buffered frame of a run: its output, or one piece of its results file or of a file it wrote.
type relayFrame struct {
	frameType farmwire.FrameType
	body      []byte
}

// resultsChunkSender is a client that takes a run's results chunks.
type resultsChunkSender interface {
	// sendResultsChunk sends the client the results chunk that body encodes.
	sendResultsChunk(body []byte) error
}

// writtenChunkSender is a client that takes the chunks of the files a run's commands wrote in its tree.
type writtenChunkSender interface {
	// sendWrittenChunk sends the client the written chunk that body encodes.
	sendWrittenChunk(body []byte) error
}

// isChunk reports whether frameType is a results or written chunk frame.
func isChunk(frameType farmwire.FrameType) bool {
	return frameType == farmwire.FrameResultsChunk || frameType == farmwire.FrameWrittenChunk
}

// runRelay is one lease on the held farm, and the runs under it one after another.
// It sends each run to the farm and hands the run's output and chunks to the gate client, in the order they came.
// It buffers what the client has not yet taken, so a client that stalls never stalls the farm's connection.
// A client that takes no chunks of a kind drops them.
type runRelay struct {
	hub    *hub
	farm   *heldFarm
	id     uint32
	client io.Writer
	// answer takes the farm's answer to the lease request.
	answer chan farmwire.LeaseAnswer
	// more is signalled when the buffer or the farm's end has something for the client.
	more chan struct{}
	// over is closed once nothing further of the current run reaches the client;
	// rerun makes it anew.
	over chan struct{}

	// mu guards the fields below.
	mu     sync.Mutex
	buffer []relayFrame
	// buffered and chunksBuffered count the bytes of the buffered output and chunk frames, each under its own bound.
	buffered       int
	chunksBuffered int
	// ended is set once the farm ended the run, after which over closes when the buffer is drained.
	ended  bool
	closed bool
	// result is the farm's report of the run, nil for a run that ended without one.
	// It does not change once over is closed.
	result *farmwire.RunResult
}

// lease asks the held farm of request's peer for the slots request names and waits for its answer.
// The request the farm gets names no peer.
// The run's output goes to client.
// A granted lease returns the run's relay;
// an answer that grants nothing returns no relay and no error.
// A ctx that ends cancels the request on the farm.
func (h *hub) lease(ctx context.Context, request farmwire.LeaseRequest, client io.Writer) (*runRelay, farmwire.LeaseAnswer, error) {
	relay, err := h.newRelay(request.Peer, client)
	if err != nil {
		return nil, farmwire.LeaseAnswer{}, err
	}
	request.RunID, request.Peer = relay.id, ""
	body, err := json.Marshal(request)
	if err != nil {
		panic(err)
	}
	if err := relay.send(farmwire.FrameLeaseRequest, body); err != nil {
		relay.cancel()
		return nil, farmwire.LeaseAnswer{}, fmt.Errorf("farmlisten: send the lease request: %w", err)
	}
	select {
	case answer := <-relay.answer:
		if !answer.Granted {
			h.forget(relay)
			return nil, answer, nil
		}
		go relay.drain()
		return relay, answer, nil
	case <-ctx.Done():
		relay.cancel()
		return nil, farmwire.LeaseAnswer{}, ctx.Err()
	case <-relay.farm.lost:
		return nil, farmwire.LeaseAnswer{}, fmt.Errorf("farmlisten: the connection to the farm on %s was lost while the lease waited", relay.farm.farm.Machine)
	}
}

// causeRefusal returns the refusal of a lease on farm, or "" for a farm that names no cause to take no run.
// A release cause goes first, since no provision state of the farm clears it.
func causeRefusal(farm Farm) string {
	// A farm that takes no run, as one that updates, names its own cause in Down.
	cause := cmp.Or(farm.ReleaseDown, farm.BuildDown, farm.Down)
	if cause == "" {
		return ""
	}
	return fmt.Sprintf("farmlisten: the farm on %s takes no run of this hub: %s", farm.Machine, cause)
}

// newRelay registers a relay of a new run on the held farm of peer;
// an empty peer is the first one.
func (h *hub) newRelay(peer string, client io.Writer) (*runRelay, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	link := h.linkOf(peer)
	if link == nil || link.held == nil {
		if peer != "" {
			return nil, fmt.Errorf("farmlisten: no farm is connected for the peer %s", peer)
		}
		return nil, errors.New("farmlisten: no farm is connected")
	}
	held := link.held
	// The farm's own cause goes ahead of its protocol version, whatever version it speaks.
	if refusal := causeRefusal(held.farm); refusal != "" {
		return nil, errors.New(refusal)
	}
	if held.farm.Protocol != farmwire.ProtocolVersion {
		return nil, fmt.Errorf("farmlisten: the farm on %s speaks protocol %d and this listener protocol %d; "+
			"way forward: so that it runs this build's `lym`, %s",
			held.farm.Machine, held.farm.Protocol, farmwire.ProtocolVersion, LymWaysForward)
	}
	held.lastRunID++
	relay := &runRelay{
		hub: h, farm: held, id: held.lastRunID, client: client,
		answer: make(chan farmwire.LeaseAnswer, 1),
		more:   make(chan struct{}, 1),
		over:   make(chan struct{}),
	}
	held.relays[relay.id] = relay
	held.mux.Register(relay.id, relay.receive)
	return relay, nil
}

// forget takes relay off its farm, and reports whether the run was still on it.
func (h *hub) forget(relay *runRelay) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if relay.farm.relays[relay.id] != relay {
		return false
	}
	delete(relay.farm.relays, relay.id)
	relay.farm.mux.Unregister(relay.id)
	return true
}

// start sends the farm the run's request and then the tree that tree writes.
// A failure, tree's own included, cancels the run, so the farm frees what it holds for it.
func (r *runRelay) start(request farmwire.RunRequest, tree func(io.Writer) error) error {
	err := r.upload(request, tree)
	if err != nil {
		r.cancel()
	}
	return err
}

// upload sends the run's request, its tree and the end of the tree.
func (r *runRelay) upload(request farmwire.RunRequest, tree func(io.Writer) error) error {
	body, err := json.Marshal(request)
	if err != nil {
		panic(err)
	}
	if err := r.send(farmwire.FrameRunStart, body); err != nil {
		return fmt.Errorf("%w: the run request: %w", errFarmSend, err)
	}
	if err := tree(farmSendWriter{farmwire.NewRunWriter(r.farm.conn, r.id)}); err != nil {
		return fmt.Errorf("farmlisten: send the tree: %w", err)
	}
	if err := r.send(farmwire.FrameRunEnd, nil); err != nil {
		return fmt.Errorf("%w: the tree's end: %w", errFarmSend, err)
	}
	return nil
}

// farmLost reports whether the relay's farm has been dropped.
func (r *runRelay) farmLost() bool {
	select {
	case <-r.farm.lost:
		return true
	default:
		return false
	}
}

// cancel ends the run for the client, and tells the farm to end a run it still holds.
func (r *runRelay) cancel() {
	if r.hub.forget(r) {
		r.sendCancel()
	}
	r.close()
}

// done returns a channel that closes once the relay is over: the client has the whole output of a run the farm ended,
// or the run was cancelled or lost.
func (r *runRelay) done() <-chan struct{} {
	return r.over
}

// send sends the farm a frame of this run.
func (r *runRelay) send(frameType farmwire.FrameType, body []byte) error {
	return r.farm.conn.Send(farmwire.Frame{Type: frameType, RunID: r.id, Body: body})
}

// sendCancel tells the farm to end the run.
func (r *runRelay) sendCancel() {
	// A send that fails has closed the connection, which ends the run on the farm too.
	if err := r.send(farmwire.FrameRunCancel, nil); err != nil {
		netlog.Debug("farmlisten: a run's cancel was not sent", "run", r.id, "err", err)
	}
}

// receive takes the run's data, chunk and end frames, and never blocks the reading of the connection.
func (r *runRelay) receive(frame farmwire.Frame) {
	if frame.Type == farmwire.FrameRunEnd {
		r.end(frame.Body)
		return
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.buffer = append(r.buffer, relayFrame{frameType: frame.Type, body: frame.Body})
	var overflowed bool
	// A finished run sends its whole results file and written files at once, which the output's bound would cut short.
	if isChunk(frame.Type) {
		r.chunksBuffered += len(frame.Body)
		overflowed = r.chunksBuffered > farmwire.ResultsBufferBytes
	} else {
		r.buffered += len(frame.Body)
		overflowed = r.buffered > farmwire.RunBufferBytes
	}
	r.mu.Unlock()
	if !overflowed {
		r.signal()
		return
	}
	netlog.Warn("farmlisten: a run is cancelled, since its gate client does not take its output", "run", r.id)
	if r.hub.forget(r) {
		// A send can block on the peer,
		// and this goroutine reads every run's frames.
		go r.sendCancel()
	}
	r.close()
}

// rerun readies the relay for a follow-up run, once the client has the whole output of the run before.
func (r *runRelay) rerun() {
	r.mu.Lock()
	r.over = make(chan struct{})
	r.closed, r.ended, r.result = false, false, nil
	r.mu.Unlock()
	go r.drain()
}

// end takes the farm's end of the run, whose body is the run's result, or empty for a run that has none.
// The relay stays on its farm, since the lease outlives the run.
func (r *runRelay) end(body []byte) {
	var result *farmwire.RunResult
	// The output still buffered reaches the client with or without a result.
	if len(body) > 0 {
		result = &farmwire.RunResult{}
		if err := json.Unmarshal(body, result); err != nil {
			netlog.Warn("farmlisten: a run ended with a result that does not decode", "run", r.id, "err", err)
			r.close()
			return
		}
	}
	r.mu.Lock()
	if !r.closed {
		r.ended, r.result = true, result
	}
	r.mu.Unlock()
	r.signal()
}

// signal wakes the drain.
func (r *runRelay) signal() {
	select {
	case r.more <- struct{}{}:
	default:
	}
}

// lose takes the loss of the farm's connection: a run the farm has not ended is over with no result.
// A run it has ended is over once the client has the whole output.
func (r *runRelay) lose() {
	r.mu.Lock()
	ended := r.ended
	r.mu.Unlock()
	if !ended {
		r.close()
	}
}

// close drops what is buffered and ends the relay for the client; later calls do nothing.
func (r *runRelay) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.closed = true
	r.buffer, r.buffered, r.chunksBuffered = nil, 0, 0
	close(r.over)
}

// drain writes the buffered output and chunks to the client until the relay is over.
func (r *runRelay) drain() {
	for {
		select {
		case <-r.over:
			return
		case <-r.more:
		}
		for {
			frame, ended, ok := r.next()
			if ended {
				r.close()
				return
			}
			if !ok {
				break
			}
			if err := r.deliver(frame); err != nil {
				netlog.Debug("farmlisten: a gate client takes no more output", "run", r.id, "err", err)
				r.cancel()
				return
			}
		}
	}
}

// deliver hands frame to the client: output as a write, and a chunk to a client that takes chunks of its kind.
func (r *runRelay) deliver(frame relayFrame) error {
	switch frame.frameType {
	case farmwire.FrameResultsChunk:
		if sender, takesChunks := r.client.(resultsChunkSender); takesChunks {
			return sender.sendResultsChunk(frame.body)
		}
		return nil
	case farmwire.FrameWrittenChunk:
		if sender, takesChunks := r.client.(writtenChunkSender); takesChunks {
			return sender.sendWrittenChunk(frame.body)
		}
		return nil
	}
	_, err := r.client.Write(frame.body)
	return err
}

// next takes the oldest buffered frame, and reports false when none is buffered.
// ended says that none is buffered and none will come.
func (r *runRelay) next() (frame relayFrame, ended, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.buffer) == 0 {
		return relayFrame{}, r.ended, false
	}
	frame, r.buffer = r.buffer[0], r.buffer[1:]
	if isChunk(frame.frameType) {
		r.chunksBuffered -= len(frame.body)
	} else {
		r.buffered -= len(frame.body)
	}
	return frame, false, true
}
