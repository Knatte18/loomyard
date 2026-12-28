// hold.go holds both ends of a hold on a listener's runs: a connection under which the listener starts no new one.

package farmlisten

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
)

// HoldAnswerBound is how long a hold waits for a listener's first answer, which a working listener sends at once.
const HoldAnswerBound = 10 * time.Second

// recordedRunsPoll is the wait between two reads of the record of a listener that gave no answer to a hold.
const recordedRunsPoll = 2 * time.Second

// holdRefusal is why a held listener turns a lease or a run down.
const holdRefusal = "the farm listener starts no new run, since this machine's peer service restarts as another lym " +
	"once the active runs end; way forward: re-run the gate call after the restart"

// HoldRuns has the running listener of paths admit no new lease and start no new run, and returns once it relays none.
// The listener admits them again once resume is called.
// Where no listener runs there is nothing to hold,
// and it returns at once.
// A listener that takes no hold, or is stopped, gives no answer within answerBound.
// HoldRuns then returns once that listener's record counts no active run.
func HoldRuns(ctx context.Context, paths Paths, answerBound time.Duration) (resume func(), err error) {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", paths.Socket)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// No gate call reaches a listener that takes no connection.
		return func() {}, nil
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	err = awaitRunless(conn, answerBound)
	if !stop() {
		return nil, ctx.Err()
	}
	if err == nil {
		return func() { _ = conn.Close() }, nil
	}
	_ = conn.Close()
	netlog.Warn("farmlisten: the farm listener gave no answer to a hold, so its runs are waited for by its record", "err", err)
	if err := waitOutRecordedRuns(ctx, paths); err != nil {
		return nil, fmt.Errorf("farmlisten: wait out the listener's runs: %w", err)
	}
	return func() {}, nil
}

// awaitRunless opens a hold over conn and returns once the listener says that no run is active.
// The listener has answerBound to say that it takes the hold, and its runs may then take any time to end.
func awaitRunless(conn net.Conn, answerBound time.Duration) error {
	hold := farmwire.SocketMessage{Kind: farmwire.FrameRunHold, Protocol: farmwire.ProtocolVersion}
	if err := json.NewEncoder(conn).Encode(hold); err != nil {
		return fmt.Errorf("farmlisten: ask for the hold: %w", err)
	}
	decoder := json.NewDecoder(conn)
	// The first answer says the hold is taken, and the second that no run is active.
	if err := conn.SetReadDeadline(time.Now().Add(answerBound)); err != nil {
		return fmt.Errorf("farmlisten: bound the wait for the hold's answer: %w", err)
	}
	if err := readHoldAnswer(decoder); err != nil {
		return err
	}
	if err := conn.SetReadDeadline(time.Time{}); err != nil {
		return fmt.Errorf("farmlisten: lift the bound on the hold's answer: %w", err)
	}
	return readHoldAnswer(decoder)
}

// readHoldAnswer reads one message and returns an error unless it answers a hold.
func readHoldAnswer(decoder *json.Decoder) error {
	var answer farmwire.SocketMessage
	if err := decoder.Decode(&answer); err != nil {
		return fmt.Errorf("farmlisten: read the hold's answer: %w", err)
	}
	if answer.Kind != farmwire.FrameRunHold {
		return fmt.Errorf("farmlisten: the farm listener answered a hold with a message of kind %d", answer.Kind)
	}
	return nil
}

// waitOutRecordedRuns returns once the record of paths counts no active run,
// or no listener runs.
func waitOutRecordedRuns(ctx context.Context, paths Paths) error {
	for {
		running, err := Held(paths)
		if err != nil || !running {
			return err
		}
		state, _, err := ReadState(paths)
		if err != nil || state.ActiveRuns == 0 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(recordedRunsPoll):
		}
	}
}

// heldRefusal returns the refusal of a lease or a run while a hold is open, and "" otherwise.
func (h *hub) heldRefusal() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.holds > 0 {
		return holdRefusal
	}
	return ""
}

// serveHold holds the listener's runs until ctx ends.
// It answers client at once, and again once no run is active.
func (h *hub) serveHold(ctx context.Context, client *socketClient) {
	runless := h.beginHold()
	defer h.endHold()
	answer := farmwire.SocketMessage{Kind: farmwire.FrameRunHold}
	if client.send(answer) != nil {
		return
	}
	select {
	case <-runless:
	case <-ctx.Done():
		return
	}
	if client.send(answer) != nil {
		return
	}
	<-ctx.Done()
}

// beginHold counts an open hold and returns a channel that closes once no run is active.
func (h *hub) beginHold() <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.holds++
	runless := make(chan struct{})
	h.holdWaits = append(h.holdWaits, runless)
	h.answerHolds()
	return runless
}

// endHold counts an open hold as ended.
func (h *hub) endHold() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.holds--
}

// answerHolds closes the channel of every hold that waits, once no run is active;
// the caller holds mu.
func (h *hub) answerHolds() {
	if h.activeRuns() > 0 {
		return
	}
	for _, runless := range h.holdWaits {
		close(runless)
	}
	h.holdWaits = nil
}
