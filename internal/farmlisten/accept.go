// accept.go holds the accept loop and the handling of each farm connection.

package farmlisten

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/logger"
)

// hub holds the farms connected to one listener.
type hub struct {
	opts Options

	// mu guards record and held.
	mu     sync.Mutex
	record State
	held   map[string]heldFarm
}

// heldFarm is one farm and the connection held to it.
type heldFarm struct {
	farm Farm
	conn *farmwire.Conn
}

// accept serves every connection listener accepts until ctx ends, and returns once they have all ended.
// It blocks on accept with no timed wake and spawns nothing.
func accept(ctx context.Context, listener net.Listener, farms *hub) error {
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
			return fmt.Errorf("farmlisten: accept a connection: %w", err)
		}
		serving.Go(func() { farms.serve(ctx, conn) })
	}
}

// serve proves the peer on raw, reads its Hello, sends it the candidates and holds it until the connection ends.
func (h *hub) serve(ctx context.Context, raw net.Conn) {
	remote := raw.RemoteAddr().String()
	conn, err := farmwire.Handshake(ctx, raw, farmwire.RoleCaller, h.opts.Token, rand.Reader, h.opts.Timing)
	if errors.Is(err, farmwire.ErrProof) {
		line := fmt.Sprintf("farmlisten: %s failed the proof of the farm token and was closed", remote)
		logger.Warn(line)
		fmt.Fprintln(os.Stderr, line)
		return
	}
	if err != nil {
		logger.Debug("farmlisten: a handshake failed", "remote", remote, "err", err)
		return
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	farm, err := h.greet(conn)
	if err != nil {
		logger.Warn("farmlisten: a farm was closed before it was held", "remote", remote, "err", err)
		return
	}
	h.hold(farm, conn)
	logger.Info("farmlisten: a farm connected", "machine", farm.Machine, "remote", remote)
	// A frame past the greeting asks for nothing the listener serves.
	err = farmwire.NewMux(conn).Serve(func(farmwire.Frame) {})
	h.drop(farm.Machine, conn)
	logger.Info("farmlisten: a farm's connection ended", "machine", farm.Machine, "err", err)
}

// greet reads the farm's Hello from conn and answers with the candidates.
func (h *hub) greet(conn *farmwire.Conn) (Farm, error) {
	frame, err := conn.Receive()
	if err != nil {
		return Farm{}, err
	}
	if frame.Type != farmwire.FrameHello {
		return Farm{}, fmt.Errorf("farmlisten: the first frame has type %d, not Hello", frame.Type)
	}
	var hello farmwire.Hello
	if err := json.Unmarshal(frame.Body, &hello); err != nil {
		return Farm{}, fmt.Errorf("farmlisten: decode the Hello: %w", err)
	}
	body, err := json.Marshal(farmwire.Candidates{Addresses: h.opts.Candidates()})
	if err != nil {
		panic(err)
	}
	if err := conn.Send(farmwire.Frame{Type: farmwire.FrameCandidates, Body: body}); err != nil {
		return Farm{}, err
	}
	return Farm{
		Machine: hello.Machine, BuildID: hello.BuildID, Protocol: hello.Protocol, Slots: hello.Slots, Since: time.Now().UTC(),
	}, nil
}

// hold makes conn the machine's one held connection, closing an earlier one.
func (h *hub) hold(farm Farm, conn *farmwire.Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if earlier, ok := h.held[farm.Machine]; ok {
		earlier.conn.Close()
	}
	h.held[farm.Machine] = heldFarm{farm: farm, conn: conn}
	h.writeFarms()
}

// drop forgets the machine's farm when conn is still the connection held for it.
func (h *hub) drop(machine string, conn *farmwire.Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.held[machine].conn != conn {
		return
	}
	delete(h.held, machine)
	h.writeFarms()
}

// writeFarms writes the held farms to the state record; the caller holds mu.
func (h *hub) writeFarms() {
	h.record.Farms = []Farm{}
	for _, machine := range slices.Sorted(maps.Keys(h.held)) {
		h.record.Farms = append(h.record.Farms, h.held[machine].farm)
	}
	if err := writeState(h.opts.Paths, h.record); err != nil {
		logger.Warn("farmlisten: the state record is not updated", "path", h.opts.Paths.State, "err", err)
	}
}
